package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
	"golang.org/x/text/encoding/charmap"
)

const (
	mt2Packed         = 0x01
	mt2Automation     = 0x02
	mt2DrumAuto       = 0x08
	mt2MasterAuto     = 0x10
	mt2DrumLanes      = 8
	mt2DrumSize       = 274
	mt2MiddleC        = 60
	mt2ExtendedFilter = 0x1000
)

type mt2Header struct {
	Magic          [4]byte
	_              uint32
	Version        uint16
	_              [32]byte
	Title          [64]byte
	Orders         uint16
	Restart        uint16
	Patterns       uint16
	Channels       uint16
	SamplesPerTick uint16
	Speed          byte
	LinesPerBeat   byte
	Flags          uint32
	Instruments    uint16
	Samples        uint16
	OrderList      [256]byte
	DrumSize       uint16
}

func (header *mt2Header) read(reader io.Reader) (int, error) {
	if err := binary.Read(reader, binary.LittleEndian, header); err != nil {
		return 0, err
	}

	if string(header.Magic[:]) != "MT20" || header.Version < 0x200 || header.Version >= 0x300 || header.Channels == 0 || header.Channels > 64 || header.Samples > 256 || header.Instruments > 255 {
		return 0, errors.New("MT2: invalid song header")
	}

	if header.Orders == 0 || header.Orders > 256 || header.Patterns == 0 || int(header.Patterns) > int(index.NextPattern) {
		return 0, errors.New("MT2: invalid order or pattern count")
	}

	for _, pattern := range header.OrderList[:header.Orders] {
		if uint16(pattern) >= header.Patterns {
			return 0, errors.New("MT2: missing order pattern")
		}
	}

	header.Speed = min(max(header.Speed, 1), 31)
	header.LinesPerBeat = min(max(header.LinesPerBeat, 1), 32)
	channels := int(header.Channels)
	if header.DrumSize != 0 {
		if header.Instruments+mt2DrumLanes > 255 {
			return 0, errors.New("MT2: insufficient drum instrument slots")
		}

		channels += mt2DrumLanes
	}

	return channels, nil
}

func mt2Name(field []byte) string {
	name, _, _ := bytes.Cut(field, []byte{0})
	decoded, _ := charmap.Windows1252.NewDecoder().Bytes(name)
	return string(decoded)
}

func (header *mt2Header) timing(legacy bool, precise []byte) (int, song.Timing) {
	const rate = 44100
	timing := song.Timing{RowsPerBeat: int(header.LinesPerBeat)}
	interval := float64(header.SamplesPerTick)
	if interval <= 1 || interval >= 5000 {
		interval = 0
	}

	if !legacy && len(precise) >= 8 {
		value := math.Float64frombits(binary.LittleEndian.Uint64(precise))
		if value > 1e-8 && !math.IsInf(value, 0) {
			interval = value
		}
	}

	if interval == 0 {
		return 125, timing
	}

	bpm := rate * 2.5 / interval
	if !legacy {
		timing.Mode = song.TempoModern
		bpm = rate * 60 / (float64(header.Speed) * float64(header.LinesPerBeat) * interval)
	}

	fixed := int(math.Round(min(max(bpm, 1), song.MaxExtendedBPM) * song.TempoPrecision))
	timing.Fraction = fixed % song.TempoPrecision
	return fixed / song.TempoPrecision, timing
}

func readMT2Extras(src *amsReader) (map[string][]byte, error) {
	block := amsReader{data: src.take(int(src.u32()))}
	if src.err != nil {
		return nil, src.err
	}

	chunks := make(map[string][]byte)
	for len(block.data) != 0 {
		id := string(block.take(4))
		data := block.take(int(block.u32()))
		if block.err != nil {
			return nil, block.err
		}

		switch id {
		case "BPM+", "TRKS", "VST2":
			chunks[id] = data
		}
	}

	return chunks, nil
}

