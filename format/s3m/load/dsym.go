package load

import (
	"bytes"
	"encoding/binary"
	"io"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	dsymMagic       = "\x02\x01\x13\x13\x14\x12\x01\x0b"
	dsymSlots       = 63
	dsymRows        = 64
	dsymTrackSize   = dsymRows * 4
	dsymBlockTracks = 2000
)

func dsymUint24(raw []byte) int {
	return int(raw[0]) | int(raw[1])<<8 | int(raw[2])<<16
}

func DSym(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [17]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	channels := int(header[9])
	count := int(binary.LittleEndian.Uint16(header[10:]))
	trackCount := int(binary.LittleEndian.Uint16(header[12:]))
	if string(header[:8]) != dsymMagic || header[8] > 1 || channels < 1 || channels > 8 || count == 0 || count > int(index.NextPattern) || trackCount > 4096 {
		return nil, errInvalidModule
	}

	body, err := amfBody(reader)
	if err != nil {
		return nil, err
	}

	buf := bytes.NewBuffer(body)
	var flags [dsymSlots]byte
	var lengths [dsymSlots]int
	for slot := range flags {
		flags[slot], err = buf.ReadByte()
		if err != nil {
			return nil, err
		}

		if flags[slot]&0x80 == 0 {
			if buf.Len() < 3 {
				return nil, io.ErrUnexpectedEOF
			}

			lengths[slot] = dsymUint24(buf.Next(3)) * 2
		}
	}

	nameLength, err := buf.ReadByte()
	if err != nil || buf.Len() < int(nameLength)+8 {
		return nil, io.ErrUnexpectedEOF
	}

	name := buf.Next(int(nameLength))
	allowed := buf.Next(8)
	sequence, err := dsymChunk(buf, count*channels*2)
	if err != nil {
		return nil, err
	}

	tracks := make([]byte, 0, trackCount*dsymTrackSize)
	for offset := 0; offset < trackCount; offset += dsymBlockTracks {
		block, err := dsymChunk(buf, min(dsymBlockTracks, trackCount-offset)*dsymTrackSize)
		if err != nil {
			return nil, err
		}

		tracks = append(tracks, block...)
	}

	bank := make([]s3mfile.SCRSFull, dsymSlots)
	budget := amfMaxBytes
	for slot := range bank {
		bank[slot], err = dsymSample(buf, flags[slot], lengths[slot], budget)
		if err != nil {
			return nil, err
		}

		budget -= len(bank[slot].Sample)
	}

	if size := dsymUint24(header[14:]); size != 0 {
		if _, err := dsymChunk(buf, size); err != nil {
			return nil, err
		}
	}

	orders := make([]byte, count)
	patterns := make([]song.Pattern, count)
	for number := range orders {
		orders[number] = byte(number)
		patterns[number] = dsymPattern(sequence[:channels*2], tracks, allowed, number)
		sequence = sequence[channels*2:]
	}

	data, err := importedSong(orders, 6, 125, channels, 0, bank, true, features)
	if err != nil {
		return nil, err
	}

	data.Name, data.Patterns = dsmText(name), patterns
	data.ChannelSettings[0].Memory.Shared.ModCompatibility = true
	for lane := range data.ChannelSettings {
		data.ChannelSettings[lane].InitialPanning = panning.FromMOD([4]byte{192, 64, 64, 192}[lane%4])
	}

	return data, nil
}
