package load

import (
	"encoding/binary"
	"io"
	"math"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/common"
)

func itProperties(file *itfile.File, source io.ReaderAt, start int, metadata []byte, midi bool) common.OpenMPTProperties {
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

	if file.Head.SpecialFlags.IsMessageAttached() && file.Head.MessageLength != 0 {
		end = max(end, file.Head.MessageOffset.Offset()+int(file.Head.MessageLength))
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
					return props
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

		end = max(end, pos)
	}

	for idx, sample := range file.Samples {
		end = max(end, file.SamplePointers[idx].Offset()+binary.Size(sample.Header))
		if len(sample.Data) != 0 {
			end = max(end, sample.Header.SamplePointer.Offset()+len(sample.Data))
		}
	}

	for index, ptr := range file.PatternPointers {
		if pos := ptr.Offset(); pos > 0 {
			end = max(end, pos+8+int(file.Patterns[index].Length))
		}
	}

	props.Read(io.NewSectionReader(source, int64(end), math.MaxInt64-int64(end)), len(file.Instruments))

	return props
}
