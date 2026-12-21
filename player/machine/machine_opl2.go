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

	o := opl2.NewChip(uint32(s.SampleRate), false)
	o.WriteReg(0x01, 0x20) // enable all waveforms
	o.WriteReg(0x04, 0x00) // clear timer flags
	o.WriteReg(0x08, 0x40) // clear CSW and set NOTE-SEL
	o.WriteReg(0xBD, 0x00) // set default notes
	previous := m.opl2
	m.opl2, m.opl2Rate = o, s.SampleRate
	slots := new(component.OPL2Slots)
	bind := func(current voice.Voice) {
		if shared, ok := current.(interface {
			BindOPL2(*opl2.Chip, *component.OPL2Slots)
		}); ok {
			shared.BindOPL2(o, slots)
		} else if single, ok := current.(voice.VoiceOPL2er); ok {
			single.SetOPL2Chip(o)
		}
	}

	for i := range m.actualOutputs {
		bind(m.actualOutputs[i].GetVoice())
	}

	for i := range m.virtualOutputs {
		bind(m.virtualOutputs[i].GetVoice())
	}

	active := opl2Synth{chip: o, gain: 1}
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
	gain volume.Volume
}

func (o opl2Synth) RenderTick(centerAheadPan panning.PanMixer, details mixer.Details) (mixing.Data, mixerVolumeAdjuster, error) {
	data := details.PrepareData()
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
