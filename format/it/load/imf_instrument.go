package load

import (
	"encoding/binary"
	"errors"
	"math"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/format/it/panning"
	"github.com/gotracker/playback/format/it/volume"
	mixVolume "github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/voice/envelope"
	"github.com/gotracker/playback/voice/fadeout"
)

func imfMT2Envelope[Value any](nodes []byte, count, sustain, start, end, flags byte, scale func(uint16) Value) envelope.Envelope[Value] {
	curve := envelope.Envelope[Value]{Enabled: flags&1 != 0 && count != 0}
	curve.Values = make([]envelope.Point[Value], min(count, 16))
	var next int
	for number := range curve.Values {
		point := nodes[number*4:]
		tick := max(next, int(binary.LittleEndian.Uint16(point)))
		curve.Values[number] = envelope.Point[Value]{Pos: tick, Y: scale(binary.LittleEndian.Uint16(point[2:]))}
		next = tick + 1
	}

	curve.NormalizeTicks(false)
	curve.Sustain = curve.NodeLoop(flags&2 != 0, sustain, sustain, true)
	curve.Loop = curve.NodeLoop(flags&4 != 0, start, end, true)
	return curve
}

func imfVoice(record []byte) amsPCM {
	var voice amsPCM
	for kind := range 3 {
		points, env := record[160+kind*64:], record[352+kind*8:]
		count := max(env[0], 2)
		switch kind {
		case 0:
			voice.VolEnv = imfMT2Envelope(points, count, env[1], env[2], env[3], env[4], func(value uint16) volume.Volume {
				return volume.Volume(min(value, 64))
			})
		case 1:
			voice.PanEnv = imfMT2Envelope(points, count, env[1], env[2], env[3], env[4], func(value uint16) panning.Panning {
				return panning.Panning(byte(value) & 0xfc)
			})
		case 2:
			voice.PitchFiltEnv = imfMT2Envelope(points, count, env[1], env[2], env[3], env[4], func(value uint16) int8 {
				return int8(^byte(value)>>2) - 32
			})
			voice.PitchFiltMode = voice.PitchFiltEnv.Enabled
		}
	}

	voice.VolEnvFinishFadesOut = true
	fade := binary.LittleEndian.Uint16(record[376:])
	voice.FadeOut = fadeout.Settings{Mode: fadeout.ModeAlwaysActive, Amount: mixVolume.Volume(fade) / 32768}
	if !voice.VolEnv.Enabled && fade == 0 {
		voice.FadeOut.Amount = 1
	}

	return voice
}

func loadIMFInstruments(src *amsReader, loaded *layout.Song[period.Hertz], count int, features []feature.Feature) error {
	const maxSamples = 4096
	remaining := uint64(imfMT2Limit)
	var total int
	for index := range count {
		record := src.take(384)
		if src.err != nil {
			return src.err
		}

		samples := int(binary.LittleEndian.Uint16(record[378:]))
		total += samples
		if samples > 256 || total > maxSamples {
			return errors.New("IMF: excessive sample count")
		}

		number := byte(index + 1)
		voice := imfVoice(record)
		name := imfName(record[:32])
		var keyboard layout.SemitoneSamples
		for slot := range samples {
			prototype := voice
			sample, err := readIMFSample(src, &prototype)
			if err != nil {
				return err
			}

			if sample.Header.Length == 0 {
				continue
			}

			position := len(loaded.Instruments)
			if err := addMDLDBMSample(loaded, features, &remaining, number, byte(slot+1), &sample, prototype, 0, 0, name); err != nil {
				return err
			}

			if prototype.PitchFiltMode {
				loaded.Instruments[position].Static.VoiceFilter = filter.Info{Name: "itresonant", Params: filter.ITResonantFilterParams{Cutoff: 0xff}}
			}

			for key, mapped := range record[32 : 32+len(keyboard)-12] {
				if int(mapped) == slot {
					keyboard[key+12] = layout.NewSemitoneSample(position, note.Semitone(key+12))
				}
			}
		}

		loaded.InstrumentNoteMap[number] = keyboard
	}

	return nil
}

func readIMFSample(src *amsReader, voice *amsPCM) (itfile.FullSample, error) {
	var sample itfile.FullSample
	fields := src.take(64)
	if src.err != nil {
		return sample, src.err
	}

	long := binary.LittleEndian.Uint32
	header := &sample.Header
	copy(header.Filename[:], fields[:13])
	header.Length, header.C5Speed = long(fields[16:]), long(fields[28:])
	header.LoopBegin, header.LoopEnd = long(fields[20:]), long(fields[24:])
	header.GlobalVolume, header.Volume = 64, itfile.Volume(min(fields[32], 64))
	header.Flags, header.ConvertFlags = itfile.SampleFlagSampleExists, itfile.ConvertFlagSignedSamples
	flags := fields[48]
	if header.C5Speed > math.MaxInt32 || flags&4 != 0 && header.Length&1 != 0 {
		return sample, errors.New("IMF: invalid PCM dimensions")
	}

	sample.Data = src.take(int(header.Length))
	if flags&4 != 0 {
		header.Flags |= itfile.SampleFlag16Bit
		header.Length /= 2
		header.LoopBegin /= 2
		header.LoopEnd /= 2
	}

	if flags&1 != 0 {
		header.Flags |= itfile.SampleFlagUseLoop
		if flags&2 != 0 {
			header.Flags |= itfile.SampleFlagPingPongLoop
		}
	}

	if flags&8 != 0 {
		voice.Panning.Set(panning.Panning(fields[33]))
	}

	return sample, src.err
}
