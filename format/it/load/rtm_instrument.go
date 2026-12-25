package load

import (
	"encoding/binary"
	"errors"
	"math"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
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

func rtmEnvelope[Value any](record []byte, scale func(int32) Value) envelope.Envelope[Value] {
	flags := record[100]
	curve := envelope.Envelope[Value]{Enabled: flags&1 != 0 && record[0] != 0}
	curve.Values = make([]envelope.Point[Value], min(record[0], 12))
	long := binary.LittleEndian.Uint32
	for node := range curve.Values {
		point := record[1+node*8:]
		curve.Values[node] = envelope.Point[Value]{Pos: int(min(long(point), math.MaxUint16)), Y: scale(int32(long(point[4:])))}
	}

	curve.NormalizeTicks(false)
	curve.Sustain = curve.NodeLoop(flags&2 != 0, record[97], record[97], true)
	curve.Loop = curve.NodeLoop(flags&4 != 0, record[98], record[99], true)
	return curve
}

func rtmInstruments(src *amsReader, loaded *layout.Song[period.Hertz], count int, features []feature.Feature) error {
	const sampleLimit = 4096
	remaining := uint64(imfMT2Limit)
	var total int
	for instrument := range count {
		name, fields, err := rtmObject(src, "RTIN", 327)
		if err != nil {
			return err
		}

		var record [341]byte
		copy(record[:], fields)
		total += int(record[0])
		if total > sampleLimit {
			return errors.New("RTM: excessive sample count")
		}

		var voice amsPCM
		voice.VolEnv = rtmEnvelope(record[123:225], func(value int32) volume.Volume {
			return volume.Volume(max(0, min(64, value)))
		})
		voice.PanEnv = rtmEnvelope(record[225:327], func(value int32) panning.Panning {
			return panning.Panning((max(-32, min(32, value)) + 32) * 4)
		})
		voice.VolEnvFinishFadesOut = true
		fade := binary.LittleEndian.Uint16(record[331:]) / 2
		voice.FadeOut = fadeout.Settings{Mode: fadeout.ModeAlwaysActive, Amount: mixVolume.Volume(fade) / 32768}
		if !voice.VolEnv.Enabled && fade == 0 {
			voice.FadeOut.Amount = 1
		}

		number := byte(instrument + 1)
		var keyboard layout.SemitoneSamples
		for slot := range record[0] {
			prototype := voice
			sample, err := rtmSample(src, record[:], &prototype)
			if err != nil {
				return err
			}

			if sample.Header.Length == 0 {
				continue
			}

			position := len(loaded.Instruments)
			if err := addMDLDBMSample(loaded, features, &remaining, number, slot+1, &sample, prototype, 0, 0, name); err != nil {
				return err
			}

			for key, mapped := range record[3:123] {
				if slot == mapped {
					keyboard[key] = layout.NewSemitoneSample(position, note.Semitone(key))
				}
			}
		}

		loaded.InstrumentNoteMap[number] = keyboard
	}

	return nil
}

func rtmSample(src *amsReader, instrument []byte, voice *amsPCM) (itfile.FullSample, error) {
	var sample itfile.FullSample
	name, fields, err := rtmObject(src, "RTSM", 26)
	if err != nil {
		return sample, err
	}

	long := binary.LittleEndian.Uint32
	size, flags := long(fields[4:]), fields[0]
	rate := math.Round(float64(long(fields[20:])) * math.Exp2((48-float64(fields[24]))/12))
	if size > uint32(len(src.data)) || flags&2 != 0 && size%2 != 0 || rate > math.MaxInt32 || fields[8] > 2 {
		return sample, errors.New("RTM: invalid PCM dimensions or loop type")
	}

	sample.Data = src.take(int(size))
	header := &sample.Header
	copy(header.Filename[:], name)
	header.Flags, header.ConvertFlags = itfile.SampleFlagSampleExists, itfile.ConvertFlagSignedSamples
	header.Length, header.C5Speed = size, uint32(rate)
	header.GlobalVolume, header.Volume = itfile.Volume(min(fields[2], 64)), itfile.Volume(min(fields[3], 64))
	header.LoopBegin, header.LoopEnd = long(fields[12:]), long(fields[16:])
	if flags&2 != 0 {
		header.Flags |= itfile.SampleFlag16Bit
		header.Length /= 2
		header.LoopBegin /= 2
		header.LoopEnd /= 2
	}

	if flags&4 != 0 {
		header.ConvertFlags |= itfile.ConvertFlagSampleDelta
	}

	if fields[8] != 0 {
		header.Flags |= itfile.SampleFlagUseLoop
		if fields[8] == 2 {
			header.Flags |= itfile.SampleFlagPingPongLoop
		}
	}

	if instrument[1]&1 != 0 {
		voice.Panning.Set(rtmPan(fields[25]))
	}

	if instrument[1]&2 != 0 {
		header.GlobalVolume = 0
	}

	header.VibratoType, header.VibratoSpeed = instrument[327], instrument[330]/2
	header.VibratoDepth, header.VibratoSweep = min(instrument[329], 63)*2, 255
	if sweep := int(instrument[328]); sweep != 0 {
		header.VibratoSweep = byte(min(255, (int(header.VibratoDepth)*256+sweep/2)/sweep))
	}

	return sample, nil
}
