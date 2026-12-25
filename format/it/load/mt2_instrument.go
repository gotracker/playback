package load

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/format/it/panning"
	"github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/sampling"
	mixVolume "github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/voice/fadeout"
)

const (
	mt2GroupSize = 8
	mt2EnvSize   = 72
)

type mt2Instrument struct {
	name    string
	voice   amsPCM
	record  []byte
	groups  []byte
	actions uint16
	plugin  bool
}

func readMT2Instruments(src *amsReader, version uint16, count int) ([]mt2Instrument, error) {
	bank := make([]mt2Instrument, count)
	for slot := range 255 {
		name := src.take(32)
		size := int(src.u32())
		if size < 0 || size > imfMT2Limit {
			return nil, errors.New("MT2: invalid instrument size")
		}

		if size == 32 {
			size += 108 + 4*mt2EnvSize
		}

		if size != 0 && version > 0x201 {
			size += 4
		}

		block := amsReader{data: src.take(size)}
		if src.err != nil {
			return nil, src.err
		}

		if slot >= count {
			continue
		}

		inst := &bank[slot]
		inst.name = mt2Name(name)
		if err := inst.read(&block, version); err != nil {
			return nil, fmt.Errorf("MT2 instrument %d: %w",
				slot+1,
				err)
		}
	}

	return bank, nil
}

func (inst *mt2Instrument) read(block *amsReader, version uint16) error {
	voice := &inst.voice
	voice.FadeOut = fadeout.Settings{Mode: fadeout.ModeAlwaysActive, Amount: 1}
	if len(block.data) == 0 {
		return nil
	}

	inst.record = block.take(106)
	if block.err != nil || binary.LittleEndian.Uint16(inst.record) > 256 {
		return errors.New("invalid sample group header")
	}

	inst.actions = binary.LittleEndian.Uint16(inst.record[104:])
	var flags uint16
	if version >= 0x201 {
		flags = block.u16()
	}

	mask := uint32(3)
	if version >= 0x202 {
		mask = block.u32()
	}

	for kind := range 4 {
		if mask&(1<<kind) == 0 {
			continue
		}

		env := block.take(mt2EnvSize)
		if block.err != nil {
			return block.err
		}

		switch kind {
		case 0:
			voice.VolEnv = imfMT2Envelope(env[8:], env[1], env[2], env[3], env[4], env[0], func(value uint16) volume.Volume {
				return volume.Volume(min(value, 64))
			})
		case 1:
			voice.PanEnv = imfMT2Envelope(env[8:], env[1], env[2], env[3], env[4], env[0], func(value uint16) panning.Panning {
				return panning.Panning(min(value, 64) * 4)
			})
		case 2, 3:
			if kind == 3 && env[0]&1 == 0 {
				continue
			}

			voice.PitchFiltMode = kind == 3
			voice.PitchFiltEnv = imfMT2Envelope(env[8:], env[1], env[2], env[3], env[4], env[0], func(value uint16) int8 {
				return int8(min(value, 64)) - 32
			})
		}
	}

	voice.VolEnvFinishFadesOut = true
	if voice.VolEnv.Enabled || inst.actions&3 == 3 {
		voice.FadeOut.Amount = mixVolume.Volume(binary.LittleEndian.Uint16(inst.record[102:])) / 32768
	}

	if flags != 0 {
		block.take(32)
		inst.plugin = flags&4 != 0
	}

	return block.err
}

