package load

import (
	"encoding/binary"
	"errors"
	"strings"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/format/it/panning"
	"github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/instrument"
	mixVolume "github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/voice/envelope"
	"github.com/gotracker/playback/voice/fadeout"
)

func loadMDLInstruments(data *layout.Song[period.Hertz], features []feature.Feature, remaining *uint64, samples map[byte]itfile.FullSample, chunks map[string][]byte) error {
	src := amsReader{data: chunks["II"]}
	if len(src.data) == 0 || src.data[0] == 0 {
		for number := 1; number <= 255; number++ {
			sample, exists := samples[byte(number)]
			if !exists {
				continue
			}

			if err := addMDLDBMSample(data, features, remaining, byte(number), byte(number), &sample, amsPCM{}, 0, 119, ""); err != nil {
				return err
			}
		}

		return nil
	}

	var curves [3][64][]byte
	for kind, id := range [...]string{"VE", "PE", "FE"} {
		if chunks[id] == nil {
			continue
		}

		block := amsReader{data: chunks[id]}
		for range block.u8() {
			record := block.take(33)
			if block.err != nil || record[0] >= 64 || curves[kind][record[0]] != nil {
				return errors.New("MDL: invalid envelope record")
			}

			curves[kind][record[0]] = record
		}

		if block.err != nil {
			return block.err
		}
	}

	const zoneSize = 14
	var keep *[256][120]bool
	for range src.u8() {
		number, count := src.u8(), int(src.u8())
		name := strings.TrimRight(galaxyName(src.take(32)), " ")
		zones := src.take(count * zoneSize)
		if src.err != nil {
			return src.err
		}

		if _, exists := data.InstrumentNoteMap[number]; exists || number == 0 {
			return errors.New("MDL: invalid instrument number")
		}

		data.InstrumentNoteMap[number] = layout.SemitoneSamples{}
		if count == 0 {
			continue
		}

		settings := zones[len(zones)-zoneSize:]
		var voice amsPCM
		voice.VolEnv = mdlEnvelope(curves[0][settings[3]&63], settings[3], convertVolEnvValue)
		voice.PanEnv = mdlEnvelope(curves[1][settings[5]&63], settings[5], func(value int8) panning.Panning {
			return convertPanEnvValue(value - 32)
		})
		voice.PitchFiltEnv = mdlEnvelope(curves[2][settings[13]&63], settings[13], func(value int8) int8 {
			return value - 32
		})
		fade := (int(binary.LittleEndian.Uint16(settings[6:])) + 1) / 2
		voice.FadeOut = fadeout.Settings{Mode: fadeout.ModeAlwaysActive, Amount: mixVolume.Volume(fade) / 32768}
		first := 0
		for zone := range count {
			fields := zones[zone*zoneSize:]
			slot, last := fields[0], min(int(fields[1]), 119)
			sample, exists := samples[slot]
			if !exists || last < first {
				return errors.New("MDL: invalid sample mapping")
			}

			header := &sample.Header
			if fields[3]&0x40 != 0 {
				header.Volume = itfile.Volume((int(fields[2]) + 2) / 4)
			} else {
				if keep == nil {
					keep = new([256][120]bool)
				}

				for key := first; key <= last; key++ {
					keep[number][key] = true
				}
			}

			voice.Panning.Reset()
			if fields[5]&0x40 != 0 {
				voice.Panning.Set(panning.Panning(min(fields[4], 127)) * 2)
			}

			header.VibratoSpeed, header.VibratoDepth = fields[8], byte((int(fields[9])+3)/4)
			header.VibratoType = [...]byte{0, 1, 2, 0}[fields[11]&3]
			header.VibratoSweep = 255
			if sweep := int(fields[10]); sweep != 0 {
				header.VibratoSweep = byte(min(255, (int(header.VibratoDepth)*256+sweep/2)/sweep))
			}

			if err := addMDLDBMSample(data, features, remaining, number, slot, &sample, voice, first, last, name); err != nil {
				return err
			}

			first = last + 1
		}
	}

	if keep != nil {
		mdlKeepVolumes(data.Patterns, keep)
	}

	return src.err
}

func mdlEnvelope[Value any](record []byte, flags byte, scale func(int8) Value) envelope.Envelope[Value] {
	var curve envelope.Envelope[Value]
	if record == nil {
		return curve
	}

	curve.Enabled = flags&0x80 != 0
	tick := -int(record[1])
	for node := range 15 {
		point := record[1+node*2:]
		if point[0] == 0 {
			break
		}

		tick += int(point[0])
		curve.Values = append(curve.Values, envelope.Point[Value]{Pos: tick, Y: scale(int8(min(point[1], 64)))})
	}

	curve.NormalizeTicks(false)
	mode, bounds := record[31], record[32]
	curve.Sustain = curve.NodeLoop(mode&0x10 != 0, mode&15, mode&15, true)
	curve.Loop = curve.NodeLoop(mode&0x20 != 0, bounds&15, bounds>>4, true)
	return curve
}

func addMDLDBMSample(data *layout.Song[period.Hertz], features []feature.Feature, remaining *uint64, number, slot byte, sample *itfile.FullSample, voice amsPCM, first, last int, name string) error {
	out := &instrument.Instrument[period.Hertz, volume.FineVolume, volume.Volume, panning.Panning]{Inst: &voice}
	out.Static.PC, out.Static.NewNoteAction = data.MS.PeriodConverter, note.ActionCut
	out.Static.ID = channel.SampleID{InstID: number, SampID: slot - 1}
	settings := convertITInstrumentSettings{sampleBudget: remaining}
	if err := addSampleInfoToConvertedInstrument(out, &voice, sample, 1, settings, features); err != nil {
		return err
	}

	if name != "" {
		out.Static.Name = name
	}

	mapping := data.InstrumentNoteMap[number]
	for key := first; key <= last; key++ {
		mapping[key] = layout.NewSemitoneSample(len(data.Instruments), note.Semitone(key))
	}

	data.InstrumentNoteMap[number] = mapping
	data.Instruments = append(data.Instruments, out)
	return nil
}
