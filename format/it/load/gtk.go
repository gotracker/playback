package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/common"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
	"golang.org/x/text/encoding/charmap"
)

const (
	gtkHeaderSize        = 206
	gtkOrderBytes        = 512
	graoumfMaxOrders     = 256
	graoumfMaxRows       = 256
	graoumfMaxBytes      = 64 << 20
	graoumfDefaultSpeed  = 6
	graoumfDefaultBPM    = 125
	graoumfDefaultRate   = 8363
	graoumfMaxPan        = 4095
	graoumfFalconVersion = 5
)

type graoumfSong struct {
	file     itfile.File
	name     string
	version  int
	channels int
	restart  int
	patterns []song.Pattern
	bpm      int
	speed    int
	playback *graoumfSong
}

func GTK(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [gtkHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	version := int(header[3])
	if string(header[:3]) != "GTK" || version < 1 || version > 4 {
		return nil, errors.New("GTK: invalid signature or version")
	}

	samples, rows := graoumfWord(header[196:]), graoumfWord(header[198:])
	channels, orders, restart := graoumfWord(header[200:]), graoumfWord(header[202:]), graoumfWord(header[204:])
	if samples > 255 || rows < 1 || rows > graoumfMaxRows || channels < 1 || channels > 32 || orders > graoumfMaxOrders || restart >= orders {
		return nil, errors.New("GTK: invalid song dimensions or restart")
	}

	module := graoumfSong{name: graoumfName(header[4:36]), version: -version, channels: channels, restart: restart}
	file := &module.file
	file.Head.InitialSpeed, file.Head.InitialTempo = graoumfDefaultSpeed, graoumfDefaultBPM
	file.Head.GlobalVolume = 128
	for lane := range channels {
		file.Head.ChannelVol[lane] = 64
		if lane%4 == 1 || lane%4 == 2 {
			file.Head.ChannelPan[lane] = 64
		}
	}

	file.Samples = make([]itfile.FullSample, samples)
	remaining := uint64(graoumfMaxBytes)
	for slot := range file.Samples {
		if err := gtkSample(reader, &file.Samples[slot], version, &remaining); err != nil {
			return nil, fmt.Errorf("GTK sample %d: %w",
				slot+1,
				err)
		}
	}

	var orderData [gtkOrderBytes]byte
	if _, err := io.ReadFull(reader, orderData[:]); err != nil {
		return nil, err
	}

	if err := module.orders(orderData[:], orders); err != nil {
		return nil, err
	}

	eventSize := 4
	if version == 4 {
		eventSize = 5
	}

	data := make([]byte, rows*channels*eventSize)
	module.bpm, module.speed = graoumfDefaultBPM, graoumfDefaultSpeed
	for number := range module.patterns {
		if _, err := io.ReadFull(reader, data); err != nil {
			return nil, fmt.Errorf("GTK pattern %d: %w",
				number,
				err)
		}

		module.patterns[number] = module.pattern(data, rows, channels, eventSize, 0)
	}

	for slot := range file.Samples {
		sample := &file.Samples[slot]
		size := int64(sample.Header.Length)
		if sample.Header.Flags.Is16Bit() {
			size *= 2
		}

		data, err := io.ReadAll(io.LimitReader(reader, size))
		if err != nil {
			return nil, err
		}

		if int64(len(data)) != size {
			return nil, io.ErrUnexpectedEOF
		}

		sample.Data = data
	}

	return module.convert(features, false)
}

func gtkSample(reader io.Reader, sample *itfile.FullSample, version int, remaining *uint64) error {
	var raw [64]byte
	size := 48
	if version >= 3 {
		size = len(raw)
	}

	if _, err := io.ReadFull(reader, raw[:size]); err != nil {
		return err
	}

	header := &sample.Header
	nameSize, width, rate := 32, 1, graoumfDefaultRate
	if version >= 2 {
		nameSize = 28
		width, rate = graoumfWord(raw[size-20:]), graoumfWord(raw[size-18:])
	}

	copy(header.Name[:], graoumfName(raw[:nameSize]))
	if version >= 3 {
		if pan := graoumfWord(raw[42:]); pan <= graoumfMaxPan {
			header.DefaultPan = itfile.SamplePanValue(0x80 | graoumfPan64(pan))
		}
	}

	fields := raw[size-16 : size]
	length := binary.BigEndian.Uint32(fields)
	if width == 0 && length == 0 {
		width = 1
	}

	if width != 1 && width != 2 || length%uint32(width) != 0 || uint64(length) > *remaining {
		return errors.New("invalid sample width or length")
	}

	*remaining -= uint64(length)
	header.Flags = itfile.SampleFlagSampleExists
	header.ConvertFlags = itfile.ConvertFlagSignedSamples | itfile.ConvertFlagBigEndian
	if width == 2 {
		header.Flags |= itfile.SampleFlag16Bit
	}

	header.GlobalVolume = 64
	header.Volume = itfile.Volume(min(graoumfWord(fields[12:])/4, 64))
	header.C5Speed = graoumfRate(uint32(rate), int16(graoumfWord(fields[14:])))
	return graoumfSampleBounds(header, fields, uint32(width), -1)
}

func graoumfSampleBounds(header *itfile.Sample, fields []byte, unit uint32, loopType int) error {
	length := binary.BigEndian.Uint32(fields)
	begin, span := binary.BigEndian.Uint32(fields[4:]), binary.BigEndian.Uint32(fields[8:])
	header.Length = length / unit
	if loopType < 0 {
		if begin == 0 && span <= 2 {
			return nil
		}

		loopType = 1
	}

	if loopType == 0 || span == 0 {
		return nil
	}

	if begin >= length || span > length-begin {
		return errors.New("sample loop outside PCM")
	}

	header.LoopBegin, header.LoopEnd = begin/unit, (begin+span)/unit
	if header.LoopEnd > header.LoopBegin {
		header.Flags |= itfile.SampleFlagUseLoop
		if loopType&2 != 0 {
			header.Flags |= itfile.SampleFlagPingPongLoop
		}
	}

	return nil
}

func graoumfRate(rate uint32, fine int16) uint32 {
	if rate == 0 {
		rate = graoumfDefaultRate
	}

	const stepsPerOctave = 12 * 8
	return uint32(math.Round(float64(rate) * math.Exp2(float64(max(-8, min(fine, 7)))/stepsPerOctave)))
}

func graoumfPan64(pan int) byte {
	return byte((min(pan, graoumfMaxPan)*64 + graoumfMaxPan/2) / graoumfMaxPan)
}

func graoumfWord(field []byte) int {
	return int(binary.BigEndian.Uint16(field))
}

func graoumfName(field []byte) string {
	name, _, _ := bytes.Cut(field, []byte{0})
	decoded, _ := charmap.ISO8859_1.NewDecoder().Bytes(bytes.TrimRight(name, " "))
	return string(decoded)
}

func (module *graoumfSong) orders(data []byte, count int) error {
	if count < 1 || count > graoumfMaxOrders || module.restart >= count || count > len(data)/2 {
		return errors.New("Graoumf: invalid order list")
	}

	module.file.OrderList = make([]byte, count)
	var patterns int
	for order := range count {
		number := graoumfWord(data[order*2:])
		if number >= int(index.NextPattern) {
			return errors.New("Graoumf: pattern number out of range")
		}

		module.file.OrderList[order] = byte(number)
		patterns = max(patterns, number+1)
	}

	module.patterns = make([]song.Pattern, patterns)
	return nil
}

func (module *graoumfSong) convert(features []feature.Feature, linear bool) (*layout.Song[period.Hertz], error) {
	file := &module.file
	file.Head.OrderCount = uint16(len(file.OrderList))
	file.Head.InstrumentCount = uint16(len(file.Instruments))
	file.Head.SampleCount = uint16(len(file.Samples))
	file.Head.Flags |= itfile.IMPMFlagStereo | itfile.IMPMFlagEFGLinking
	if len(file.Instruments) > 0 {
		file.Head.Flags |= itfile.IMPMFlagUseInstruments
	}

	file.Head.TrackerVersion = 0x0214
	file.Head.PitchWheelDepth = 2
	file.Head.MixingVolume = 64
	props := common.OpenMPTProperties{Channels: uint16(module.channels), RestartOrder: uint32(module.restart)}
	if module.version >= 0 {
		props.SamplePreAmp.Set(256)
	}

	linear = common.ResolveLinearSlides(linear, features)
	loaded, err := convertItFileToTypedSong[period.Hertz](file, features, linear, nil, itExtensions{properties: props, mptm: true})
	if err != nil {
		return nil, err
	}

	loaded.Name, loaded.Patterns = module.name, module.patterns
	return loaded, nil
}