func (header *mt2Header) skipAutomation(src *amsReader, plugins []byte) error {
	if header.Flags&mt2Automation == 0 {
		return nil
	}

	lanes := int(header.Channels)
	if header.DrumSize != 0 && header.Flags&mt2DrumAuto != 0 {
		lanes += mt2DrumLanes
	}

	if header.Flags&mt2MasterAuto != 0 {
		lanes++
	}

	if header.Version >= 0x250 && plugins != nil {
		if len(plugins) < 4 || binary.LittleEndian.Uint32(plugins) > 256 {
			return errors.New("MT2: invalid automation plugin count")
		}

		lanes += int(binary.LittleEndian.Uint32(plugins))
	}

	const envelopeSize = 4 + 64*4
	for range int(header.Patterns) * lanes {
		var mask uint32
		if header.Version >= 0x203 {
			mask = src.u32()
			src.take(4)
		} else {
			mask = uint32(src.u16())
			src.take(2)
		}

		src.take(bits.OnesCount32(mask) * envelopeSize)
		if src.err != nil {
			return src.err
		}
	}

	return nil
}

func (header *mt2Header) arrangement(src *amsReader, channels int, drums []byte, features []feature.Feature) (*layout.Song[period.Hertz], error) {
	extra, err := readMT2Extras(src)
	if err != nil {
		return nil, err
	}

	var file itfile.File
	file.OrderList = header.OrderList[:header.Orders]
	file.Head.Flags = itfile.IMPMFlagEFGLinking | mt2ExtendedFilter
	file.Head.InitialSpeed, file.Head.InitialTempo = header.Speed, 125
	file.Head.GlobalVolume, file.Head.MixingVolume = 128, 96
	tracks := extra["TRKS"]
	if len(tracks) >= 2 {
		file.Head.MixingVolume = itfile.FineVolume(tracks[1])
		if file.Head.MixingVolume == 0 {
			file.Head.MixingVolume = 48
		}

		tracks = tracks[2:]
	}

	loaded, err := newIMFMT2Song(&file, channels, true, features)
	if err != nil {
		return nil, err
	}

	loaded.Name = mt2Name(header.Title[:])
	if header.Restart < header.Orders {
		loaded.RestartOrder = index.Order(header.Restart)
	}

	for len(loaded.ChannelSettings) < channels {
		setting := loaded.ChannelSettings[0]
		setting.OutputChannelNum = len(loaded.ChannelSettings)
		loaded.ChannelSettings = append(loaded.ChannelSettings, setting)
	}

	const trackSize = 1030
	for lane := range min(channels, len(tracks)/trackSize) {
		loaded.ChannelSettings[lane].ChannelVolume = volume.FineVolume(binary.LittleEndian.Uint16(tracks[lane*trackSize:]) >> 10 * 2)
	}

	budget := imfMT2MaxCells
	var legacy bool
	loaded.Patterns = make([]song.Pattern, header.Patterns)
	for number := range loaded.Patterns {
		pattern, classic, err := header.pattern(src, channels, &budget)
		if err != nil {
			return nil, fmt.Errorf("MT2 pattern %d: %w",
				number,
				err)
		}

		loaded.Patterns[number] = pattern
		legacy = legacy || classic
	}

	loaded.InitialBPM, loaded.Timing = header.timing(legacy, extra["BPM+"])
	if drums != nil {
		if err := header.addDrums(src, drums, loaded, &budget); err != nil {
			return nil, err
		}
	}

	if err := header.skipAutomation(src, extra["VST2"]); err != nil {
		return nil, err
	}

	return loaded, nil
}

func MT2(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header mt2Header
	channels, err := header.read(reader)
	if err != nil {
		return nil, err
	}

	src, err := readIMFMT2Body(reader)
	if err != nil {
		return nil, err
	}

	var drums []byte
	if header.DrumSize != 0 {
		drums = src.take(mt2DrumSize)
		if src.err != nil {
			return nil, src.err
		}
	}

	loaded, err := header.arrangement(src, channels, drums, features)
	if err != nil {
		return nil, err
	}

	if err := header.instruments(src, drums, loaded, features); err != nil {
		return nil, err
	}

	return loaded, nil
}
