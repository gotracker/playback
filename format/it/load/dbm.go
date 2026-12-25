package load

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

func DBM(reader io.Reader, features []feature.Feature) (song.Data, error) {
	version, chunks, err := readMDLDBMChunks(reader, dbmMagic)
	if err != nil {
		return nil, err
	}

	info := chunks["INFO"]
	if len(info) < 10 {
		return nil, errors.New("DBM: missing song information")
	}

	word := binary.BigEndian.Uint16
	instruments, samples := int(word(info)), int(word(info[2:]))
	songs, patterns, channels := int(word(info[4:])), int(word(info[6:])), int(word(info[8:]))
	if instruments > 255 || samples > 255 || channels == 0 || channels > channel.MaxTotalChannels || patterns == 0 || patterns > int(index.NextPattern) {
		return nil, errors.New("DBM: invalid or unsupported module dimensions")
	}

	selected := feature.SequenceIndex(features, 0)
	name, orders, err := readDBMSongs(chunks["SONG"], songs, patterns, selected)
	if err != nil {
		return nil, err
	}

	var file itfile.File
	file.OrderList = orders
	file.Head.OrderCount = uint16(len(orders))
	file.Head.Flags = itfile.IMPMFlagOldEffects | itfile.IMPMFlagUseInstruments
	file.Head.InitialSpeed, file.Head.InitialTempo, file.Head.GlobalVolume = 6, 125, 128
	loaded, err := newMDLDBMSong(&file, channels, features)
	if err != nil {
		return nil, err
	}

	const maxTitle = 4096
	if len(chunks["NAME"]) > maxTitle {
		return nil, errors.New("DBM: title too long")
	}

	loaded.Name = dbmName(chunks["NAME"])
	if loaded.Name == "" {
		loaded.Name = name
	}

	if err := loadDBMInstruments(loaded, features, chunks, version, instruments, samples); err != nil {
		return nil, err
	}

	loaded.Patterns, err = readDBMPatterns(chunks["PATT"], patterns, channels)
	if err != nil {
		return nil, err
	}

	if err := loadDBMEcho(loaded, chunks["DSPE"]); err != nil {
		return nil, err
	}

	return loaded, nil
}

func readDBMSongs(data []byte, count, patterns, selected int) (string, []byte, error) {
	if selected < 0 || selected >= count {
		return "", nil, fmt.Errorf("DBM: sequence %d outside %d songs",
			selected,
			count)
	}

	var title string
	var orders []byte
	for number := range count {
		if len(data) < 46 {
			return "", nil, io.ErrUnexpectedEOF
		}

		length := int(binary.BigEndian.Uint16(data[44:]))
		if length == 0 || length > 256 || length > (len(data)-46)/2 {
			return "", nil, errors.New("DBM: invalid order list length")
		}

		if number == selected {
			title = dbmName(data[:44])
			orders = make([]byte, length)
		}

		data = data[46:]
		for position := range length {
			pattern := binary.BigEndian.Uint16(data)
			data = data[2:]
			if int(pattern) >= patterns && pattern != 0xfffe && pattern != 0xffff {
				return "", nil, errors.New("DBM: invalid pattern reference")
			}

			if number == selected {
				orders[position] = byte(pattern)
			}
		}
	}

	return title, orders, nil
}
