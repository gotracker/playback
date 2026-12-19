package machine

import (
	"fmt"

	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/output"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/voice/mixer"
)

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) render(s *sampler.Sampler) (*output.PremixData, error) {
	frame, err := m.prepareRenderFrame(s)
	if err != nil {
		return nil, err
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
		return nil, nil
	}

	m.normalizePremix(&frame)
	result := frame.premix
	return &result, nil
}

type renderFrame struct {
	renderRow      render.RowRender
	premix         output.PremixData
	details        mixer.Details
	centerAheadPan panning.PanMixer
	stereo         *mixing.StereoMixer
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

	if frame.stereo != nil {
		frame.stereo.Begin(samples, s.StereoSeparation)
		if len(m.hardwareSynths) == 0 {
			return frame, nil
		}
	} else {
		row := render.RowRender{
			Order: int(m.ticker.current.Order),
			Row:   int(m.ticker.current.Row),
			Tick:  m.ticker.current.Tick,
		}

		if row.Tick == 0 {
			row.RowText = m.rowStringer
		}

		frame.renderRow = row
		frame.premix.Userdata = &row
	}

	frame.centerAheadPan = frame.details.Panmixer.GetMixingMatrix(panning.CenterAhead, s.StereoSeparation)
	return frame, nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) renderVoices(frame renderFrame) ([]mixing.Data, error) {
	var mixData []mixing.Data
	actual := len(m.actualOutputs)
	for slot := range actual + len(m.virtualOutputs) {
		var rc *render.Channel[TPeriod]
		if slot < actual {
			rc = &m.actualOutputs[slot]
		} else {
			rc = &m.virtualOutputs[slot-actual]
		}

		var data *mixing.Data
		if v := rc.GetVoice(); v != nil {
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

		if data != nil {
			mixData = append(mixData, *data)
			continue
		}

		mixData = append(mixData, mixing.Data{
			Data:       frame.details.Mix.NewMixBuffer(frame.details.Samples),
			PanMatrix:  frame.centerAheadPan,
			SamplesLen: frame.details.Samples,
		})
	}

	return mixData, nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) mixHardwareSynths(frame renderFrame, premix *output.PremixData) error {
	if len(m.hardwareSynths) == 0 {
		return nil
	}

	for _, synth := range m.hardwareSynths {
		data, adjust, err := synth.RenderTick(frame.centerAheadPan, frame.details)
		if err != nil {
			return err
		}

		if frame.stereo != nil {
			if err := frame.stereo.AddPremix(data); err != nil {
				return err
			}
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

	frame.premix.Data = append(frame.premix.Data, mixing.ChannelData{
		mixing.Data{
			Data:       frame.details.Mix.NewMixBuffer(frame.details.Samples),
			PanMatrix:  frame.centerAheadPan,
			Volume:     volume.Volume(0),
			Pos:        0,
			SamplesLen: frame.details.Samples,
		},
	})
}
