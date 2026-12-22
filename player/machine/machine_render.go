package machine

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/output"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/mixer"
)

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) render(s *sampler.Sampler) (*output.PremixData, error) {
	return m.renderBlock(s, 0)
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) DrainPremix(s *sampler.Sampler) (bool, error) {
	if s == nil || s.Stereo != nil || s.OnGenerate == nil || s.SampleRate <= 0 {
		return false, errors.New("premix drain requires a positive sample rate and OnGenerate")
	}

	remaining := max(m.echoes.pending(), m.buffers.swapOffset.Pending())
	for slot := range m.VoiceSlots() {
		remaining = max(remaining, m.voiceChannel(slot).TailFrames())
	}

	if remaining == 0 {
		return false, nil
	}

	data, err := m.renderBlock(s, remaining)
	if err != nil {
		return false, err
	}

	s.OnGenerate(data)
	return true, nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) renderBlock(s *sampler.Sampler, tailFrames int) (*output.PremixData, error) {
	if m.paula != nil {
		m.paula.Rate = int(s.SampleRate)
	}

	stats := s.Mixer().Telemetry
	if s.Stereo != nil {
		stats = s.Stereo.Telemetry
	}

	var start time.Time
	if stats != nil {
		start = time.Now()
		stats.Voices = mixing.VoiceCounts{}
		stats.VoiceSteals = m.voiceSteals
	}

	oldSlots := cap(m.buffers.slots)
	frame, err := m.prepareRenderFrame(s, tailFrames)
	if err != nil {
		return nil, err
	}

	frame.details.Telemetry = stats
	if frame.draining {
		frame.premix.MixerVolume = m.buffers.lastGain
		frame.premix.Userdata = nil
	}

	if stats != nil && cap(m.buffers.slots) > oldSlots {
		stats.BufferGrowth++
	}

	if s.Workers != nil && !frame.draining {
		if !s.Workers.BeginTick(frame.details.Samples, m.buffers.workerRate != s.SampleRate) {
			frame.workers = nil
		}

		m.buffers.workerRate = s.SampleRate
	}

	mixData, err := m.renderVoices(frame)
	if err != nil {
		return nil, err
	}

	if len(mixData) > 0 {
		frame.premix.Data = append(frame.premix.Data, mixData)
	}

	if !frame.draining {
		if err := m.mixHardwareSynths(frame, &frame.premix); err != nil {
			return nil, err
		}

		m.buffers.lastGain = frame.premix.MixerVolume
	}

	var prefix []volume.Volume
	if !frame.draining && m.sampleMix != nil && !m.sampleMix.GlobalVolumeOnSamples {
		prefix = m.buffers.global.prepare(s.SampleRate, frame.details.Samples, m.gv.ToVolume(), m.mv, m.sampleMix.LegacyGlobalRamp)
	}

	if frame.stereo != nil {
		if m.sampleMix != nil {
			frame.stereo.UseIntegerOutput()
		}

		frame.stereo.ApplyMasterRamp(frame.premix.MixerVolume, prefix)
	} else {
		m.normalizePremix(&frame)
		if len(prefix) != 0 && m.mv != 0 {
			applyPremixRamp(&frame.premix, prefix)
		}

		for _, group := range frame.premix.Data {
			for idx := range group {
				if m.sampleMix != nil {
					group[idx].SetIntegerOutputSeparation(s.StereoSeparation)
				} else {
					group[idx].SetOutputSeparation(s.StereoSeparation)
				}
			}
		}
	}

	if s.Workers != nil && !frame.draining {
		s.Workers.EndTick(frame.details.Duration)
	}

	if stats != nil {
		stats.OutputBlocks.Record(time.Since(start))
	}

	if frame.stereo != nil {
		if s.OnStereo != nil {
			s.OnStereo(frame.renderRow, frame.stereo)
		}

		return nil, nil
	}

	if frame.buffers != nil {
		frame.buffers.result = frame.premix
		return &frame.buffers.result, nil
	}

	result := frame.premix
	return &result, nil
}

type globalRamp struct {
	started              bool
	current, destination int
	remaining, amount    int
	levels               []volume.Volume
}

