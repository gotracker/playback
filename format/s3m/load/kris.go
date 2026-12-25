package load

import (
	"bytes"
	"encoding/binary"
	"io"

	modfile "github.com/gotracker/goaudiofile/music/tracked/mod"
	s3mPeriod "github.com/gotracker/playback/format/s3m/period"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	krisTitleSize   = 22
	krisMagic       = "KRIS"
	krisMagicOffset = 952
	krisOrderOffset = krisMagicOffset + len(krisMagic)
	krisAssignments = krisOrderOffset + 2
	krisHeaderSize  = 1984
	krisChannels    = 4
	krisTrackSize   = 64 * 4
	krisEmptyNote   = 0xa8
	krisWaveSize    = 64
)

func ChipTracker(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [krisHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	var source modfile.File
	count, restart := header[krisOrderOffset], header[krisOrderOffset+1]
	if string(header[krisMagicOffset:krisOrderOffset]) != krisMagic || count == 0 || int(count) > len(source.Head.Order) || restart > 127 {
		return nil, errInvalidModule
	}

	copy(source.Head.Sig[:], "M.K.")
	source.Head.SongLen, source.Head.RestartPos = count, restart
	waves, err := krisInstruments(&source, header[krisTitleSize:krisMagicOffset])
	if err != nil {
		return nil, err
	}

	if _, err := io.CopyN(io.Discard, reader, int64(waves*krisWaveSize)); err != nil {
		return nil, err
	}

	assignments := header[krisAssignments:][:int(count)*krisChannels*2]
	var trackCount int
	for offset := 0; offset < len(assignments); offset += 2 {
		trackCount = max(trackCount, int(assignments[offset])+1)
	}

	tracks := make([]byte, trackCount*krisTrackSize)
	if _, err := io.ReadFull(reader, tracks); err != nil {
		return nil, err
	}

	source.Patterns = make([]modfile.Pattern, count)
	for order := range source.Patterns {
		source.Head.Order[order] = byte(order)
		pattern := modfile.NewPattern(krisChannels)
		for lane := range krisChannels {
			start := int(assignments[0]) * krisTrackSize
			transpose := int(int8(assignments[1]))
			assignments = assignments[2:]
			if err := krisTrack(&pattern, lane, tracks[start:start+krisTrackSize], transpose); err != nil {
				return nil, err
			}
		}

		source.Patterns[order] = pattern
	}

	source.Samples = make([]modfile.SampleData, len(source.Head.Instrument))
	for slot, sample := range source.Head.Instrument {
		length := sample.Len.Value()
		if length <= 2 {
			continue
		}

		source.Samples[slot] = make(modfile.SampleData, length)
		if _, err := io.ReadFull(reader, source.Samples[slot]); err != nil {
			return nil, err
		}
	}

	data, err := convertMOD(&source, features)
	if err != nil {
		return nil, err
	}

	data.Name = string(bytes.TrimRight(header[:krisTitleSize], " \x00"))
	if restart < count {
		data.RestartOrder = index.Order(restart)
	}

	return data, nil
}

func krisInstruments(source *modfile.File, raw []byte) (int, error) {
	const (
		invalidLimit = 40
		noLoop       = modfile.WordLength(1 << 8)
	)
	if err := binary.Read(bytes.NewReader(raw), binary.LittleEndian, &source.Head.Instrument); err != nil {
		return 0, err
	}

	var waves, invalid int
	for slot := range source.Head.Instrument {
		sample := &source.Head.Instrument[slot]
		name := sample.Name[:]
		if name[0] == 0 {
			if last := max(name[1], name[5], name[10], name[19]); last != 0 {
				waves = max(waves, int(last)+1)
			}

			*sample = modfile.InstrumentHeader{}
			copy(sample.Name[:], "Synthetic")
			continue
		}

		if sample.Volume > 64 {
			invalid++
			sample.Volume = 64
		}

		if sample.FineTune > 15 {
			invalid++
			sample.FineTune &= 15
		}

		if sample.LoopStart.Value()/2 > sample.Len.Value() {
			invalid++
		}

		if invalid > invalidLimit {
			return 0, errInvalidModule
		}

		clear(name[len(bytes.TrimRight(name, " \x00")):])
		if sample.LoopEnd == 0 {
			sample.LoopEnd = noLoop
		}
	}

	return waves, nil
}

func krisTrack(pattern *modfile.Pattern, lane int, track []byte, transpose int) error {
	converter := s3mPeriod.MODConverter{AmigaConverter: s3mPeriod.MODAmigaConverter.(period.AmigaConverter)}
	for _, row := range pattern {
		pitch, instrument, effect, param := track[0], track[1], track[2], track[3]
		track = track[4:]
		if instrument > 31 || effect > 15 {
			return errInvalidModule
		}

		var modPeriod uint16
		if pitch != krisEmptyNote {
			if pitch < 0x18 || pitch > 0x9e || pitch&1 != 0 {
				return errInvalidModule
			}

			key := 12 + (int(pitch)-0x18)/2 + transpose
			key = max(36, min(key, 71))
			modPeriod = uint16(converter.GetPeriod(note.Normal(key)) / 4)
		}

		if effect == 8 || effect == 0x0e && param>>4 == 8 {
			effect, param = 0, 0
		}

		row[lane] = modfile.Channel{instrument&0xf0 | byte(modPeriod>>8), byte(modPeriod), instrument<<4 | effect, param}
	}

	return nil
}
