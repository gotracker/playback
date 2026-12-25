package load

import (
	"encoding/binary"
	"io"
	"math/bits"

	modfile "github.com/gotracker/goaudiofile/music/tracked/mod"
	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/loop"
)

const (
	packedMODHeaderSize = 1084
	packedMODOrders     = 950
	packedMODMagic      = 1080
	packedMODChannels   = 4
	nruPatternLimit     = 64
	nruSampleSize       = 16
	nruFinetuneStep     = 72
)

var packedMODPeriods = [...]uint16{
	0,
	856, 808, 762, 720, 678, 640, 604, 570, 538, 508, 480, 453,
	428, 404, 381, 360, 339, 320, 302, 285, 269, 254, 240, 226,
	214, 202, 190, 180, 170, 160, 151, 143, 135, 127, 120, 113,
}

func packedMODWords(words uint16) modfile.WordLength {
	return modfile.WordLength(bits.ReverseBytes16(words))
}

func packedMODCell(note, sample, effect, param byte) modfile.Channel {
	period := packedMODPeriods[note]
	return modfile.Channel{sample&0x10 | byte(period>>8), byte(period), sample<<4 | effect, param}
}

func packedMODPatternCount(header []byte, limit, spareOrders int) int {
	count := int(header[packedMODOrders])
	if count == 0 || count >= 128 {
		return 0
	}

	var patterns int
	for slot, order := range header[packedMODOrders+2 : packedMODMagic] {
		if int(order) >= limit || slot >= count+spareOrders && order != 0 {
			return 0
		}

		patterns = max(patterns, int(order)+1)
	}

	return patterns
}

func newPackedMOD(header []byte, patterns int) *modfile.File {
	var source modfile.File
	source.Head.SongLen = header[packedMODOrders]
	source.Head.RestartPos = 0x7f
	copy(source.Head.Order[:], header[packedMODOrders+2:packedMODMagic])
	copy(source.Head.Sig[:], "M.K.")
	source.Patterns = make([]modfile.Pattern, patterns)
	return &source
}

func readPackedMODPatterns(reader io.Reader, source *modfile.File, width int, decode func([]byte) (modfile.Channel, bool)) error {
	var raw [64 * packedMODChannels * 4]byte
	for number := range source.Patterns {
		pattern := modfile.NewPattern(packedMODChannels)
		cells := raw[:len(pattern)*packedMODChannels*width]
		if _, err := io.ReadFull(reader, cells); err != nil {
			return err
		}

		for _, row := range pattern {
			for channel := range row {
				cell, valid := decode(cells[:width])
				if !valid {
					return errInvalidModule
				}

				row[channel] = cell
				cells = cells[width:]
			}
		}

		source.Patterns[number] = pattern
	}

	return nil
}

func readPackedMODSamples(reader io.Reader, source *modfile.File) error {
	source.Samples = make([]modfile.SampleData, len(source.Head.Instrument))
	for slot, sample := range source.Head.Instrument {
		source.Samples[slot] = make(modfile.SampleData, sample.Len.Value())
		if _, err := io.ReadFull(reader, source.Samples[slot]); err != nil {
			return err
		}
	}

	return nil
}

func convertFixedPanMOD(source *modfile.File, features []feature.Feature, vblank bool) (*layout.Song, error) {
	data, err := convertMOD(source, features)
	if err != nil {
		return nil, err
	}

	for _, pattern := range data.Patterns {
		for _, row := range pattern {
			cells := row.(layout.Row)
			for number := range cells {
				cell := &cells[number]
				switch {
				case cell.MODEffect>>8 == 8 || cell.MODEffect>>4 == 0xe8:
					cell.What &^= s3mfile.PatternFlagCommand
					cell.Command, cell.Info = 0, 0

				case vblank && cell.MODEffect>>8 == 0xf:
					cell.Command = 'A' - '@'
				}
			}
		}
	}

	return data, nil
}

func LooksLikeNoiseRunner(header []byte) bool {
	if len(header) < packedMODHeaderSize || string(header[packedMODMagic:packedMODHeaderSize]) != "M.K." {
		return false
	}

	var totalWords int
	for slot := range 31 {
		sample := header[slot*nruSampleSize:]
		volume := binary.BigEndian.Uint16(sample)
		address := binary.BigEndian.Uint32(sample[2:])
		words := binary.BigEndian.Uint16(sample[6:])
		loopAddress := binary.BigEndian.Uint32(sample[8:])
		loopWords := binary.BigEndian.Uint16(sample[12:])
		fine := int16(binary.BigEndian.Uint16(sample[14:]))
		if volume > 64 || address > 0x1fffff || address&1 != 0 || words >= 0x8000 {
			return false
		}

		if fine < 0 && (fine < -15*nruFinetuneStep || fine%nruFinetuneStep != 0) {
			return false
		}

		if words == 0 {
			if loopAddress != address || loopWords != 1 {
				return false
			}

			continue
		}

		length := uint32(words) * 2
		start := loopAddress - address
		if loopAddress < address || start >= length || uint32(loopWords)*2 > length-start {
			return false
		}

		totalWords += int(words)
	}

	return totalWords >= 32 && packedMODPatternCount(header, nruPatternLimit, 0) != 0
}

func nruCell(raw []byte) (modfile.Channel, bool) {
	if raw[0]&0xc3 != 0 || raw[2]&1 != 0 || raw[2] > 72 || raw[3]&7 != 0 {
		return modfile.Channel{}, false
	}

	effect := raw[0] >> 2
	switch effect {
	case 0:
		effect = 3
	case 3:
		effect = 0
	}

	return packedMODCell(raw[2]/2, raw[3]>>3, effect, raw[1]), true
}

func NoiseRunner(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [packedMODHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	if !LooksLikeNoiseRunner(header[:]) {
		return nil, errInvalidModule
	}

	source := newPackedMOD(header[:], packedMODPatternCount(header[:], nruPatternLimit, 0))
	if err := readPackedMODPatterns(reader, source, 4, nruCell); err != nil {
		return nil, err
	}

	var loops [31]loop.Settings
	for slot := range source.Head.Instrument {
		raw := header[slot*nruSampleSize:]
		sample := &source.Head.Instrument[slot]
		sample.Volume = raw[1]
		sample.Len = packedMODWords(binary.BigEndian.Uint16(raw[6:]))
		if fine := int16(binary.BigEndian.Uint16(raw[14:])); fine < 0 {
			sample.FineTune = byte(-fine / nruFinetuneStep)
		}

		span := binary.BigEndian.Uint16(raw[12:])
		sample.LoopEnd = packedMODWords(max(1, span))
		if span > 1 {
			start := int(binary.BigEndian.Uint32(raw[8:]) - binary.BigEndian.Uint32(raw[2:]))
			loops[slot] = loop.Settings{Begin: start, End: start + int(span)*2}
		}
	}

	if err := readPackedMODSamples(reader, source); err != nil {
		return nil, err
	}

	data, err := convertFixedPanMOD(source, features, false)
	if err != nil {
		return nil, err
	}

	for slot, settings := range loops {
		if settings.End != 0 {
			pcm := data.Instruments[slot].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
			pcm.SustainLoop = &loop.Normal{Settings: settings}
		}
	}

	return data, nil
}
