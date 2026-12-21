package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"

	xmfile "github.com/gotracker/goaudiofile/music/tracked/xm"
	"github.com/gotracker/playback/format/common"
)

func readXMProperties(reader io.Reader, instruments int) common.OpenMPTProperties {
	var props common.OpenMPTProperties
	var tag [4]byte
	for {
		if _, err := io.ReadFull(reader, tag[:]); err != nil {
			break
		}

		if string(tag[:]) == "XTPM" || string(tag[:]) == "STPM" {
			props.Read(io.MultiReader(bytes.NewReader(tag[:]), reader), instruments)
			break
		}

		var size uint32
		if err := binary.Read(reader, binary.LittleEndian, &size); err != nil {
			break
		}

		if _, err := io.CopyN(io.Discard, reader, int64(size)); err != nil {
			break
		}
	}

	return props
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
