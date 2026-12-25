package load

import (
	"encoding/binary"
	"io"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/settings"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	gmcSlots       = 15
	gmcSampleSize  = 16
	gmcOrderCount  = gmcSlots*gmcSampleSize + 3
	gmcOrderLimit  = 100
	gmcHeaderSize  = gmcOrderCount + 1 + gmcOrderLimit*2
	gmcRows        = 64
	gmcPatternSize = gmcRows * packedMODChannels * 4
	gmcSkipPattern = 63
)

func gmcHeader(header []byte, orders *[gmcOrderLimit]byte) int {
	if len(header) < gmcHeaderSize {
		return 0
	}

	count := int(header[gmcOrderCount])
	if count == 0 || count > gmcOrderLimit || binary.BigEndian.Uint32(header[gmcOrderCount-3:]) != uint32(count) {
		return 0
	}

	var hasSamples bool
	for slot := range gmcSlots {
		raw := header[slot*gmcSampleSize:]
		offset := binary.BigEndian.Uint32(raw)
		length := binary.BigEndian.Uint16(raw[4:])
		address := binary.BigEndian.Uint32(raw[8:])
		loop := binary.BigEndian.Uint16(raw[12:])
		trim := binary.BigEndian.Uint16(raw[14:])
		if offset > 0x1fffff || address > 0x1fffff || (offset|address)&1 != 0 || raw[6] != 0 || raw[7] > 64 {
			return 0
		}

		if length > 0x7fff || trim > 0x7fff || trim&1 != 0 || loop > 2 && loop > length {
			return 0
		}

		hasSamples = hasSamples || length != 0
	}

	if !hasSamples {
		return 0
	}

	var patterns int
	for number := range gmcOrderLimit {
		offset := binary.BigEndian.Uint16(header[gmcOrderCount+1+number*2:])
		if offset%gmcPatternSize != 0 {
			return 0
		}

		if number >= count {
			continue
		}

		pattern := byte(offset / gmcPatternSize)
		if pattern == gmcSkipPattern {
			pattern = byte(index.NextPattern)
		} else {
			patterns = max(patterns, int(pattern)+1)
		}

		if orders != nil {
			orders[number] = pattern
		}
	}

	return patterns
}

func LooksLikeGMC(header []byte) bool {
	return gmcHeader(header, nil) != 0
}

func GMC(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [gmcHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	var orders [gmcOrderLimit]byte
	count := int(header[gmcOrderCount])
	patterns := make([]song.Pattern, gmcHeader(header[:], &orders))
	if len(patterns) == 0 {
		return nil, errInvalidModule
	}

	for number := range patterns {
		var raw [gmcPatternSize]byte
		if _, err := io.ReadFull(reader, raw[:]); err != nil {
			return nil, err
		}

		pattern := importedPattern(gmcRows, packedMODChannels)
		var slides [packedMODChannels][2]byte
		for rowNum, target := range pattern {
			row := target.(layout.Row)
			for lane := range row {
				offset := (rowNum*packedMODChannels + lane) * 4
				if !gmcCell(row, lane, raw[offset:offset+4], count, &slides[lane]) {
					return nil, errInvalidModule
				}
			}
		}

		patterns[number] = pattern
	}

	samples := make([]s3mfile.SCRSFull, gmcSlots)
	for slot := range samples {
		raw := header[slot*gmcSampleSize:]
		length := uint32(binary.BigEndian.Uint16(raw[4:])) * 2
		pcm := make([]byte, length)
		if _, err := io.ReadFull(reader, pcm); err != nil {
			return nil, err
		}

		var start, end uint32
		if span := binary.BigEndian.Uint16(raw[12:]); span > 2 {
			start, end = length-uint32(span)*2, length
		}

		samples[slot] = amfPCM(pcm, nil, 8363, raw[7], start, end, false)
	}

	data, err := importedSong(orders[:count], 6, 125, packedMODChannels, 0, samples, true, features)
	if err != nil {
		return nil, err
	}

	data.Patterns = patterns
	data.MS = settings.GetMachineSettings(true)
	shared := data.ChannelSettings[0].Memory.Shared
	shared.ModCompatibility, shared.AmigaLimits, shared.AmigaSlides = true, true, true
	for lane := range data.ChannelSettings {
		pan := s3mfile.DefaultPanningLeft
		if lane == 1 || lane == 2 {
			pan = s3mfile.DefaultPanningRight
		}

		data.ChannelSettings[lane].InitialPanning = panning.Panning(pan.Value())
	}

	return data, nil
}

func gmcCell(row layout.Row, lane int, raw []byte, orders int, slide *[2]byte) bool {
	period := binary.BigEndian.Uint16(raw)
	sample := raw[2] >> 4
	switch {
	case period == 0xfffe:
		setNote(row, lane, s3mfile.StopNote, sample)
		*slide = [2]byte{}
	case period > 0xfff:
		return false
	case period != 0 && period != 0xfff:
		key := 1
		for key+1 < len(packedMODPeriods) && 2*int(period) < int(packedMODPeriods[key]+packedMODPeriods[key+1]) {
			key++
		}

		setNote(row, lane, amfPitch(36+key-1), sample)
		row[lane].MODPeriod = period
		*slide = [2]byte{}
	case sample != 0:
		setNote(row, lane, s3mfile.EmptyNote, sample)
	}

	effect, param := raw[2]&15, raw[3]
	switch effect {
	case 1, 2:
		*slide = [2]byte{effect, param}
	case 3:
		asylumEffect(row, lane, 0x0c, param&0x7f)
	case 4:
		if param > 0x63 {
			return false
		}

		asylumEffect(row, lane, 0x0d, param)
	case 5:
		if int(param) > orders+1 {
			return false
		}

		asylumEffect(row, lane, 0x0b, param)
	case 6, 7:
		asylumEffect(row, lane, 0x0e, effect-6)
	case 8:
		asylumEffect(row, lane, 0x0f, param)
		row[lane].Command = 'A' - '@'
	}

	if slide[1] != 0 && !row[lane].HasCommand() {
		if row[lane].HasVolume() {
			setCommand(row, lane, 'G'-slide[0], slide[1])
		} else {
			asylumEffect(row, lane, slide[0], slide[1])
		}
	}

	return true
}
