package load

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/common"
)

type itRecord struct{ start, end int }

func itProperties(file *itfile.File, source io.ReaderAt, start int, metadata []byte, midi, mptm bool) (common.OpenMPTProperties, error) {
	props := common.OpenMPTProperties{PluginSlots: make([]uint32, len(file.Instruments))}
	end := start
	if file.Head.SpecialFlags.IsHistoryIncluded() && len(metadata) >= 2 {
		if history := 2 + 8*int(binary.LittleEndian.Uint16(metadata)); history <= len(metadata) {
			end += history
		}
	}

	if midi {
		end += (9 + 16 + 128) * 32
	}

	for _, entry := range file.Blocks {
		end += entry.Length()
	}

	var records []itRecord
	addRecord := func(begin, limit int) {
		end = max(end, limit)
		if mptm && len(file.Samples) != 0 {
			records = append(records, itRecord{begin, limit})
		}
	}
	addRecord(0, end)
	if file.Head.SpecialFlags.IsMessageAttached() && file.Head.MessageLength != 0 {
		pos := file.Head.MessageOffset.Offset()
		addRecord(pos, pos+int(file.Head.MessageLength))
	}

	for idx, item := range file.Instruments {
		pos := file.InstrumentPointers[idx].Offset() + binary.Size(item)
		if inst, ok := item.(*itfile.IMPIInstrument); ok {
			if inst.MidiChannel >= 128 {
				props.PluginSlots[idx] = uint32(inst.MidiChannel - 128)
			}

			if marker := string(inst.Reserved226[:]); marker == "XTPM" || marker == "MPTX" {
				pos += len(inst.NoteSampleKeyboard)
			}

			var modular [13]byte
			if n, _ := source.ReadAt(modular[:], int64(pos)); n >= 8 && string(modular[:4]) == "MSNI" {
				size := int(binary.LittleEndian.Uint32(modular[4:]))
				pos += 8
				if size < 0 || size > math.MaxInt-pos {
					if mptm {
						return props, errors.New("MPTM: invalid instrument extension length")
					}

					return props, nil
				}

				if size >= 5 && n == len(modular) && string(modular[8:12]) == "GULP" {
					if slot := modular[12]; slot <= 250 {
						props.PluginSlots[idx] = uint32(slot)
					} else {
						props.PluginSlots[idx] = 0
					}
				}

				pos += size
			}
		}

		addRecord(file.InstrumentPointers[idx].Offset(), pos)
	}

	for idx, sample := range file.Samples {
		pos := file.SamplePointers[idx].Offset()
		addRecord(pos, pos+binary.Size(sample.Header))
		if len(sample.Data) != 0 {
			end = max(end, sample.Header.SamplePointer.Offset()+len(sample.Data))
		}
	}

	for index, ptr := range file.PatternPointers {
		if pos := ptr.Offset(); pos > 0 {
			addRecord(pos, pos+8+int(file.Patterns[index].Length))
		}
	}

	if mptm {
		var last [1]byte
		if _, err := source.ReadAt(last[:], int64(end)-1); err != nil {
			return props, errors.New("MPTM: incomplete IT record")
		}
	}

	if len(records) != 0 {
		if err := checkMPTSampleRanges(file, records); err != nil {
			return props, err
		}
	}

	properties := io.NewSectionReader(source, int64(end), math.MaxInt64-int64(end))
	orphaned, err := props.ReadUntilMPTM(properties, len(file.Instruments), hasLegacyMPTTunings(file.Head.TrackerVersion))
	if mptm && err != nil {
		return props, fmt.Errorf("MPTM: incomplete OpenMPT properties: %w", err)
	}

	if orphaned {
		return props, errors.New("MPTM: extension without a valid footer")
	}

	return props, nil
}
