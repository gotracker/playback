package machine

import (
	"errors"
	"slices"

	"github.com/gotracker/opl2"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/component"
	"github.com/gotracker/playback/voice/mixer"
)

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) setupOPL2(s *sampler.Sampler) error {
	if s == nil {
		return errors.New("sampler is nil")
	}

	var active opl2Synth
	var stereo *component.OPL3Slots
	var rhythm *component.OPL2Rhythm
	if m.us.OpenMPTOPL3 && !m.opl2Rhythm {
		active.opal = newOpalOutput(int(s.SampleRate))
		stereo = &component.OPL3Slots{Chip: active.opal.chip}
	} else {
		active.chip = opl2.NewChip(uint32(s.SampleRate), false)
		active.chip.WriteReg(0x01, 0x20)
		active.chip.WriteReg(0x04, 0x00)
		active.chip.WriteReg(0x08, 0x40)
		if m.opl2Rhythm {
			active.chip.WriteReg(0xBD, 0x20)
			rhythm = &component.OPL2Rhythm{Chip: active.chip}
		} else {
			active.chip.WriteReg(0xBD, 0x00)
		}
	}

	previous := m.opl2
	m.opl2, m.opl2Rate = active.chip, s.SampleRate
	slots := new(component.OPL2Slots)
	bind := func(current voice.Voice) {
		if rhythm != nil {
			if voice, ok := current.(interface{ BindOPL2Rhythm(*component.OPL2Rhythm) }); ok {
				voice.BindOPL2Rhythm(rhythm)
			}

			return
		}

		if stereo != nil {
			if voice, ok := current.(interface{ BindOPL3(*component.OPL3Slots) }); ok {
				voice.BindOPL3(stereo)
			}

			return
		}

		if shared, ok := current.(interface {
			BindOPL2(*opl2.Chip, *component.OPL2Slots)
		}); ok {
			shared.BindOPL2(active.chip, slots)
		} else if single, ok := current.(voice.VoiceOPL2er); ok {
			single.SetOPL2Chip(active.chip)
		}
	}

	for i := range m.actualOutputs {
		bind(m.actualOutputs[i].GetVoice())
	}

	for i := range m.virtualOutputs {
		bind(m.virtualOutputs[i].GetVoice())
	}

	active.gain = 1
	if song, ok := m.songData.(interface{ OPL2Gain() volume.Volume }); ok {
		active.gain = song.OPL2Gain()
	}

	for idx, synth := range m.hardwareSynths {
		if fm, ok := synth.(opl2Synth); ok && fm.chip == previous {
			m.hardwareSynths[idx] = active
			return nil
		}
	}

	m.hardwareSynths = append(m.hardwareSynths, active)

	return nil
}

type opl2Synth struct {
	chip *opl2.Chip
	opal *opalOutput
	gain volume.Volume
}

type opalOutput struct {
	chip              *opl2.Opal
	rate, phase       int64
	previous, current [2]int16
}

func newOpalOutput(rate int) *opalOutput {
	return &opalOutput{chip: opl2.NewOpal(49716), rate: int64(rate)}
}

func (stream *opalOutput) render(buffer mixing.MixBuffer) {
	for frame := range buffer {
		for stream.phase >= stream.rate {
			stream.previous = stream.current
			stream.current[0], stream.current[1] = stream.chip.Output()
			stream.phase -= stream.rate
		}

		fraction := (stream.phase*65536 + stream.rate/2) / stream.rate
		buffer[frame] = volume.Matrix{Channels: 2}
		for side, previous := range stream.previous {
			delta := int64(stream.current[side]) - int64(previous)
			sample := int64(previous) + delta*fraction/65536
			buffer[frame].StaticMatrix[side] = volume.Volume(sample) * (6169.0 / (1 << 27))
		}

		stream.phase += 49716
	}
}

func (o opl2Synth) RenderTick(centerAheadPan panning.PanMixer, details mixer.Details) (mixing.Data, mixerVolumeAdjuster, error) {
	data := details.PrepareData()
	if o.opal != nil {
		o.opal.render(data.Data)
		data.PanMatrix = volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, 1}}
		data.Volume = o.gain
		return *data, nil, nil
	}

	var opl2data []int32
	if buf := details.Buffer; buf != nil {
		if details.Telemetry != nil && cap(buf.Hardware) < details.Samples {
			details.Telemetry.BufferGrowth++
		}

		buf.Hardware = slices.Grow(buf.Hardware[:0], details.Samples)[:details.Samples]
		opl2data = buf.Hardware
		clear(opl2data)
	} else {
		opl2data = make([]int32, details.Samples)
	}

	if chip := o.chip; chip != nil {
		chip.GenerateBlock2(uint(details.Samples), opl2data)
	}

	for i, s := range opl2data {
		sv := volume.Volume(s) / 32768.0
		data.Data[i].Assign(1, []volume.Volume{sv})
	}

	data.PanMatrix = centerAheadPan
	data.Volume = 1
	if o.gain != 0 {
		data.Volume = o.gain
	}

	return *data, nil, nil
}
