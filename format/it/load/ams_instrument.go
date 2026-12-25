package load

import (
	"bytes"
	"errors"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/format/it/panning"
	"github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
)

type amsPCM = instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning]

type amsInstrument struct {
	name     string
	keyboard [120]byte
	shadow   byte
	voice    amsPCM
	samples  []amsSample
}

func (inst *amsInstrument) install(data *layout.Song[period.Hertz], first channel.SampleID, source []amsSample, remaining *uint64, features []feature.Feature) error {
	if len(source) < len(inst.samples) {
		return errors.New("AMS2: missing shadow sample")
	}

	for slot, sample := range inst.samples {
		header := &sample.Header
		if inst.shadow != 0 {
			original := source[slot]
			header.Length = original.Header.Length
			header.Flags = header.Flags&^itfile.SampleFlag16Bit | original.Header.Flags&itfile.SampleFlag16Bit
			sample.Data = original.Data
		}

		if sample.reverse && header.LoopBegin < min(header.LoopEnd, header.Length) {
			if uint64(len(sample.Data)) > *remaining {
				return errors.New("AMS2: reverse sample size limit exceeded")
			}

			*remaining -= uint64(len(sample.Data))
			sample.Data = bytes.Clone(sample.Data)
			width := len(sample.Data) / int(header.Length)
			for left, right := 0, len(sample.Data)-width; left < right; left, right = left+width, right-width {
				for offset := range width {
					sample.Data[left+offset], sample.Data[right+offset] = sample.Data[right+offset], sample.Data[left+offset]
				}
			}

			header.LoopBegin, header.LoopEnd = header.Length-min(header.Length, header.LoopEnd), header.Length-header.LoopBegin
		}

		voice := inst.voice
		out := &instrument.Instrument[period.Hertz, volume.FineVolume, volume.Volume, panning.Panning]{Inst: &voice}
		out.Static.PC, out.Static.NewNoteAction = data.MS.PeriodConverter, note.ActionCut
		out.Static.ID = channel.SampleID{InstID: first.InstID, SampID: first.SampID + uint8(slot)}
		settings := convertITInstrumentSettings{sampleBudget: remaining}
		if err := addSampleInfoToConvertedInstrument(out, &voice, &sample.FullSample, 1, settings, features); err != nil {
			return err
		}

		out.Static.Name = sample.name
		if inst.name != "" {
			out.Static.Name, out.Static.Filename = inst.name, sample.name
		}

		data.Instruments = append(data.Instruments, out)
	}

	return nil
}