func (r *globalRamp) prepare(rate, frames int, global, master volume.Volume, legacy bool) []volume.Volume {
	const unity = 256 << 12
	target := int(global * unity)
	if !r.started {
		r.started, r.current, r.destination = true, target, target
	}

	if target != r.destination {
		r.amount = mixing.RampSamples(rate, target > r.destination)
		r.destination, r.remaining = target, r.amount
	}

	if r.remaining == 0 {
		return nil
	}

	delta := target - r.current
	if legacy {
		limit := max(50, 10000/(r.amount+1))
		minimum := max(delta, -delta)/(limit+1) + 1
		if minimum > r.remaining {
			r.remaining += ((minimum - r.remaining + r.amount - 1) / r.amount) * r.amount
		}
	}

	step := delta / r.remaining
	count := min(frames, r.remaining)
	r.levels = slices.Grow(r.levels[:0], count)[:count]
	for index := range r.levels {
		r.current += step
		r.levels[index] = volume.Volume(r.current) / unity * master
	}

	r.remaining -= count
	if r.remaining == 0 {
		r.current = target
	}

	return r.levels
}

func applyPremixRamp(block *output.PremixData, prefix []volume.Volume) {
	gain := block.MixerVolume
	if gain == 0 {
		block.MixerVolume = 1
	}

	for _, group := range block.Data {
		for _, stem := range group {
			count := min(len(stem.Data), max(0, len(prefix)-stem.Pos))
			for index := range count {
				stem.Data[index] = stem.Data[index].Apply(prefix[stem.Pos+index] / block.MixerVolume)
			}

			if gain == 0 {
				for index := count; index < len(stem.Data); index++ {
					stem.Data[index].StaticMatrix = volume.StaticMatrix{}
				}
			}
		}
	}
}

type renderBuffers struct {
	global     globalRamp
	swapOffset mixing.SampleOffsets
	swapStem   mixing.MixBuffer
	workerRate int
	lastGain   volume.Volume
	row        render.RowRender
	result     output.PremixData
	center     mixing.PanBuffer
	unity      volume.Matrix
	slots      []mixer.Buffer
	data       mixing.ChannelData
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) transferOffset(slot int, last mixing.StereoFrame) {
	if last == (mixing.StereoFrame{}) {
		return
	}

	offset := &m.buffers.swapOffset
	if send := m.echoSend(slot, nil, false); send != nil {
		offset = &send.swapOffset
	}

	offset.Add(0, last)
}

func (buf *renderBuffers) mixSwapOffset(frame renderFrame, stems mixing.ChannelData) mixing.ChannelData {
	var stem mixing.MixBuffer
	if frame.buffers != nil {
		stem = buf.swapStem
	}

	stem.Reset(frame.details.Samples)
	if frame.buffers != nil {
		buf.swapStem = stem
	}

	buf.swapOffset.MixStem(stem)

	return append(stems, mixing.Data{
		Data:       stem,
		PanMatrix:  frame.centerAheadPan,
		Volume:     1,
		SamplesLen: len(stem),
	})
}

func (buf *renderBuffers) prepare(slots int) {
	if len(buf.slots) < slots {
		buf.slots = slices.Grow(buf.slots, slots-len(buf.slots))[:slots]
		buf.data = make(mixing.ChannelData, slots)
	}
}

type renderFrame struct {
	draining       bool
	sampleGain     volume.Volume
	buffers        *renderBuffers
	renderRow      render.RowRender
	premix         output.PremixData
	details        mixer.Details
	centerAheadPan panning.PanMixer
	stereo         *mixing.StereoMixer
	workers        *mixing.VoiceWorkers
}

type soundBlasterMix struct {
	filter.SoundBlasterLPF
	buffer mixing.MixBuffer
	unity  volume.Matrix
}

func (mix *soundBlasterMix) stereo(frames []mixing.StereoFrame) {
	for idx, pair := range frames {
		frames[idx][0] = mix.ProcessChannel(0, pair[0])
		frames[idx][1] = mix.ProcessChannel(1, pair[1])
	}
}

func (mix *soundBlasterMix) premix(frame renderFrame, stems mixing.ChannelData) mixing.ChannelData {
	var buffer mixing.MixBuffer
	if frame.buffers != nil {
		buffer = mix.buffer
	}

	buffer.Flatten(frame.details.Samples, []mixing.ChannelData{stems})
	if frame.buffers != nil {
		mix.buffer = buffer
	}

	channels := frame.details.Mix.Channels
	for idx := range buffer {
		sample := &buffer[idx]
		sample.Channels = channels
		for side := range channels {
			sample.StaticMatrix[side] = mix.ProcessChannel(side, sample.StaticMatrix[side])
		}
	}

	if mix.unity.Channels != channels {
		mix.unity.Channels = channels
		for side := range channels {
			mix.unity.StaticMatrix[side] = 1
		}
	}

	return append(stems[:0], mixing.Data{
		Data:       buffer,
		PanMatrix:  mix.unity,
		Volume:     1,
		SamplesLen: len(buffer),
	})
}

