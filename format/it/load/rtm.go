package load

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/panning"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const rtmObjectSize = 42

func RTM(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var object [rtmObjectSize]byte
	if _, err := io.ReadFull(reader, object[:]); err != nil {
		return nil, err
	}

	word := binary.LittleEndian.Uint16
	version, size := word(object[38:]), word(object[40:])
	if string(object[:5]) != "RTMM " || object[37] != 0x1a || version < 0x100 || version > 0x112 || size < 98 {
		return nil, errors.New("RTM: invalid module object")
	}

	header := make([]byte, size)
	if _, err := io.ReadFull(reader, header); err != nil {
		return nil, err
	}

	flags, channels, instruments := word(header[52:]), int(header[54]), int(header[55])
	orders, patterns := int(word(header[56:])), int(word(header[58:]))
	extra := binary.LittleEndian.Uint32(header[94:])
	minimum := 2 * orders
	if flags&2 != 0 {
		minimum += 16 * channels
	}

	if channels < 1 || channels > 32 || orders < 1 || orders > 256 || patterns < 1 || patterns > int(index.NextPattern) || header[60] == 0 || header[61] == 0 || extra < uint32(minimum) || extra >= 1<<16 {
		return nil, errors.New("RTM: invalid song dimensions or timing")
	}

	src, err := readIMFMT2Body(reader)
	if err != nil {
		return nil, err
	}

	directory := src.take(int(extra))
	if src.err != nil {
		return nil, src.err
	}

	var file itfile.File
	file.OrderList = make([]byte, orders)
	for position := range file.OrderList {
		pattern := word(directory[position*2:])
		if int(pattern) >= patterns && pattern < 0xfffe {
			return nil, errors.New("RTM: missing order pattern")
		}

		file.OrderList[position] = byte(pattern)
	}

	file.Head.Flags = itfile.IMPMFlagOldEffects | itfile.IMPMFlagEFGLinking
	file.Head.InitialSpeed, file.Head.InitialTempo = header[60], header[61]
	file.Head.GlobalVolume, file.Head.MixingVolume = 128, 64
	loaded, err := newIMFMT2Song(&file, channels, flags&1 != 0, features)
	if err != nil {
		return nil, err
	}

	loaded.Name = imfName(object[5:37])
	if loaded.Name == "" && version >= 0x112 && len(header) >= 130 {
		loaded.Name = imfName(header[98:130])
	}

	for lane := range channels {
		loaded.ChannelSettings[lane].InitialPanning = rtmPan(header[62+lane])
	}

	remaining := imfMT2MaxCells
	loaded.Patterns = make([]song.Pattern, patterns)
	for number := range loaded.Patterns {
		loaded.Patterns[number], err = rtmPattern(src, channels, &remaining)
		if err != nil {
			return nil, fmt.Errorf("RTM pattern %d: %w",
				number,
				err)
		}
	}

	if err := rtmInstruments(src, loaded, instruments, features); err != nil {
		return nil, err
	}

	return loaded, nil
}

func rtmPan(value byte) panning.Panning {
	return panning.Panning(max(0, min(256, (int(int8(value))+64)*2)))
}

func rtmObject(src *amsReader, tag string, minimum int) (string, []byte, error) {
	object := src.take(rtmObjectSize)
	if src.err != nil {
		return "", nil, src.err
	}

	size := int(binary.LittleEndian.Uint16(object[40:]))
	if string(object[:4]) != tag || size < minimum {
		return "", nil, fmt.Errorf("RTM: invalid %s object", tag)
	}

	fields := src.take(size)
	return imfName(object[5:37]), fields, src.err
}
