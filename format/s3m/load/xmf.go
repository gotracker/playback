package load

import (
	"bytes"
	"encoding/binary"
	"io"

	modfile "github.com/gotracker/goaudiofile/music/tracked/mod"
	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	xmfOldDemo = 2
	xmfGame    = 3
	xmfDemo    = 4

	xmfSampleSize  = 16
	xmfSampleCount = 256
	xmfProbeCount  = (1084 - 1) / xmfSampleSize
	xmfOrders      = 1 + xmfSampleCount*xmfSampleSize
	xmfCounts      = xmfOrders + 256
	xmfRows        = 64
	xmfCellSize    = 6
	xmf16Bit       = 0x04
	xmfLoop        = 0x08
	xmfPingPong    = 0x10
)

func xmfUint24(data []byte) int {
	return int(data[0]) | int(data[1])<<8 | int(data[2])<<16
}

func xmfSampleLength(header []byte, variant byte) (int, bool) {
	start, end := xmfUint24(header), xmfUint24(header[3:])
	length := xmfUint24(header[9:]) - xmfUint24(header[6:])
	flags, rate := header[13], binary.LittleEndian.Uint16(header[14:])
	if length < 0 || flags&^(xmf16Bit|xmfLoop|xmfPingPong) != 0 || flags&xmf16Bit != 0 && length%2 != 0 {
		return 0, false
	}

	if flags&xmfPingPong != 0 && flags&xmfLoop == 0 || flags&xmfLoop != 0 && end == 0 {
		return 0, false
	}

	if start > end || end != 0 && (start == end || end >= length) {
		return 0, false
	}

	if length > 0 && (variant == xmfOldDemo && rate >= 0x8000 || variant != xmfOldDemo && rate < 100) {
		return 0, false
	}

	return length, true
}

func LooksLikeXMF(prefix []byte) bool {
	if len(prefix) < 1+xmfProbeCount*xmfSampleSize || prefix[0] < xmfOldDemo || prefix[0] > xmfDemo {
		return false
	}

	for slot := range xmfProbeCount {
		if _, ok := xmfSampleLength(prefix[1+slot*xmfSampleSize:], prefix[0]); !ok {
			return false
		}
	}

	return true
}

func XMF(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [xmfCounts + 2]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	variant := header[0]
	channels, count := int(header[xmfCounts])+1, int(header[xmfCounts+1])+1
	if variant < xmfOldDemo || variant > xmfDemo || channels > 32 {
		return nil, errInvalidModule
	}

	orders, _, _ := bytes.Cut(header[xmfOrders:xmfCounts], []byte{0xff})
	if len(orders) == 0 {
		return nil, errInvalidModule
	}

	for _, order := range orders {
		if int(order) >= count || index.Pattern(order) == index.NextPattern {
			return nil, errInvalidModule
		}
	}

	var lengths [xmfSampleCount]int
	var slots, total int
	bank := header[1:xmfOrders]
	for slot := range lengths {
		length, ok := xmfSampleLength(bank[slot*xmfSampleSize:], variant)
		if !ok || length > amfMaxBytes-total {
			return nil, errInvalidModule
		}

		if length != 0 {
			slots = slot + 1
		}

		lengths[slot], total = length, total+length
	}

	if slots == 0 {
		return nil, errInvalidModule
	}

	patternBytes := count * channels * xmfRows * xmfCellSize
	body, err := amfBody(reader)
	if err != nil {
		return nil, err
	}

	if len(body) < channels+patternBytes+total {
		return nil, io.ErrUnexpectedEOF
	}

	pans := body[:channels]
	for _, pan := range pans {
		if pan > 15 {
			return nil, errInvalidModule
		}
	}

	patterns, err := xmfPatterns(body[channels:channels+patternBytes], channels, count, variant, features)
	if err != nil {
		return nil, err
	}

	pcm := body[channels+patternBytes:]
	samples := make([]s3mfile.SCRSFull, slots)
	for slot := range samples {
		info := bank[slot*xmfSampleSize:]
		flags, length := info[13], lengths[slot]
		wide := flags&xmf16Bit != 0
		var start, end uint32
		if flags&xmfLoop != 0 {
			start, end = uint32(xmfUint24(info)+1), uint32(xmfUint24(info[3:])+1)
			if wide {
				end = min(end, uint32(length/2))
			}
		}

		rate := binary.LittleEndian.Uint16(info[14:])
		if variant == xmfOldDemo {
			rate = 8363
		}

		level := byte((int(info[12]) + 2) / 4)
		samples[slot] = amfPCM(pcm[:length:length], nil, uint32(rate), level, start, end, wide)
		pcm = pcm[length:]
	}

	data, err := importedSong(orders, 6, 125, channels, 0, samples, true, features)
	if err != nil {
		return nil, err
	}

	data.ChannelSettings[0].Memory.Shared.XMFEffects = true
	data.Patterns = patterns
	xmfPlaybackRows(data, variant != xmfDemo)

	data.SampleMix.PreAmp = 48.0 / 128
	if variant == xmfGame {
		data.SampleMix.PreAmp = 192.0 / 128
	}

	for lane, pan := range pans {
		data.ChannelSettings[lane].InitialPanning = panning.FromMOD(pan * 17)
	}

	for slot, sample := range data.Instruments {
		info := bank[slot*xmfSampleSize:]
		if variant != xmfOldDemo && lengths[slot] > 0 {
			sample.SampleRate = frequency.Frequency(binary.LittleEndian.Uint16(info[14:]))
		}

		if info[13]&xmfPingPong != 0 {
			ptmPingPong(data, slot)
		}
	}

	return data, nil
}

