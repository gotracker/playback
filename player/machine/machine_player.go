package machine

import (
	"fmt"

	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/voice"
)

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) renderPlayerVoices(frame renderFrame, renderer render.VoiceRenderer) ([]mixing.Data, error) {
	count, rate := frame.details.Samples, int(frame.details.SampleRate)
	renderer.Begin(rate, count)
	for slot := range m.actualOutputs {
		if m.rack != nil && m.rack.assignment[slot] != frame.card {
			continue
		}

		current := m.actualOutputs[slot].GetVoice()
		if current == nil || current.IsDone() {
			continue
		}

		current.DumpState(index.Channel(slot), m.us.Tracer)
		if stats := frame.details.Telemetry; stats != nil {
			countVoice(&stats.Voices, current, false, false)
		}

		gain := frame.sampleGain
		if m.channels[slot].volumeGated || current.IsMuted() {
			gain = 0
		}

		target := renderer
		if send := m.echoSend(slot, frame.stereo, false); send != nil {
			st3, ok := renderer.(render.ScreamTrackerRenderer)
			if !ok {
				return nil, fmt.Errorf("renderer %T does not support effect sends",
					renderer)
			}

			if !send.active {
				send.begin(count, frame.details.SampleRate, frame.details.StereoSeparation, frame.stereo)
				send.st3 = st3.BeginSend(send.st3)
			}

			target = render.ScreamTrackerRenderer{ST3Mixer: send.st3}
		}

		if err := voice.FinishTick(current, target.MixVoice(current, gain)); err != nil {
			return nil, err
		}
	}

	if frame.stereo != nil {
		renderer.Render(frame.stereo.Frames)
		return nil, nil
	}

	frames := renderer.OutputBuffer(count)
	renderer.Render(frames)
	if frame.buffers != nil {
		frame.details.Buffer = &frame.buffers.slots[0]
	}

	data := frame.details.PrepareData()
	data.Volume = 1
	data.PanMatrix = volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, 1}}
	for idx, pair := range frames {
		data.Data[idx] = volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{pair[0], pair[1]}}
	}

	if frame.buffers != nil {
		frame.buffers.data[0] = *data
		return frame.buffers.data[:1:1], nil
	}

	return []mixing.Data{*data}, nil
}
