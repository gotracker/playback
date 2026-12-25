package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/common"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	itpProjectLimit = 64 << 20
	itpPathLimit    = 32 << 10
	itpCellSize     = 6
	itpProjectFlag  = 0x20000
	itpEmbedHeaders = 0x40000
)

type itpReader struct {
	data []byte
	err  error
}

func (input *itpReader) take(size uint32) []byte {
	if input.err != nil {
		return nil
	}

	if size > uint32(len(input.data)) {
		input.err = io.ErrUnexpectedEOF
		return nil
	}

	block := input.data[:size:size]
	input.data = input.data[size:]
	return block
}

func (input *itpReader) number() uint32 {
	if block := input.take(4); block != nil {
		return binary.LittleEndian.Uint32(block)
	}

	return 0
}

func (input *itpReader) text(size uint32) string {
	value, _, _ := bytes.Cut(input.take(size), []byte{0})
	return string(value)
}

func ITP(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [8]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, fmt.Errorf("ITP header: %w", err)
	}

	version := binary.LittleEndian.Uint32(header[4:])
	if string(header[:4]) != "pti." || version < 0x100 || version > 0x103 {
		return nil, errors.New("invalid ITP signature or version")
	}

	raw, err := io.ReadAll(io.LimitReader(reader, itpProjectLimit+1))
	if err != nil {
		return nil, err
	}

	if len(raw) > itpProjectLimit {
		return nil, errors.New("ITP project size limit exceeded")
	}

	input := itpReader{data: raw}
	name := input.text(input.number())
	input.take(input.number())
	flags, global, preamp := input.number(), input.number(), input.number()
	speed, bpm := input.number(), input.number()
	channels, nameWidth := input.number(), input.number()
	var file itfile.File
	if flags&itpProjectFlag == 0 || channels == 0 || channels > uint32(len(file.Head.ChannelPan)) || speed == 0 || speed > 255 || bpm < 32 || bpm > song.MaxExtendedBPM {
		return nil, errors.New("invalid ITP song header")
	}

	file.Head.TrackerVersion, file.Head.TrackerCompatVersion = 0x214, 0x214
	file.Head.InitialSpeed, file.Head.InitialTempo = byte(speed), byte(min(bpm, 255))
	file.Head.GlobalVolume = itfile.FineVolume(min(global, 256) / 2)
	file.Head.MixingVolume = itfile.FineVolume(min(preamp, 128))
	file.Head.Flags = itfile.IMPMFlagStereo
	if flags&0x04 != 0 {
		file.Head.Flags |= itfile.IMPMFlagOldEffects
	}

	if flags&0x08 != 0 {
		file.Head.Flags |= itfile.IMPMFlagEFGLinking
	}

	if flags&0x10 != 0 {
		file.Head.Flags |= itfile.IMPMFlagLinearSlides
	}

	if flags&0x8000 != 0 {
		file.Head.Flags |= 0x1000
	}

	for number := range channels {
		pan, options, volume := input.number(), input.number(), input.number()
		input.take(nameWidth)
		position := itfile.PanValue(min(pan, 256) / 4)
		if options&0x800 != 0 {
			position = 100
		}

		if options&0x100 != 0 {
			position |= 0x80
		}

		file.Head.ChannelPan[number] = position
		file.Head.ChannelVol[number] = itfile.Volume(min(volume, 64))
	}

	input.take(input.number())
	macros := embeddedMacros(&file, 0, input.take(input.number()))
	count := input.number()
	if count > 255 {
		return nil, errors.New("ITP instrument index limit exceeded")
	}

	paths := make([]string, count)
	var pathSize uint32
	if version <= 0x102 {
		pathSize = input.number()
	}

	for slot := range paths {
		if version == 0x103 {
			pathSize = input.number()
		}

		if pathSize > itpPathLimit {
			return nil, errors.New("ITP instrument path too long")
		}

		paths[slot] = input.text(pathSize)
	}

	orders := input.number()
	if orders == 0 || orders > 256 {
		return nil, errors.New("invalid ITP order count")
	}

	file.OrderList = input.take(orders)
	file.Head.OrderCount = uint16(orders)
	patterns, err := input.patterns(channels, file.OrderList)
	if err != nil {
		return nil, err
	}

	remaining := uint64(mptSampleLimit)
	if err := input.samples(&file, &remaining); err != nil {
		return nil, err
	}

	props := common.OpenMPTProperties{DefaultBPM: int(bpm)}
	props.SamplePreAmp.Set(preamp)
	if version >= 0x101 && flags&itpEmbedHeaders != 0 && bytes.HasPrefix(input.data, []byte("HIBE")) {
		input.take(4)
		for slot := uint32(0); slot < count && len(input.data) != 0 && input.err == nil; {
			if bytes.HasPrefix(input.data, []byte("STPM")) {
				break
			}

			switch string(input.take(4)) {
			case "@PES", "XTPM":
				slot++
			default:
				if width := input.take(2); width != nil {
					input.take(uint32(binary.LittleEndian.Uint16(width)))
				}
			}
		}
	}

	if input.err != nil {
		return nil, input.err
	}

	if bytes.HasPrefix(input.data, []byte("STPM")) {
		if _, err := props.ReadUntilMPTM(bytes.NewReader(input.data), len(paths), false); err != nil {
			return nil, fmt.Errorf("ITP song properties: %w", err)
		}
	}

	props.Channels = uint16(channels)
	if count != 0 {
		file.Head.Flags |= itfile.IMPMFlagUseInstruments
		file.Head.InstrumentCount = uint16(count)
		file.Instruments = make([]itfile.IMPIIntf, count)
		resolver := feature.Resources(features)
		budget := mptSampleLimit
		for slot, path := range paths {
			if path == "" {
				continue
			}

			resource, err := resolver.Read(path, budget)
			if err != nil {
				return nil, fmt.Errorf("ITP instrument %d: %w", slot+1, err)
			}

			budget -= len(resource)
			if err := addITPInstrument(&file, slot, resource, &remaining); err != nil {
				return nil, fmt.Errorf("ITP instrument %q: %w", path, err)
			}
		}
	}

	conversion := uint64(mptSampleLimit)
	for _, sample := range file.Samples {
		planes := 1
		if sample.Header.Flags.IsStereo() {
			planes = 2
		}

		cost := sampleConversionBytes(sample.Header, planes, features)
		if cost > conversion {
			return nil, errors.New("ITP sample conversion limit exceeded")
		}

		conversion -= cost
	}

	linear := common.ResolveLinearSlides(file.Head.Flags.IsLinearSlides(), features)
	data, err := convertItFileToTypedSong[period.Hertz](&file, features, linear, macros, itExtensions{properties: props})
	if err != nil {
		return nil, err
	}

	data.Name = name
	if props.RestartOrder < orders {
		data.RestartOrder = index.Order(props.RestartOrder)
	}

	data.Patterns = patterns
	return data, nil
}

func (input *itpReader) samples(file *itfile.File, remaining *uint64) error {
	total, embedded := input.number(), input.number()
	if total > itpMaxSamples || embedded > total {
		return errors.New("invalid ITP sample counts")
	}

	file.Samples = make([]itfile.FullSample, total)
	for range embedded {
		slot := input.number()
		if slot == 0 || slot > total || file.Samples[slot-1].Header.IMPS[0] != 0 {
			return errors.New("invalid ITP embedded sample index")
		}

		var header itfile.Sample
		if _, err := binary.Decode(input.take(uint32(binary.Size(header))), binary.LittleEndian, &header); err != nil {
			return err
		}

		sample, err := itpSample(header, input.take(input.number()), remaining)
		if err != nil {
			return fmt.Errorf("ITP embedded sample %d: %w", slot, err)
		}

		file.Samples[slot-1] = sample
	}

	return input.err
}