func (header *mt2Header) instruments(src *amsReader, drums []byte, loaded *layout.Song[period.Hertz], features []feature.Feature) error {
	bank, err := readMT2Instruments(src, header.Version, int(header.Instruments))
	if err != nil {
		return err
	}

	samples, err := readMT2Samples(src, int(header.Samples))
	if err != nil {
		return err
	}

	for number := range bank {
		inst := &bank[number]
		if inst.record != nil {
			count := int(binary.LittleEndian.Uint16(inst.record))
			inst.groups = src.take(count * mt2GroupSize)
		}
	}

	if src.err != nil {
		return io.ErrUnexpectedEOF
	}

	for slot := range samples {
		if err := samples[slot].readPCM(src); err != nil {
			return fmt.Errorf("MT2 sample %d: %w",
				slot+1,
				err)
		}
	}

	remaining := uint64(imfMT2Limit)
	for slot := range bank {
		if err := bank[slot].assign(loaded, features, &remaining, samples, byte(slot+1), slot); err != nil {
			return err
		}
	}

	if drums != nil {
		for lane := range mt2DrumLanes {
			slot := int(binary.LittleEndian.Uint16(drums[2+lane*2:]))
			inst := mt2Instrument{name: fmt.Sprintf("Drum #%d", lane+1)}
			inst.voice.FadeOut = fadeout.Settings{Mode: fadeout.ModeAlwaysActive, Amount: 1}
			if err := inst.assign(loaded, features, &remaining, samples, byte(len(bank)+lane+1), slot); err != nil {
				return err
			}
		}
	}

	return nil
}

func (inst *mt2Instrument) assign(loaded *layout.Song[period.Hertz], features []feature.Feature, remaining *uint64, samples []mt2Sample, number byte, fallback int) error {
	var keyboard layout.SemitoneSamples
	if inst.plugin {
		loaded.InstrumentNoteMap[number] = keyboard
		return nil
	}

	var zones [256]int
	var nearest bool
	first := len(loaded.Instruments)
	for key := range keyboard {
		group, slot := 0, fallback
		var fine int8
		level := itfile.Volume(64)
		if inst.record != nil {
			if key < 12 || key >= 108 {
				continue
			}

			group = int(inst.record[2+key-12])
			if group >= len(inst.groups)/mt2GroupSize {
				continue
			}

			fields := inst.groups[group*mt2GroupSize:]
			slot, fine = int(fields[0]), int8(fields[2])
			level = itfile.Volume((min(fields[1], 128) + 2) / 4)
		}

		if slot >= len(samples) || samples[slot].Header.Length == 0 {
			continue
		}

		sample := &samples[slot]
		if zones[group] == 0 {
			voice := inst.voice
			wave, err := sample.tuned(&voice, fine)
			if err != nil {
				return err
			}

			wave.Header.GlobalVolume = level
			if record := inst.record; record != nil {
				wave.Header.VibratoType, wave.Header.VibratoSweep = record[98]&3, record[99]
				wave.Header.VibratoDepth, wave.Header.VibratoSpeed = record[100], record[101]
			}

			name := inst.name
			if name == "" {
				name = sample.name
			}

			if err := addMDLDBMSample(loaded, features, remaining, number, byte(slot+1), &wave, voice, key, key, name); err != nil {
				return err
			}

			zones[group] = len(loaded.Instruments)
			nearest = nearest || sample.flags&mt2Nearest != 0
		}

		pitch := note.Semitone(key)
		if sample.flags&mt2Sync != 0 {
			pitch = mt2MiddleC
		}

		keyboard[key] = layout.NewSemitoneSample(zones[group]-1, pitch)
	}

	loaded.InstrumentNoteMap[number] = keyboard
	for _, zone := range loaded.Instruments[first:] {
		zone.Static.NewNoteAction = [...]note.Action{note.ActionCut, note.ActionContinue, note.ActionRelease, note.ActionFadeout}[inst.actions&3]
		zone.Static.DuplicateCheck = instrument.DuplicateCheck((inst.actions >> 8) & 3)
		zone.Static.DuplicateAction = [...]note.Action{note.ActionCut, note.ActionFadeout, note.ActionRelease, note.ActionFadeout}[(inst.actions>>12)&3]
		if inst.voice.PitchFiltMode {
			zone.Static.VoiceFilter = filter.Info{Name: "itresonant", Params: filter.ITResonantFilterParams{Cutoff: 0xff, ExtendedFilterRange: true}}
		}

		if nearest {
			zone.Static.Resampler = sampling.NewResampler(sampling.Nearest)
		}
	}

	return nil
}