func (frame *renderFrame) silentData() mixing.Data {
	details := frame.details
	var samples mixing.MixBuffer
	if details.Buffer != nil {
		samples = details.PrepareData().Data
	} else {
		samples = details.Mix.NewMixBuffer(details.Samples)
	}

	return mixing.Data{Data: samples, PanMatrix: frame.centerAheadPan, SamplesLen: details.Samples}
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) prepareRenderFrame(s *sampler.Sampler, tailFrames int) (renderFrame, error) {
	tickDuration := m.songData.GetTickDuration(m.bpm)
	if tickDuration <= 0 {
		return renderFrame{}, fmt.Errorf("unexpected tick duration: %v", tickDuration)
	}

	samples := int(float64(s.SampleRate) * tickDuration.Seconds())
	if tailFrames > 0 {
		samples = min(tailFrames, max(1, m.echoes.tickFrames))
		tickDuration = time.Duration(float64(time.Second) * float64(samples) / float64(s.SampleRate))
	} else if clock := &m.echoes.timeline; clock.external > 0 {
		beat, _ := m.signature()
		exact := float64(s.SampleRate)*60/(clock.external*float64(beat*max(1, m.tempo))) + clock.residual
		samples = max(1, int(exact))
		clock.residual = max(0, exact-float64(samples))
		tickDuration = time.Duration(float64(time.Second) * float64(samples) / float64(s.SampleRate))
	}

	sampleGain, global := volume.Volume(1), m.gv.ToVolume()
	if mix := m.sampleMix; mix != nil {
		sampleGain = mix.PreAmp
		if mix.GlobalVolumeOnSamples {
			sampleGain *= global
			global = 1
		}
	}

	frame := renderFrame{
		draining:   tailFrames > 0,
		sampleGain: sampleGain,
		stereo:     s.Stereo,
		workers:    s.Workers,
		premix: output.PremixData{
			SamplesLen:  samples,
			MixerVolume: global * m.mv,
		},
		details: mixer.Details{
			Mix:              s.Mixer(),
			Panmixer:         mixing.WithMixProfile(s.GetPanMixer(), m.us.MixProfile),
			SampleRate:       frequency.Frequency(s.SampleRate),
			StereoSeparation: 1,
			Samples:          samples,
			Duration:         tickDuration,
		},
	}

	if frame.stereo == nil || s.OnStereo != nil {
		frame.renderRow = render.RowRender{
			Order: int(m.ticker.current.Order),
			Row:   int(m.ticker.current.Row),
			Tick:  m.ticker.current.Tick,
		}

		if frame.renderRow.Tick == 0 {
			frame.renderRow.RowText = m.rowStringer
		}
	}

	if frame.stereo != nil {
		frame.stereo.Begin(samples, s.StereoSeparation)
		frame.stereo.SetMixProfile(m.us.MixProfile)
		if m.sampleMix != nil {
			frame.stereo.BeginIntegerMix()
		}

		if len(m.hardwareSynths) == 0 {
			return frame, nil
		}

		m.buffers.prepare(len(m.hardwareSynths))
	} else if s.ReusePremix {
		m.buffers.prepare(max(1, len(m.actualOutputs)+len(m.virtualOutputs)+len(m.hardwareSynths)))
		m.buffers.row = frame.renderRow
		frame.premix.Userdata = &m.buffers.row
		frame.premix.Data = m.buffers.result.Data[:0]
	} else {
		row := frame.renderRow
		frame.premix.Userdata = &row
		frame.centerAheadPan = frame.centerPan(m.us.MixProfile)
		return frame, nil
	}

	frame.buffers = &m.buffers
	frame.centerAheadPan = frame.centerPan(m.us.MixProfile)
	return frame, nil
}

func (frame *renderFrame) centerPan(profile panning.MixProfile) panning.PanMixer {
	if profile.Tracker() && frame.details.Panmixer.NumChannels() <= 2 {
		unity := volume.Matrix{
			Channels:     frame.details.Panmixer.NumChannels(),
			StaticMatrix: volume.StaticMatrix{1, 1},
		}

		if frame.buffers != nil {
			frame.buffers.unity = unity
			return &frame.buffers.unity
		}

		return unity
	}

	if frame.buffers != nil {
		return frame.buffers.center.Set(frame.details.Panmixer, panning.CenterAhead, 1)
	}

	return frame.details.Panmixer.GetMixingMatrix(panning.CenterAhead, 1)
}

