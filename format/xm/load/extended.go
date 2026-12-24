package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"

	itblock "github.com/gotracker/goaudiofile/music/tracked/it/block"
	xmfile "github.com/gotracker/goaudiofile/music/tracked/xm"
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/format/common"
)

func readXMProperties(reader io.Reader, file *xmfile.File) common.OpenMPTProperties {
	var props common.OpenMPTProperties
	instruments := len(file.Instruments)
	version, _ := openMPTVersion(string(file.Head.TrackerName[:]))
	var tag [4]byte
	for {
		if _, err := io.ReadFull(reader, tag[:]); err != nil {
			break
		}

		if string(tag[:]) == "XTPM" || string(tag[:]) == "STPM" {
			props.PluginSlots = make([]uint32, instruments)
			props.Read(io.MultiReader(bytes.NewReader(tag[:]), reader), instruments)
			break
		}

		var size uint32
		if err := binary.Read(reader, binary.LittleEndian, &size); err != nil {
			break
		}

		const maxSlotSize = 64 << 20
		const globalMacros = 9 * 32
		chunk := &io.LimitedReader{R: reader, N: int64(size)}
		if string(tag[:]) == "MIDI" && chunk.N >= int64(globalMacros+binary.Size(filter.MacroTable{})) {
			var table filter.MacroTable
			if _, err := io.CopyN(io.Discard, chunk, globalMacros); err != nil {
				break
			}

			if err := binary.Read(chunk, binary.LittleEndian, &table); err != nil {
				break
			}

			props.Macros = &table
		} else if string(tag[:]) == "CHFX" && size%4 == 0 {
			channels := make([]uint32, min(uint32(file.Head.NumChannels), size/4))
			if err := binary.Read(chunk, binary.LittleEndian, channels); err != nil {
				break
			}

			for index, slot := range channels {
				if slot > 250 {
					channels[index] = 0
				}
			}

			props.ChannelPlugins = channels
		} else if slot, ok := common.PluginSlot(tag); ok && size >= 132 && size <= maxSlotSize {
			payload, err := io.ReadAll(chunk)
			if err != nil || chunk.N != 0 {
				break
			}

			if info, valid := xmPlugin(payload, version); valid {
				if props.FilterPlugins == nil {
					props.FilterPlugins = make(map[int]filter.Info)
				}

				props.FilterPlugins[slot] = info
			}
		}

		if _, err := io.CopyN(io.Discard, reader, chunk.N); err != nil {
			break
		}
	}

	return props
}

func xmPlugin(payload []byte, version uint32) (filter.Info, bool) {
	const headerSize = 132
	length := binary.LittleEndian.Uint32(payload[128:])
	if length > uint32(len(payload)-headerSize) {
		return filter.Info{}, false
	}

	var slot itblock.FX
	copy(slot.PluginType[:], payload[:4])
	copy(slot.UniqueID[:], payload[4:8])
	slot.RoutingFlags, slot.MixMode, slot.GainFactor = payload[8], payload[9], itblock.FXGainFactor(payload[10])
	slot.OutputRouting = binary.LittleEndian.Uint32(payload[12:])
	copy(slot.Reserved10[:], payload[16:32])
	copy(slot.UserPluginName[:], payload[32:64])
	copy(slot.LibraryName[:], payload[64:128])
	slot.Data = payload[headerSize : headerSize+length]
	info := common.PluginInfo(&slot, version)
	info.Slot.DryRatio = common.SlotMixState(payload[headerSize+length:], info.Saved)
	return info, true
}

