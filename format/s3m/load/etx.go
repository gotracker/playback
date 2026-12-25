package load

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	s3mPeriod "github.com/gotracker/playback/format/s3m/period"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	etxMagic       = "EASYTRAX 1.0\x01\x00"
	etxHeaderSize  = 32
	etxMaxOffset   = 0x800000
	etxOrderSize   = 1024
	etxSlots       = 128
	etxSampleSize  = 32
	etxRows        = 64
	etxChannels    = 4
	etxCellSize    = 4
	etxRowSize     = etxChannels * etxCellSize
	etxPatternSize = etxRows * etxRowSize
	etxSpeed       = 6
	etxMinPeriod   = 218
)

func EasyTrax(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [etxHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	bpm, count := int(header[14]), int(header[15])+1
	if string(header[:14]) != etxMagic || bpm == 0 || count > 128 {
		return nil, errInvalidModule
	}

	var offsets [4]int
	for section := range offsets {
		offset := binary.LittleEndian.Uint32(header[16+4*section:])
		if offset < etxHeaderSize || offset >= etxMaxOffset {
			return nil, errInvalidModule
		}

		offsets[section] = int(offset) - etxHeaderSize
	}

	body, err := amfBody(reader)
	if err != nil {
		return nil, err
	}

	for section, size := range [...]int{etxOrderSize, count * etxPatternSize, etxSlots * etxSampleSize, 0} {
		if offsets[section]+size > len(body) {
			return nil, io.ErrUnexpectedEOF
		}
	}

	orders, _, _ := bytes.Cut(body[offsets[0]:][:etxOrderSize], []byte{0xff})
	if len(orders) == 0 {
		return nil, errInvalidModule
	}

	for _, order := range orders {
		if int(order) >= count {
			return nil, errInvalidModule
		}
	}

	bank, pcm := body[offsets[2]:], body[offsets[3]:]
	samples := make([]s3mfile.SCRSFull, etxSlots)
	var rates [etxSlots]uint32
	var total uint32
	for slot := range samples {
		info := bank[slot*etxSampleSize:]
		long := binary.LittleEndian.Uint32
		offset, length, start := long(info[13:]), long(info[17:]), long(info[21:])
		if length > amfMaxBytes-total || uint64(offset)+uint64(length) > uint64(len(pcm)) {
			return nil, errInvalidModule
		}

		total += length
		if length != 0 && start != math.MaxUint32 && start >= length {
			return nil, errInvalidModule
		}

		cents := 100*int(int8(info[29])) + int(int8(info[30]))
		rate := math.Round(float64(long(info[25:])) * math.Exp2(float64(cents)/1200))
		if rate > math.MaxUint32 || length > 0 && rate < 1 {
			return nil, errInvalidModule
		}

		rates[slot] = uint32(rate)
		raw := pcm[offset : offset+length : offset+length]
		samples[slot] = amfPCM(raw, info[:13], rates[slot], 64, start, length, false)
	}

	patterns := make([][]byte, count)
	for number := range patterns {
		start := offsets[1] + number*etxPatternSize
		patterns[number] = body[start : start+etxPatternSize]
	}

	if len(orders) > 256 {
		orders, patterns, err = etxPackOrders(orders, patterns)
		if err != nil {
			return nil, err
		}
	}

	data, err := importedSong(orders, etxSpeed, bpm, etxChannels, 0, samples, false, features)
	if err != nil {
		return nil, err
	}

	data.InitialBPM = bpm
	for slot, rate := range rates {
		if rate != 0 {
			data.Instruments[slot].SampleRate = frequency.Frequency(rate)
		}
	}

	data.Patterns = make([]song.Pattern, len(patterns))
	for number, events := range patterns {
		pattern, err := etxPattern(events)
		if err != nil {
			return nil, err
		}

		data.Patterns[number] = pattern
	}

	etxSlides(data, patterns)
	return data, nil
}

func etxLength(events []byte) int {
	for offset := 0; offset < len(events); offset += etxRowSize {
		if events[offset] == 0xff {
			return max(offset, etxRowSize)
		}
	}

	return len(events)
}

func etxPackOrders(orders []byte, patterns [][]byte) ([]byte, [][]byte, error) {
	const groupSize = 4
	var packed []byte
	var groups [][]byte
	known := make(map[string]byte)
	for len(orders) != 0 {
		group := orders[:min(groupSize, len(orders))]
		orders = orders[len(group):]
		if number, ok := known[string(group)]; ok {
			packed = append(packed, number)
			continue
		}

		if len(groups) >= int(index.NextPattern) {
			return nil, nil, errInvalidModule
		}

		var events []byte
		for _, number := range group {
			pattern := patterns[number]
			start := len(events)
			events = append(events, pattern[:etxLength(pattern)]...)
			if events[start] == 0xff {
				events[start] = 0
			}
		}

		number := byte(len(groups))
		known[string(group)] = number
		groups, packed = append(groups, events), append(packed, number)
	}

	return packed, groups, nil
}

func etxPattern(events []byte) (song.Pattern, error) {
	pattern := importedPattern(len(events)/etxRowSize, etxChannels)
	for line, target := range pattern {
		row := target.(layout.Row)
		for lane := range row {
			key, level, slot := events[0], events[1], events[2]
			events = events[etxCellSize:]
			if lane == 0 && key == 0xff {
				previous := max(0, line-1)
				setCommand(pattern[previous].(layout.Row), 0, 'C', 0)
				if line != 0 {
					return pattern, nil
				}
			}

			if key == 0 || key > 96 {
				continue
			}

			if slot >= etxSlots {
				return nil, errInvalidModule
			}

			setNote(row, lane, dsmPitch(key+24), slot+1)
			setVolume(row, lane, (min(level, 127)+1)/2)
		}
	}

	return pattern, nil
}

func etxSlides(data *layout.Song, patterns [][]byte) {
	var levels, steps [etxChannels]int
	for order, number := range data.OrderList {
		pattern, events := data.Patterns[number], patterns[number]
		for line := range etxLength(events) / etxRowSize {
			row, plain := pattern[line].(layout.Row)
			if !plain {
				row = pattern[line].(*etxRow).Row
			}

			for lane, cell := range row {
				event := events[line*etxRowSize+lane*etxCellSize:]
				if cell.HasNote() {
					levels[lane], steps[lane] = int(cell.Volume)*4, 0
					rate := data.Instruments[cell.Instrument-1].SampleRate
					if s3mPeriod.TunedConverter.GetPeriodAtRate(note.Normal(event[0]+24), rate) < etxMinPeriod || event[0] == 96 {
						etxPlaybackCell(pattern, line, lane).limit = true
					}
				} else if event[0] == 0xfe {
					steps[lane] = etxStep(data.InitialBPM, int(event[1]))
				}

				if steps[lane] == 0 || levels[lane] == 0 {
					continue
				}

				active := etxPlaybackCell(pattern, line, lane)
				if active.slides == nil {
					active.slides = make(map[index.Order][etxSpeed]byte)
				}

				var ticks [etxSpeed]byte
				for tick := range ticks {
					levels[lane] = max(0, levels[lane]-steps[lane])
					ticks[tick] = byte((levels[lane] + 2) / 4)
				}

				active.slides[index.Order(order)] = ticks
			}
		}
	}
}

func etxStep(bpm, param int) int {
	if param == 0 {
		return 0
	}

	const durationMS = 600
	ticks := max(1, (durationMS*bpm+1250*param)/(2500*param))
	return min(255, 256/ticks)
}