func countVoice(counts *mixing.VoiceCounts, current voice.Voice, past, virtual bool) {
	if past {
		counts.PastNotes++
	} else {
		counts.Foreground++
	}

	if fading, ok := current.(interface{ IsFadeout() bool }); ok && fading.IsFadeout() {
		counts.Fading++
	}

	if virtual {
		counts.Virtual++
	} else {
		counts.Physical++
	}
}

func (frame *renderFrame) workerJobs() []mixing.VoiceJob {
	if frame.workers == nil || frame.draining {
		return nil
	}

	if frame.stereo != nil {
		if frame.stereo.DisableBlockVoices || frame.stereo.Route != nil {
			return nil
		}
	} else if frame.details.Mix.DisableBlockVoices {
		return nil
	}

	return frame.workers.Jobs(frame.details.Samples)
}

type voiceBatch[TPeriod Period] struct {
	jobs   []mixing.VoiceJob
	stems  mixing.ChannelData
	queued int
}

func (batch *voiceBatch[TPeriod]) flush(frame *renderFrame) error {
	if batch.queued == 0 {
		return nil
	}

	frame.workers.Render(batch.queued, frame.stereo, frame.details.Mix, frame.centerAheadPan)
	jobs := batch.jobs[:batch.queued]
	var err error
	for index := range jobs {
		job := &jobs[index]
		source := job.Source.(voice.RenderSampler[TPeriod])
		if batch.stems != nil {
			if ramp := mixing.VoiceRamp(source); ramp != nil {
				ramp.ApplyStem(&batch.stems[job.Slot], frame.centerAheadPan)
				if frame.buffers != nil {
					frame.buffers.slots[job.Slot].Data = batch.stems[job.Slot]
				}
			}
		}

		err = source.SetPos(job.Pos)
		source.Tick()
		if err != nil {
			for later := index + 1; later < len(jobs); later++ {
				jobs[later].RestoreInsert()
			}

			break
		}
	}

	clear(jobs)
	batch.queued = 0
	return err
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) queueVoice(batch *voiceBatch[TPeriod], frame *renderFrame, slot int, mixData []mixing.Data, send *mixing.StereoMixer) (bool, error) {
	channel := m.voiceChannel(slot)
	job := &batch.jobs[batch.queued]
	source := channel.PrepareParallel(job)
	if source == nil {
		return false, nil
	}

	pos, step, err := voice.PrepareSample(source, m.ms.PeriodConverter, frame.details)
	if err != nil {
		if prior := batch.flush(frame); prior != nil {
			job.RestoreInsert()
			err = prior
		} else {
			source.Tick()
		}

		*job = mixing.VoiceJob{}
		return false, err
	}

	if voice.SampleEndFrame(source, pos, step, frame.details.Samples) != 0 {
		job.RestoreInsert()
		*job = mixing.VoiceJob{}
		return false, nil
	}

	job.Slot, job.Source, job.Filter = slot, source, channel
	job.Pos, job.Increment, job.Pan = pos, step, source.GetFinalPan()
	job.Send = send
	if frame.stereo == nil {
		mixData[slot] = *frame.details.PrepareVoiceData(job.Pan)
		job.Stem = mixData[slot].Data
	}

	batch.queued++
	if batch.queued == len(batch.jobs) {
		return true, batch.flush(frame)
	}

	return true, nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) renderVoices(frame renderFrame) ([]mixing.Data, error) {
	var mixData []mixing.Data
	actual := len(m.actualOutputs)
	total := actual + len(m.virtualOutputs)
	if frame.stereo == nil {
		if frame.buffers != nil {
			mixData = frame.buffers.data[:total:total]
		} else {
			mixData = make(mixing.ChannelData, total)
		}
	}

	if m.pool.slots != nil && !frame.draining {
		m.selectVoices(frame)
	}

	batch := voiceBatch[TPeriod]{stems: mixData}
	if m.us.Tracer == nil {
		batch.jobs = frame.workerJobs()
	}

	remaining := 0
	for slot := range total {
		rc := m.voiceChannel(slot)

		if frame.buffers != nil && frame.stereo == nil {
			frame.details.Buffer = &frame.buffers.slots[slot]
		}

		var data *mixing.Data
		v := rc.GetVoice()
		stats := frame.details.Telemetry
		if frame.draining || v == nil || v.IsDone() {
			if rc.TailFrames() > 0 {
				if err := batch.flush(&frame); err != nil {
					return nil, err
				}

				if stats != nil {
					stats.Voices.Draining++
				}

				if send := m.echoSend(slot, frame.stereo, true); send != nil {
					send.begin(frame.details.Samples, frame.details.SampleRate, frame.details.StereoSeparation, frame.stereo)
					send.bus.SetMixProfile(m.us.MixProfile)
					rc.DrainStereo(&send.bus, slot)
				} else if frame.stereo != nil {
					rc.DrainStereo(frame.stereo, slot)
				} else {
					data = rc.DrainPremix(frame.centerAheadPan, frame.details)
				}
			} else if stats != nil {
				stats.Voices.Free++
			}
		} else {
			virtual := m.pool.slots != nil && m.pool.slots[slot].virtual
			if stats != nil {
				countVoice(&stats.Voices, v, slot >= actual, virtual)
			}

			rc.GlobalVolume = frame.sampleGain
			if slot < len(m.channels) && m.channels[slot].volumeGated || m.sampleMix != nil && v.IsMuted() {
				rc.GlobalVolume = 0
			}

			if m.sampleMix != nil {
				if source, ok := v.(interface {
					PrepareVolumeRamp(frequency.Frequency, int, volume.Volume, panning.MixProfile) bool
				}); ok {
					profile := m.us.MixProfile
					if rc.PluginFilter != nil || rc.OutputFilter != nil || frame.stereo != nil && frame.stereo.Route != nil || frame.stereo == nil && frame.details.Mix.Channels != 2 {
						profile = panning.Default
					}

					if source.PrepareVolumeRamp(frame.details.SampleRate, frame.details.Samples, rc.GlobalVolume, profile) {
						rc.GlobalVolume = 1
						if ramp := mixing.VoiceRamp(v); ramp != nil && ramp.Length() == 0 && ramp.Target() == (mixing.StereoFrame{}) && rc.TailFrames() == 0 {
							if sample, ok := v.(interface{ CanSkipSamples() bool }); ok && sample.CanSkipSamples() {
								virtual = true
							}
						}
					}
				}
			}

			if slot < actual {
				v.DumpState(index.Channel(slot), m.us.Tracer)
			}

			var sendBus *mixing.StereoMixer
			offsets := &m.buffers.swapOffset
			if send := m.echoSend(slot, frame.stereo, false); send != nil && !virtual {
				send.begin(frame.details.Samples, frame.details.SampleRate, frame.details.StereoSeparation, frame.stereo)
				send.bus.SetMixProfile(m.us.MixProfile)
				sendBus = &send.bus
				if m.sampleMix != nil {
					sendBus.BeginIntegerMix()
				}

				offsets = &send.swapOffset
			}

			if len(batch.jobs) > 0 && !virtual && (sendBus == nil || frame.stereo != nil) {
				queued, err := m.queueVoice(&batch, &frame, slot, mixData, sendBus)
				if err != nil {
					return nil, err
				}

				if queued {
					continue
				}
			}

			if err := batch.flush(&frame); err != nil {
				return nil, err
			}

			if frame.stereo != nil && frame.stereo.Graph != nil {
				offsets = nil
			}

			rc.SetSampleOffsets(offsets)
			var err error
			switch {
			case virtual:
				err = voice.AdvanceAndTick(v, m.ms.PeriodConverter, frame.details)
			case sendBus != nil:
				err = rc.RenderStereoAndTick(m.ms.PeriodConverter, frame.details, sendBus, slot)
			case frame.stereo != nil:
				err = rc.RenderStereoAndTick(m.ms.PeriodConverter, frame.details, frame.stereo, slot)
			default:
				data, err = rc.RenderAndTick(m.ms.PeriodConverter, frame.centerAheadPan, frame.details)
				if data != nil {
					if ramp := mixing.VoiceRamp(v); ramp != nil {
						ramp.ApplyStem(data, frame.centerAheadPan)
					}
				}
			}

			if err != nil {
				return nil, err
			}
		}

		if frame.stereo != nil {
			remaining = max(remaining, rc.TailFrames())
			continue
		}

		if data == nil {
			mixData[slot] = frame.silentData()
		} else {
			mixData[slot] = *data
		}
	}

	if err := batch.flush(&frame); err != nil {
		return nil, err
	}

	if frame.draining {
		m.publishDrain(frame.details.Samples)
	} else {
		m.publishTick(frame.details.Samples, int(frame.details.SampleRate))
	}

	if frame.stereo != nil {
		frame.stereo.FinishIntegerMix(&m.buffers.swapOffset)
	} else if m.buffers.swapOffset.Active() {
		mixData = m.buffers.mixSwapOffset(frame, mixData)
	}

	if frame.stereo == nil && m.sampleMix != nil && frame.details.Mix.Channels == 2 && m.us.MixProfile.Tracker() {
		mixing.ChannelData(mixData).UseIntegerStems()
	}

	mixData = m.echoes.mix(frame.stereo, frame.details.Samples, frame.details.SampleRate, mixData)
	if mix := m.soundBlaster; mix != nil {
		mix.SetPlaybackRate(int(frame.details.SampleRate))
		if frame.stereo != nil {
			mix.stereo(frame.stereo.Frames)
		} else {
			mixData = mix.premix(frame, mixData)
		}
	}

	if frame.stereo != nil {
		remaining = max(remaining, m.echoes.pending(), m.buffers.swapOffset.Pending())
	}

	if remaining > 0 {
		frame.stereo.SetVoiceTails(m, remaining)
	}

	return mixData, nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) DrainVoiceTails(bus *mixing.StereoMixer) {
	m.publishDrain(len(bus.Frames))
	bus.SetMixProfile(m.us.MixProfile)
	var counts mixing.VoiceCounts
	remaining := 0
	for slot := range m.VoiceSlots() {
		output := m.voiceChannel(slot)
		if output.TailFrames() == 0 {
			counts.Free++
			continue
		}

		counts.Draining++
		if send := m.echoSend(slot, bus, true); send != nil {
			send.begin(len(bus.Frames), m.echoes.rate, send.separation, bus)
			send.bus.SetMixProfile(m.us.MixProfile)
			output.DrainStereo(&send.bus, slot)
		} else {
			output.DrainStereo(bus, slot)
		}

		remaining = max(remaining, output.TailFrames())
	}

	if m.buffers.swapOffset.Active() {
		bus.FinishIntegerMix(&m.buffers.swapOffset)
		remaining = max(remaining, m.buffers.swapOffset.Pending())
	}

	if m.sampleMix != nil {
		bus.UseIntegerOutput()
	}

	if len(m.echoes.slots) != 0 {
		m.echoes.mix(bus, len(bus.Frames), m.echoes.rate, nil)
		remaining = max(remaining, m.echoes.pending())
	}

	if m.soundBlaster != nil {
		m.soundBlaster.stereo(bus.Frames)
	}

	if remaining > 0 {
		bus.SetVoiceTails(m, remaining)
	}

	if bus.Telemetry != nil {
		bus.Telemetry.Voices = counts
	}
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) mixHardwareSynths(frame renderFrame, premix *output.PremixData) error {
	if len(m.hardwareSynths) == 0 {
		return nil
	}

	for idx, synth := range m.hardwareSynths {
		slot := idx
		if frame.stereo == nil {
			slot += len(m.actualOutputs) + len(m.virtualOutputs)
		}

		if frame.buffers != nil {
			frame.details.Buffer = &frame.buffers.slots[slot]
		}

		data, adjust, err := synth.RenderTick(frame.centerAheadPan, frame.details)
		if err != nil {
			return err
		}

		if frame.stereo != nil {
			if err := frame.stereo.AddPremix(data); err != nil {
				return err
			}
		} else if frame.buffers != nil {
			frame.buffers.data[slot] = data
			premix.Data = append(premix.Data, frame.buffers.data[slot:slot+1:slot+1])
		} else {
			premix.Data = append(premix.Data, mixing.ChannelData{data})
		}

		if adjust != nil {
			premix.MixerVolume = adjust(premix.MixerVolume)
		}
	}

	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) normalizePremix(frame *renderFrame) {
	if len(frame.premix.Data) != 0 {
		return
	}

	if frame.buffers != nil {
		frame.details.Buffer = &frame.buffers.slots[0]
		frame.buffers.data[0] = frame.silentData()
		frame.premix.Data = append(frame.premix.Data, frame.buffers.data[:1:1])
	} else {
		frame.premix.Data = append(frame.premix.Data, mixing.ChannelData{frame.silentData()})
	}
}
