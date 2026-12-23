package machine

import (
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/voice"
)

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) renderPlayerVoices(frame renderFrame) ([]mixing.Data, error) {
	count, rate := frame.details.Samples, int(frame.details.SampleRate)
	renderer := m.audio.Renderer
	if m.rack != nil {
		renderer = m.rack.cards[frame.card].audio.Renderer
	}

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

		if err := voice.FinishTick(current, renderer.MixVoice(current, gain)); err != nil {
			return nil, err
		}
	}

	if frame.card == 0 {
		m.publishTick(count, rate)
	}

	var frames []mixing.StereoFrame
	if frame.stereo != nil {
		frames = frame.stereo.Frames
	} else {
		frames = renderer.OutputBuffer(count)
	}

	renderer.Render(frames)
	if m.rack != nil {
		return nil, nil
	}

	if frame.stereo != nil {
		m.outputStereo(frame.stereo)
		return nil, nil
	}

	m.audio.Stereo(frames)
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
