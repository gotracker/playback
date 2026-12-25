package load

import (
	"bytes"
	"encoding/binary"
	"io"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	stpMaxPatterns = 128
	stpMaxSamples  = 255
	stpEnd         = 0xffff
	stpMaxCues     = 10
)

func stpBPM(timer int) int {
	const base = 125 * 3546
	return min(255, max(1, (base+timer/2)/timer))
}

func STP(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [204]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	word := binary.BigEndian.Uint16
	version, count := int(word(header[4:])), int(header[6])
	speed, timer := int(word(header[136:])), int(word(header[140:]))
	sampleCount, sampleSize := int(word(header[200:])), int(word(header[202:]))
	if string(header[:4]) != "STP3" || version > 2 || count == 0 || count > 128 || speed > 255 || timer == 0 || word(header[148:]) != 50 || sampleCount > stpMaxSamples {
		return nil, errInvalidModule
	}

	body, err := amfBody(reader)
	if err != nil {
		return nil, err
	}

	buf := bytes.NewBuffer(body)
	var samples [stpMaxSamples + 1]*stpSample
	var highest int
	for range sampleCount {
		id := buf.Next(2)
		if len(id) != 2 {
			return nil, io.ErrUnexpectedEOF
		}

		slot := int(word(id))
		if slot == 0 || slot > stpMaxSamples || samples[slot] != nil {
			return nil, errInvalidModule
		}

		samples[slot] = &stpSample{}
		if err := samples[slot].readHeader(buf, version, sampleSize); err != nil {
			return nil, err
		}

		highest = max(highest, slot)
	}

	orders := header[8 : 8+count]
	patterns, channels, err := stpPatterns(buf, version, int(header[7]), orders)
	if err != nil {
		return nil, err
	}

	if version != 0 {
		if err := stpSkipScripts(buf); err != nil {
			return nil, err
		}
	}

	bank := make([]s3mfile.SCRSFull, highest)
	budget := amfMaxBytes
	for slot := 1; slot <= highest; slot++ {
		sample := samples[slot]
		if sample == nil {
			bank[slot-1].Ancillary = &s3mfile.SCRSNoneHeader{}
			continue
		}

		if err := sample.readPCM(buf, budget); err != nil {
			return nil, err
		}

		budget -= len(sample.pcm)
		bank[slot-1] = sample.instrument(sample.pcm, sample.start, sample.end)
	}

	variants := make(map[[3]byte]byte)
	selectCue := func(id, command, param byte) (byte, int, error) {
		sample := samples[id]
		if version == 0 || sample == nil {
			return id, 0, nil
		}

		cue := int(param) - 1
		var offset int
		pcm := sample.pcm
		var end uint32
		switch command {
		case 0x16, 0x18:
			if cue > 0 && cue < min(stpMaxCues, len(sample.sections)) {
				offset = int(sample.sections[cue][0])
			}

			if command == 0x16 {
				return id, offset, nil
			}

			param = 0
		case 0x17, 0x19:
			if cue < 0 || cue >= len(sample.sections) {
				return id, 0, nil
			}

			span := sample.sections[cue]
			pcm = pcm[span[0]:span[1]]
			if command == 0x17 {
				end = uint32(len(pcm))
			}
		}

		key := [3]byte{id, command, param}
		if variant := variants[key]; variant != 0 {
			return variant, offset, nil
		}

		if len(bank) >= stpMaxSamples || len(pcm) > budget {
			return 0, 0, errInvalidModule
		}

		budget -= len(pcm)
		bank = append(bank, sample.instrument(pcm, 0, end))
		variants[key] = byte(len(bank))
		return byte(len(bank)), offset, nil
	}

	var decoded []song.Pattern
	for _, source := range patterns {
		for len(decoded) <= source.id {
			decoded = append(decoded, nil)
		}

		pattern := importedPattern(source.rows, channels)
		for number, target := range pattern {
			row := target.(layout.Row)
			playback := &stpRow{ultRow: ultRow{Row: row}, number: number, fraction: stpKeepFraction}
			for lane := range source.width {
				event := source.raw[:4]
				source.raw = source.raw[4:]
				id, note, command, param := event[0], event[1], event[2], event[3]
				var offset int
				if command >= 0x16 && command <= 0x19 {
					id, offset, err = selectCue(id, command, param)
					if err != nil {
						return nil, err
					}
				}

				if note != 0 || id != 0 {
					pitch := s3mfile.EmptyNote
					if note != 0 {
						pitch = amfPitch(12 + int(note))
					}

					setNote(row, lane, pitch, id)
				}

				stpEffect(row, lane, command, param, &playback.fraction)
				if offset != 0 {
					if playback.extra == nil {
						playback.extra = make(map[int]ultCell)
					}

					playback.extra[lane] = ultCell{Data: row[lane], offset: offset}
				}
			}

			pattern[number] = playback
		}

		decoded[source.id] = pattern
	}

	bpm := stpBPM(timer)
	data, err := importedSong(orders, speed, bpm, channels, 0, bank, true, features)
	if err != nil {
		return nil, err
	}

	data.Patterns, data.InitialBPM = decoded, bpm
	data.ChannelSettings[0].Memory.STPFraction = header[139] & 3
	data.ChannelSettings[0].Memory.Shared.ModCompatibility = true
	for lane := range data.ChannelSettings {
		data.ChannelSettings[lane].InitialPanning = panning.FromMOD([4]byte{64, 192, 192, 64}[lane%4])
	}

	return data, nil
}

func stpSkipScripts(buf *bytes.Buffer) error {
	const padSize = 17 * 2
	for buf.Len() >= 2 {
		if binary.BigEndian.Uint16(buf.Next(2)) == stpEnd {
			if len(buf.Next(padSize)) != padSize {
				return io.ErrUnexpectedEOF
			}

			return nil
		}

		header := buf.Next(6)
		if len(header) != 6 || binary.BigEndian.Uint32(header[2:]) > uint32(buf.Len()) {
			return io.ErrUnexpectedEOF
		}

		buf.Next(int(binary.BigEndian.Uint32(header[2:])))
	}

	return io.ErrUnexpectedEOF
}
