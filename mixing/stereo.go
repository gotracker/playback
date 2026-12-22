package mixing

import (
	"fmt"

	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

type VoiceTailSource interface {
	DrainVoiceTails(*StereoMixer)
}

// StereoMixer is owned by one renderer. After a successful Render, Frames
// contains the master-scaled, unclipped tick. Copy before the next Render
// if sending it to another goroutine. Preallocate Frames to the maximum
// tick length to keep buffer growth off the rendering thread.
type StereoMixer struct {
	Frames  []StereoFrame
	integer []mixFrame

	// Route optionally replaces the final pan matrix once per active software
	// voice per tick. Slots are actual channels followed by virtual voices.
	// Virtual slots can be reused. A zero matrix mutes without stopping time.
	Route func(slot int, defaults StereoMatrix) StereoMatrix

	DisableBlockVoices bool
	Telemetry          *Telemetry
	Graph              *BusGraph
	mono               monoBuffer
	multi              blockBuffer
	center             StereoFrame
	profile            panning.MixProfile
	width              outputWidth[[]StereoFrame]
	tails              VoiceTailSource
	tailFrames         int
	tailGain           volume.Volume
}

// Begin resets the bus for one tick. Separation uses the built-in stereo law.
func (m *StereoMixer) Begin(frames int, separation float32) {
	if cap(m.Frames) < frames {
		if m.Telemetry != nil {
			m.Telemetry.BufferGrowth++
		}

		m.Frames = make([]StereoFrame, frames)
	} else {
		m.Frames = m.Frames[:frames]
		clear(m.Frames)
	}

	m.SetMixProfile(panning.Default)
	m.integer = m.integer[:0]
	m.width = outputWidth[[]StereoFrame]{separation: separation}
	if separation != 1 {
		m.width.apply = applyStereoWidth
	}
	m.tails, m.tailFrames = nil, 0
	if m.Graph != nil {
		m.Graph.begin(frames, m.Telemetry)
	}
}

func (m *StereoMixer) BeginIntegerMix() {
	if len(m.integer) != 0 || m.Route != nil || m.Graph != nil || !m.profile.Tracker() {
		return
	}

	if cap(m.integer) < len(m.Frames) {
		m.integer = make([]mixFrame, len(m.Frames))
	} else {
		m.integer = m.integer[:len(m.Frames)]
		clear(m.integer)
	}
}

func (m *StereoMixer) FinishIntegerMix(offsets *SampleOffsets) {
	if offsets.Active() {
		offsets.mix(m.Frames, nil, m.integer)
	}

	for index, pair := range m.integer {
		m.Frames[index][0] += volume.Volume(pair[0]) / MixScale
		m.Frames[index][1] += volume.Volume(pair[1]) / MixScale
	}

	m.integer = m.integer[:0]
}

func (m *StereoMixer) mixRampBlock(ramp *StereoRamp, offset int, left, right []volume.Volume) {
	if len(m.integer) != 0 {
		dst := m.integer[offset : offset+len(left)]
		for index, sample := range left {
			dst[index].addGain(sample, right[index], ramp.at(offset+index))
		}

		return
	}

	dst := m.Frames[offset : offset+len(left)]
	for index, sample := range left {
		dst[index].addGain(sample, right[index], ramp.at(offset+index))
	}
}

func (m *StereoMixer) SetMixProfile(profile panning.MixProfile) {
	m.profile = profile
	if profile.Tracker() {
		m.center = StereoFrame{1, 1}
	} else {
		m.center = stereoLevels(panning.CenterAhead, panning.Default)
	}
}

func (m *StereoMixer) matrix(slot int, pan panning.Position) StereoMatrix {
	g := stereoLevels(pan, m.profile)
	g[0] = volume.Volume(1).ApplySingle(g[0])
	g[1] = volume.Volume(1).ApplySingle(g[1])
	a := StereoMatrix{{g[0], 0}, {0, g[1]}}
	if m.Route != nil {
		return m.Route(slot, a)
	}

	return a
}

// SampleFilter is the channel filter applied before routing.
type SampleFilter interface {
	ApplyFilter(volume.Matrix) volume.Matrix
}

// MixVoice preserves the two gain stages used by MixInSample and Flatten.
// The channel filter stays before both. Never skip the sample stream for a
// muted route, since it can have stateful filters and sample position.
func (m *StereoMixer) MixVoice(slot int, pan panning.Position, src sampling.SampleStream,
	filter SampleFilter, pos sampling.Pos, step float32) sampling.Pos {
	return m.MixVoiceFixed(slot, pan, src, filter, pos, sampling.NewIncrement(float64(step)))
}

func (m *StereoMixer) MixVoiceFixed(slot int, pan panning.Position, src sampling.SampleStream,
	filter SampleFilter, pos sampling.Pos, step sampling.Increment) sampling.Pos {
	a := m.matrix(slot, pan)
	if graph := m.Graph; graph != nil && graph.sources != nil {
		if taps, ok := graph.sources.lookup(slot, src); ok {
			direct := m.Frames
			m.Frames = graph.scratch
			clear(m.Frames)
			next := m.mixVoice(a, src, filter, pos, step)
			m.Frames = direct
			graph.sendVoice(taps, graph.scratch)
			return next
		}
	}

	return m.mixVoice(a, src, filter, pos, step)
}

func (m *StereoMixer) mixVoice(a StereoMatrix, src sampling.SampleStream, filter SampleFilter, pos sampling.Pos, step sampling.Increment) sampling.Pos {
	ramp := VoiceRamp(src)
	if ramp != nil && len(m.integer) != 0 {
		last := &m.integer[len(m.integer)-1]
		before := *last
		next := m.mixSamples(a, src, filter, pos, step, ramp)
		ramp.last = StereoFrame{volume.Volume(last[0]-before[0]) / MixScale, volume.Volume(last[1]-before[1]) / MixScale}
		return next
	}

	if ramp != nil && len(m.Frames) > 0 {
		last := &m.Frames[len(m.Frames)-1]
		before := *last
		next := m.mixSamples(a, src, filter, pos, step, ramp)
		ramp.last = StereoFrame{last[0] - before[0], last[1] - before[1]}
		return next
	}

	return m.mixSamples(a, src, filter, pos, step, ramp)
}

func (m *StereoMixer) mixSamples(a StereoMatrix, src sampling.SampleStream, filter SampleFilter, pos sampling.Pos, step sampling.Increment, ramp *StereoRamp) sampling.Pos {
	if ramp != nil && ramp.length == 0 && len(m.integer) == 0 {
		a = StereoMatrix{{ramp.target[0], 0}, {0, ramp.target[1]}}
		ramp = nil
	}

	if m.DisableBlockVoices {
		m.Telemetry.fallback(FallbackDisabled)
	} else {
		next, reason := m.mixMono(src, filter, a, ramp, pos, step)
		if reason == noFallback {
			return next
		}

		if next, ok := m.multi.mix(src, filter, pos, step, len(m.Frames), m.Telemetry, reason, func(offset, size int, lanes blockBuffer) {
			if ramp != nil {
				m.mixRampBlock(ramp, offset, lanes[0][:size], lanes[1][:size])
				return
			}

			m.addBlock(offset, size, lanes, a)
		}); ok {
			return next
		}
	}

	dst, center := m.Frames, m.center
	if ramp != nil {
		if len(m.integer) != 0 {
			for frame := range m.integer {
				sample := filter.ApplyFilter(src.GetSample(pos.WithIncrement(step)))
				left, right := centered(&sample, center[0], center[1])
				m.integer[frame].addGain(left, right, ramp.at(frame))
				pos.Advance(step)
			}
			return pos
		}

		for frame := range dst {
			sample := filter.ApplyFilter(src.GetSample(pos.WithIncrement(step)))
			left, right := centered(&sample, center[0], center[1])
			dst[frame].addGain(left, right, ramp.at(frame))
			pos.Advance(step)
		}

		return pos
	}

	if a[0][1] == 0 && a[1][0] == 0 {
		l, r := a[0][0], a[1][1]
		for i := range dst {
			s := filter.ApplyFilter(src.GetSample(pos.WithIncrement(step)))
			left, right := centered(&s, center[0], center[1])
			dst[i][0] += left.ApplySingle(l)
			dst[i][1] += right.ApplySingle(r)
			pos.Advance(step)
		}

		return pos
	}

	for i := range dst {
		s := filter.ApplyFilter(src.GetSample(pos.WithIncrement(step)))
		left, right := centered(&s, center[0], center[1])
		dst[i][0] += left.ApplySingle(a[0][0]) + right.ApplySingle(a[0][1])
		dst[i][1] += left.ApplySingle(a[1][0]) + right.ApplySingle(a[1][1])
		pos.Advance(step)
	}

	return pos
}

func centered(s *volume.Matrix, cl, cr volume.Volume) (volume.Volume, volume.Volume) {
	// Match Matrix.ApplyToMatrix's special treatment of an empty source.
	if s.Channels == 0 {
		return cl, cr
	}

	l := volume.Volume(1).ApplySingle(s.StaticMatrix[0])
	r := l
	if s.Channels == 2 {
		r = volume.Volume(1).ApplySingle(s.StaticMatrix[1])
	} else if s.Channels != 1 {
		d := s.Apply(1).AsStereo()
		l, r = d.StaticMatrix[0], d.StaticMatrix[1]
	}

	return l.ApplySingle(cl), r.ApplySingle(cr)
}

// AddPremix adds existing hardware synth output after the software voices.
// Hardware already has its own pan and volume, with no software center stage.
func (m *StereoMixer) AddPremix(d Data) error {
	if d.Flush != nil {
		d.Flush()
	}

	if len(d.Data) == 0 {
		return nil
	}

	if d.Pos < 0 || d.Pos > len(m.Frames) || len(d.Data) > len(m.Frames)-d.Pos {
		return fmt.Errorf("stereo premix outside tick: offset %d, length %d", d.Pos, len(d.Data))
	}

	g := d.PanMatrix.Apply(d.Volume)
	dst := m.Frames[d.Pos:][:len(d.Data)]
	for i, s := range d.Data {
		v := g.ApplyToMatrix(s).AsStereo()
		dst[i][0] += v.StaticMatrix[0]
		dst[i][1] += v.StaticMatrix[1]
	}

	return nil
}

// ApplyMaster applies the final gain once, after all synth adjustments.
func (m *StereoMixer) ApplyMaster(gain volume.Volume) {
	m.ApplyMasterRamp(gain, nil)
}

func (m *StereoMixer) ApplyMasterRamp(gain volume.Volume, prefix []volume.Volume) {
	m.tailGain = gain
	if m.Graph != nil {
		m.Graph.process(m.Frames, gain, prefix, false)
		m.applyWidth()
		return
	}

	prefix = prefix[:min(len(prefix), len(m.Frames))]
	for index, value := range prefix {
		m.Frames[index][0] = value.ApplySingle(m.Frames[index][0])
		m.Frames[index][1] = value.ApplySingle(m.Frames[index][1])
	}

	m.applyWidth()
	dst := m.Frames[len(prefix):]
	for index := range dst {
		dst[index][0] = gain.ApplySingle(dst[index][0])
		dst[index][1] = gain.ApplySingle(dst[index][1])
	}
}

func (m *StereoMixer) UseIntegerOutput() {
	m.width.apply = applyIntegerWidth
}

func (m *StereoMixer) applyWidth() {
	m.width.process(m.Frames)
}

func (m *StereoMixer) SetVoiceTails(source VoiceTailSource, frames int) {
	m.tails, m.tailFrames = source, frames
}

func (m *StereoMixer) Drain() bool {
	if m.tails != nil && m.tailFrames > 0 {
		source, remaining := m.tails, m.tailFrames
		size := min(remaining, max(1, cap(m.Frames)))
		m.Begin(size, m.width.separation)
		source.DrainVoiceTails(m)
		if size < remaining {
			m.SetVoiceTails(source, remaining-size)
		}

		m.ApplyMaster(m.tailGain)
		return true
	}

	graph := m.Graph
	if graph == nil || graph.remaining == 0 {
		return false
	}

	size := min(graph.remaining, cap(graph.scratch))
	if cap(m.Frames) > 0 {
		size = min(size, cap(m.Frames))
	}

	m.Begin(size, m.width.separation)
	graph.process(m.Frames, graph.lastGain, nil, true)
	m.applyWidth()
	return true
}

// AppendPCM16LE appends clipped, signed interleaved PCM. Reuse dst[:0]
// between ticks. Use the library's existing scaling and rounding.
func (m *StereoMixer) AppendPCM16LE(dst []byte) []byte {
	return StereoPCM16LE{}.MixTo(dst, m.Frames)
}