func xmfPatterns(events []byte, channels, count int, variant byte, features []feature.Feature) ([]song.Pattern, error) {
	var source modfile.File
	source.Samples = make([]modfile.SampleData, len(source.Head.Instrument))
	source.Patterns = make([]modfile.Pattern, count)
	input := events
	for number := range source.Patterns {
		pattern := modfile.NewPattern(channels * 2)
		for _, row := range pattern {
			for lane := range channels {
				for column := range 2 {
					command, param := input[2+column], input[5-column]
					switch command {
					case 0x0b:
						if param < 255 {
							param++
						}
					case 0x0c:
						param = byte((int(param) + 3) / 4)
					case 0x10, 0x11:
						command, param = 0x0e, 0x80|command<<4|param&15
					case 0x12:
						continue
					default:
						if command > 0x12 {
							return nil, errInvalidModule
						}
					}

					row[2*lane+column] = modfile.Channel{0, input[0], command, param}
				}

				input = input[xmfCellSize:]
			}
		}

		source.Patterns[number] = pattern
	}

	effects, err := convertMOD(&source, features)
	if err != nil {
		return nil, err
	}

	patterns := make([]song.Pattern, count)
	for number, translated := range effects.Patterns {
		pattern := importedPattern(xmfRows, channels)
		for line, target := range pattern {
			row := target.(layout.Row)
			columns := translated[line].(layout.Row)
			for lane := range row {
				pitch := s3mfile.Note(0xff)
				if events[0] > 0 && events[0] <= 77 {
					pitch = amfPitch(int(events[0]) + 23)
				}

				if pitch != 0xff || events[1] != 0 {
					setNote(row, lane, pitch, events[1])
				}

				var cell ultCell
				for column := 2 * lane; column < min(2*lane+2, len(columns)); column++ {
					effect := columns[column]
					if effect.HasVolume() {
						setVolume(row, lane, byte(effect.Volume))
					}

					if !effect.HasCommand() {
						continue
					}

					if variant != xmfDemo && effect.Command == 'T'-'@' && effect.Info == 0x20 {
						effect.Command = 'A' - '@'
					}

					if row[lane].HasCommand() {
						cell.other, cell.param = effect.Command+'@', byte(effect.Info)
					} else {
						setCommand(row, lane, effect.Command+'@', byte(effect.Info))
					}
				}

				cell.Data = row[lane]
				cell.store(pattern, line, lane)
				events = events[xmfCellSize:]
			}
		}

		patterns[number] = pattern
	}

	return patterns, nil
}
