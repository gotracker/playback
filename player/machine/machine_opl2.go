package machine

import (
	"errors"
	"slices"

	"github.com/gotracker/opl2"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/component"
	"github.com/gotracker/playback/voice/mixer"
)

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) prepareSynths(s *sampler.Sampler) error {
	if m.rack != nil {
		if m.opl2Rate != s.SampleRate && m.ms.OPL2Enabled {
			for number := range m.rack.cards {
				card := &m.rack.cards[number]
				if card.audio.FM != settings.FMOff {
					card.fm = m.cardSynth(s.SampleRate, &card.audio, number)
				}
			}
			m.opl2Rate = s.SampleRate
		}

		return nil
	}

	if m.audio.FM != settings.FMOff && m.opl2Rate != s.SampleRate && m.ms.OPL2Enabled {
		return m.setupOPL2(s)
	}

	return nil
}

func newOPL2Chip(rate int) *opl2.Chip {
	chip := opl2.NewChip(uint32(rate), false)
	chip.WriteReg(0x01, 0x20)
	chip.WriteReg(0x04, 0x00)
	chip.WriteReg(0x08, 0x40)
	chip.WriteReg(0xBD, 0x00)
	return chip
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) setupOPL2(s *sampler.Sampler) error {
	if s == nil {
		return errors.New("sampler is nil")
	}

	previous := m.opl2
	active := m.cardSynth(s.SampleRate, &m.audio, 0)
	m.opl2, m.opl2Rate = active.chip, s.SampleRate
	for idx, synth := range m.hardwareSynths {
		if fm, ok := synth.(opl2Synth); ok && fm.chip == previous {
			m.hardwareSynths[idx] = active
			return nil
		}
	}

	m.hardwareSynths = append(m.hardwareSynths, active)
	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) cardSynth(rate int, audio *settings.Playback, card int) opl2Synth {
	var active opl2Synth
	var stereo *component.OPL3Slots
	var dual *component.DualOPL2
	var rhythm *component.OPL2Rhythm
	if audio.FM == settings.FMOPL3 {
		active.opal = newOpalOutput(rate)
		stereo = audio.NewOPL3Slots(active.opal.chip)
	} else {
		active.chip = newOPL2Chip(rate)
		switch audio.FM {
		case settings.FMRhythm:
			active.chip.WriteReg(0xBD, 0x20)
			rhythm = &component.OPL2Rhythm{Chip: active.chip}
		case settings.FMDualOPL2:
			active.right = newOPL2Chip(rate)
			dual = &component.DualOPL2{Left: active.chip, Right: active.right}
		}
	}

	slots := new(component.OPL2Slots)
	bind := func(current voice.Voice) {
		if dual != nil {
			if voice, ok := current.(interface{ BindDualOPL2(*component.DualOPL2) }); ok {
				voice.BindDualOPL2(dual)
			}

			return
		}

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

	for slot := range m.VoiceSlots() {
		if m.rack == nil || m.rack.assignment[slot] == card {
			bind(m.voiceChannel(slot).GetVoice())
		}
	}

	active.gain = 1
	if active.opal != nil && audio.Gains.FMPreamp > 0 {
		active.opal.setPreamp(audio.Gains.FMPreamp)
	} else {
		active.gain = audio.Gains.SynthGain(m.songData)
	}

	return active
}

type opl2Synth struct {
	chip  *opl2.Chip
	right *opl2.Chip
	opal  *opalOutput
	gain  volume.Volume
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

	data.PanMatrix = centerAheadPan
	if o.right != nil {
		for frame, sample := range opl2data {
			data.Data[frame] = volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{volume.Volume(sample) / 32768}}
		}

		clear(opl2data)
		o.right.GenerateBlock2(uint(details.Samples), opl2data)
		for frame, sample := range opl2data {
			data.Data[frame].StaticMatrix[1] = volume.Volume(sample) / 32768
		}

		data.PanMatrix = volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, 1}}
	} else {
		for frame, sample := range opl2data {
			data.Data[frame].Assign(1, []volume.Volume{volume.Volume(sample) / 32768})
		}
	}

	data.Volume = 1
	if o.gain != 0 {
		data.Volume = o.gain
	}

	return *data, nil, nil
}