func readXMFile(reader io.Reader) (*xmfile.File, error) {
	var header [336]byte
	count, err := io.ReadFull(reader, header[:74])
	order := binary.LittleEndian
	if err != nil || string(header[:17]) != "Extended Module: " || order.Uint32(header[60:]) < 20 ||
		order.Uint16(header[68:]) <= 32 && order.Uint16(header[70:]) <= 256 && order.Uint16(header[72:]) <= 128 {
		return xmfile.Read(io.MultiReader(bytes.NewReader(header[:count]), reader))
	}

	size := int64(order.Uint32(header[60:])) + 60
	if _, err := io.ReadFull(reader, header[count:min(size, int64(len(header)))]); err != nil {
		return nil, err
	}

	if _, err := io.CopyN(io.Discard, reader, max(0, size-int64(len(header)))); err != nil {
		return nil, err
	}

	var file xmfile.File
	if _, err := binary.Decode(header[:], order, &file.Head); err != nil {
		return nil, err
	}

	head := &file.Head
	if head.NumChannels == 0 || head.NumChannels > 192 || head.SongLength > 256 {
		return nil, errors.New("invalid extended XM channel or order count")
	}

	head.NumInstruments = min(head.NumInstruments, 255)
	var legacy [][]byte
	if head.VersionNumber == 0x102 || head.VersionNumber == 0x103 {
		for range head.NumInstruments {
			var prefix [29]byte
			if _, err := io.ReadFull(reader, prefix[:]); err != nil {
				return nil, err
			}

			length := order.Uint32(prefix[:])
			if length < 29 || length > 65536 {
				return nil, errors.New("invalid legacy XM instrument header")
			}

			raw := make([]byte, int(length)+40*int(order.Uint16(prefix[27:])))
			copy(raw, prefix[:])
			if _, err := io.ReadFull(reader, raw[29:]); err != nil {
				return nil, err
			}

			legacy = append(legacy, raw)
		}
	}

	for idx := range head.NumPatterns {
		pattern, err := readXMPattern(reader, head, idx < 4000)
		if err != nil {
			return nil, err
		}

		if idx < 4000 {
			file.Patterns = append(file.Patterns, pattern)
		}
	}

	head.NumPatterns = uint16(len(file.Patterns))
	order.PutUint32(header[60:], 276)
	order.PutUint16(header[68:], 1)
	order.PutUint16(header[70:], 0)
	for start := 0; start < int(head.NumInstruments); {
		batch := min(128, int(head.NumInstruments)-start)
		order.PutUint16(header[72:], uint16(batch))
		parts := []io.Reader{bytes.NewReader(header[:])}
		if legacy != nil {
			for _, raw := range legacy[start : start+batch] {
				parts = append(parts, bytes.NewReader(raw))
			}
		}

		part, err := xmfile.Read(io.MultiReader(append(parts, reader)...))
		if err != nil {
			return nil, err
		}

		file.Instruments = append(file.Instruments, part.Instruments...)
		start += batch
	}

	return &file, nil
}

func readXMPattern(reader io.Reader, head *xmfile.ModuleHeader, keep bool) (xmfile.Pattern, error) {
	var pattern xmfile.Pattern
	var raw [9]byte
	size := len(raw)
	if head.VersionNumber == 0x102 {
		size--
	}

	if _, err := io.ReadFull(reader, raw[:size]); err != nil {
		return pattern, err
	}

	order := binary.LittleEndian
	length := order.Uint32(raw[:])
	rows := order.Uint16(raw[5:])
	if size == 8 {
		rows = uint16(raw[5]) + 1
	}

	packed := order.Uint16(raw[size-2:])
	if length < uint32(size) || raw[4] != 0 || rows == 0 || rows > 256 {
		return pattern, errors.New("invalid extended XM pattern header")
	}

	skip := int64(length) - int64(size)
	if !keep {
		skip += int64(packed)
	}

	if _, err := io.CopyN(io.Discard, reader, skip); err != nil || !keep {
		return pattern, err
	}

	pattern.Header = xmfile.PatternHeader{PatternHeaderLength: length, NumRows: rows, PackedPatternDataSize: packed}
	pattern.Data = make([]xmfile.PatternRow, rows)
	if packed == 0 {
		return pattern, nil
	}

	data := make([]byte, packed)
	if _, err := io.ReadFull(reader, data); err != nil {
		return pattern, err
	}

	for idx := range pattern.Data {
		row := make(xmfile.PatternRow, head.NumChannels)
		pattern.Data[idx] = row
		for ch := range row {
			if len(data) == 0 {
				return pattern, io.ErrUnexpectedEOF
			}

			cell := &row[ch]
			cell.Flags = xmfile.ChannelFlagsAll
			if data[0]&0x80 != 0 {
				cell.Flags = xmfile.ChannelFlags(data[0])
				data = data[1:]
			}

			for bit, dest := range [...]*byte{&cell.Note, &cell.Instrument, &cell.Volume, &cell.Effect, &cell.EffectParameter} {
				if cell.Flags&(1<<bit) != 0 {
					if len(data) == 0 {
						return pattern, io.ErrUnexpectedEOF
					}

					*dest, data = data[0], data[1:]
				}
			}
		}
	}

	return pattern, nil
}
