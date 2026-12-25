package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/common"
	"github.com/gotracker/playback/format/it/layout"
	itPanning "github.com/gotracker/playback/format/it/panning"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
	"golang.org/x/text/encoding/charmap"
)

const (
	galaxyHeaderSize = 12
	galaxyMainSize   = 73
	galaxyAM         = "AM  "
	galaxyAMFF       = "AMFF"
)

func Galaxy(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [galaxyHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	size, err := galaxyBodySize(header[:])
	if err != nil {
		return nil, err
	}

	chunks, err := galaxyReadExact(reader, size)
	if err != nil {
		return nil, err
	}

	return readGalaxy(chunks, string(header[8:]) == galaxyAM, features)
}

func J2B(reader io.Reader, features []feature.Feature) (song.Data, error) {
	data, err := unpackJ2B(reader)
	if err != nil {
		return nil, err
	}

	size, err := galaxyBodySize(data)
	if err != nil {
		return nil, err
	}

	if len(data)-galaxyHeaderSize != int(size) {
		return nil, errors.New("J2B: RIFF length mismatch")
	}

	return readGalaxy(data[galaxyHeaderSize:], string(data[8:galaxyHeaderSize]) == galaxyAM, features)
}

func galaxyBodySize(header []byte) (uint32, error) {
	if len(header) < galaxyHeaderSize || string(header[:4]) != "RIFF" {
		return 0, errors.New("Galaxy: missing RIFF header")
	}

	form := string(header[8:galaxyHeaderSize])
	if form != galaxyAM && form != galaxyAMFF {
		return 0, errors.New("Galaxy: not an AM or AMFF stream")
	}

	size := binary.LittleEndian.Uint32(header[4:])
	if size < 4+8+galaxyMainSize+1 || size > galaxySizeLimit-8 {
		return 0, errors.New("Galaxy: invalid RIFF size")
	}

	return size - 4, nil
}

func galaxyChunk(input []byte, padded bool) (string, []byte, []byte, error) {
	const headerSize = 8
	if len(input) < headerSize {
		return "", nil, nil, io.ErrUnexpectedEOF
	}

	size := binary.LittleEndian.Uint32(input[4:])
	data := input[headerSize:]
	if size > uint32(len(data)) {
		return "", nil, nil, io.ErrUnexpectedEOF
	}

	next := int(size)
	if padded && size&1 != 0 {
		if next == len(data) {
			return "", nil, nil, errors.New("Galaxy: missing RIFF padding")
		}

		next++
	}

	return string(input[:4]), data[:size:size], data[next:], nil
}

func galaxyName(field []byte) string {
	name, _, _ := bytes.Cut(field, []byte{0})
	decoded, _ := charmap.CodePage437.NewDecoder().Bytes(name)
	return string(decoded)
}

func readGalaxy(chunks []byte, isAM bool, features []feature.Feature) (song.Data, error) {
	var file itfile.File
	var main, orders []byte
	var patterns [256][]byte
	var count int
	for len(chunks) != 0 {
		kind, chunk, rest, err := galaxyChunk(chunks, isAM)
		if err != nil {
			return nil, fmt.Errorf("Galaxy chunk: %w", err)
		}

		chunks = rest
		switch kind {
		case "MAIN", "INIT":
			if main != nil || (kind == "INIT") != isAM {
				return nil, errors.New("Galaxy: unexpected main chunk")
			}

			main = chunk

		case "ORDR":
			if orders != nil || len(chunk) < 2 || len(chunk) != int(chunk[0])+2 {
				return nil, errors.New("Galaxy: invalid orders")
			}

			orders = chunk[1:]

		case "PATT":
			if len(chunk) == 0 || patterns[chunk[0]] != nil {
				return nil, errors.New("Galaxy: invalid or duplicate pattern")
			}

			patterns[chunk[0]] = chunk
			count = max(count, int(chunk[0])+1)

		case "INST", "RIFF":
			if kind == "RIFF" {
				if len(chunk) < 4 {
					return nil, errors.New("Galaxy: missing nested RIFF form")
				}

				if string(chunk[:4]) != "AI  " {
					continue
				}

				chunk = chunk[4:]
			}

			if (kind == "RIFF") != isAM {
				return nil, errors.New("Galaxy: wrong instrument layout")
			}

			if err := galaxyInstrument(&file, chunk, isAM); err != nil {
				return nil, fmt.Errorf("Galaxy instrument: %w", err)
			}
		}
	}

	if len(main) < galaxyMainSize || len(orders) == 0 || count == 0 {
		return nil, errors.New("Galaxy: missing song data")
	}

	for _, order := range orders {
		if index.Pattern(order) < index.NextPattern && int(order) >= count {
			return nil, errors.New("Galaxy: order references missing pattern")
		}
	}

	channels := int(main[65])
	if channels == 0 || channels > galaxyChannelMask+1 || len(main) < galaxyMainSize+channels || main[66] == 0 || main[67] == 0 {
		return nil, errors.New("Galaxy: invalid channel count or timing")
	}

	file.OrderList = orders
	file.Head.OrderCount = uint16(len(orders))
	file.Head.InstrumentCount = uint16(len(file.Instruments))
	file.Head.SampleCount = uint16(len(file.Samples))
	file.Head.Flags = itfile.IMPMFlagStereo | itfile.IMPMFlagUseInstruments | itfile.IMPMFlagOldEffects | itfile.IMPMFlagEFGLinking
	file.Head.TrackerVersion = 0x0214
	file.Head.InitialSpeed, file.Head.InitialTempo = main[66], main[67]
	file.Head.GlobalVolume = itfile.FineVolume(min(main[72], 128))
	file.Head.MixingVolume = 64
	for lane := range channels {
		file.Head.ChannelVol[lane] = 64
	}

	const amigaSlides = 1
	linear := common.ResolveLinearSlides(main[64]&amigaSlides == 0, features)
	props := common.OpenMPTProperties{Channels: uint16(channels)}
	loaded, err := convertItFileToTypedSong[period.Hertz](&file, features, linear, nil, itExtensions{properties: props})
	if err != nil {
		return nil, err
	}

	loaded.Name = galaxyName(main[:64])
	for lane := range loaded.ChannelSettings {
		setting := &loaded.ChannelSettings[lane]
		pan := main[galaxyMainSize+lane]
		switch {
		case pan > 128 || !isAM && pan == 128:
			setting.Muted = true
			setting.InitialPanning = itPanning.DefaultPanning
		case isAM:
			setting.InitialPanning = itPanning.Panning(pan) * 2
		default:
			setting.InitialPanning = itPanning.FromPan64(pan)
		}
	}

	loaded.Patterns = make([]song.Pattern, count)
	for number, chunk := range patterns[:count] {
		if chunk == nil {
			const emptyRows = 64
			blank := make(song.Pattern, emptyRows)
			for row := range blank {
				blank[row] = make(layout.Row[period.Hertz], channels)
			}

			loaded.Patterns[number] = blank
			continue
		}

		pattern, err := galaxyPattern(chunk, channels, isAM)
		if err != nil {
			return nil, fmt.Errorf("Galaxy pattern %d: %w",
				number,
				err)
		}

		loaded.Patterns[number] = pattern
	}

	return loaded, nil
}
