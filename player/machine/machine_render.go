package machine

import (
	"fmt"
	"slices"
	"time"

	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/output"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/mixer"
)

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) render(s *sampler.Sampler) (*output.PremixData, error) {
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
	frame, err := m.prepareRenderFrame(s)
	if err != nil {
		return nil, err
	}

	frame.details.Telemetry = stats
	if stats != nil && cap(m.buffers.slots) > oldSlots {
		stats.BufferGrowth++
	}

	mixData, err := m.renderVoices(frame)
	if err != nil {
		return nil, err
	}

	if len(mixData) > 0 {
		frame.premix.Data = append(frame.premix.Data, mixData)
	}

	if err := m.mixHardwareSynths(frame, &frame.premix); err != nil {
		return nil, err
	}

	if frame.stereo != nil {
		frame.stereo.ApplyMaster(frame.premix.MixerVolume)
		if stats != nil {
			stats.OutputBlocks.Record(time.Since(start))
		}

		if s.OnStereo != nil {
			s.OnStereo(frame.renderRow, frame.stereo)
		}

		return nil, nil
	}

	m.normalizePremix(&frame)
	if stats != nil {
		stats.OutputBlocks.Record(time.Since(start))
	}

	if frame.buffers != nil {
		frame.buffers.result = frame.premix
		return &frame.buffers.result, nil
	}

	result := frame.premix
	return &result, nil
}

type renderBuffers struct {
	row    render.RowRender
	result output.PremixData
	center mixing.PanBuffer
	slots  []mixer.Buffer
	data   mixing.ChannelData
}

func (buf *renderBuffers) prepare(slots int) {
	if len(buf.slots) < slots {
		buf.slots = slices.Grow(buf.slots, slots-len(buf.slots))[:slots]
		buf.data = make(mixing.ChannelData, slots)
	}
}

type renderFrame struct {
	buffers        *renderBuffers
	renderRow      render.RowRender
	premix         output.PremixData
	details        mixer.Details
	centerAheadPan panning.PanMixer
	stereo         *mixing.StereoMixer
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

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) prepareRenderFrame(s *sampler.Sampler) (renderFrame, error) {
	tickDuration := m.songData.GetTickDuration(m.bpm)
	if tickDuration <= 0 {
		return renderFrame{}, fmt.Errorf("unexpected tick duration: %v", tickDuration)
	}

	samples := int(float64(s.SampleRate) * tickDuration.Seconds())
	frame := renderFrame{
		stereo: s.Stereo,
		premix: output.PremixData{
			SamplesLen:  samples,
			MixerVolume: m.gv.ToVolume() * m.mv,
		},
		details: mixer.Details{
			Mix:              s.Mixer(),
			Panmixer:         s.GetPanMixer(),
			SampleRate:       frequency.Frequency(s.SampleRate),
			StereoSeparation: s.StereoSeparation,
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
		frame.centerAheadPan = frame.details.Panmixer.GetMixingMatrix(panning.CenterAhead, s.StereoSeparation)
		return frame, nil
	}

	frame.buffers = &m.buffers
	frame.centerAheadPan = m.buffers.center.Set(frame.details.Panmixer, panning.CenterAhead, s.StereoSeparation)
	return frame, nil
}

func countVoice(counts *mixing.VoiceCounts, current voice.Voice, virtual bool) {
	if current == nil || current.IsDone() {
		counts.Free++
	} else if fading, ok := current.(interface{ IsFadeout() bool }); ok && fading.IsFadeout() {
		counts.Draining++
	} else if virtual {
		counts.Virtual++
	} else {
		counts.Physical++
	}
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

	for slot := range total {
		var rc *render.Channel[TPeriod]
		if slot < actual {
			rc = &m.actualOutputs[slot]
		} else {
			rc = &m.virtualOutputs[slot-actual]
		}

		if frame.buffers != nil && frame.stereo == nil {
			frame.details.Buffer = &frame.buffers.slots[slot]
		}

		var data *mixing.Data
		v := rc.GetVoice()
		if stats := frame.details.Telemetry; stats != nil {
			countVoice(&stats.Voices, v, slot >= actual)
		}

		if v != nil {
			rc.GlobalVolume = m.gv.ToVolume()
			if slot < actual {
				v.DumpState(index.Channel(slot), m.us.Tracer)
			}

			if frame.stereo != nil {
				err := rc.RenderStereoAndTick(m.ms.PeriodConverter, frame.details, frame.stereo, slot)
				if err != nil {
					return nil, err
				}

				continue
			}

			var err error
			data, err = rc.RenderAndTick(m.ms.PeriodConverter, frame.centerAheadPan, frame.details)
			if err != nil {
				return nil, err
			}
		}

		if frame.stereo != nil {
			continue
		}

		if data == nil {
			mixData[slot] = frame.silentData()
		} else {
			mixData[slot] = *data
		}
	}

	return mixData, nil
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
