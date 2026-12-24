package common

import (
	"encoding/binary"
	"io"

	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/song"
	optional "github.com/heucuva/optional"
)

type OpenMPTProperties struct {
	Timing               song.Timing
	DefaultBPM           int
	PluginSlots          []uint32
	InstrumentResamplers []*sampling.Resampler
	SongResampler        *sampling.Resampler
	MixLevels            optional.Value[uint32]
	SamplePreAmp         optional.Value[uint32]
	Channels             uint16
}

func (props *OpenMPTProperties) Read(reader io.Reader, instruments int) {
	var tag [4]byte
	if _, err := io.ReadFull(reader, tag[:]); err != nil {
		return
	}

	if string(tag[:]) == "XTPM" {
		for {
			if _, err := io.ReadFull(reader, tag[:]); err != nil {
				return
			}

			if string(tag[:]) == "STPM" {
				break
			}

			if !props.readProperty(reader, string(tag[:]), instruments, false) {
				return
			}
		}
	}

	if string(tag[:]) != "STPM" {
		return
	}

	for {
		if _, err := io.ReadFull(reader, tag[:]); err != nil || !props.readProperty(reader, string(tag[:]), 1, true) {
			return
		}
	}
}

func (props *OpenMPTProperties) readProperty(reader io.Reader, tag string, count int, isSong bool) bool {
	var size [2]byte
	if _, err := io.ReadFull(reader, size[:]); err != nil {
		return false
	}

	width := int(binary.LittleEndian.Uint16(size[:]))
	if isSong && tag == "SWNG" {
		return props.readSwing(reader, width)
	}

	wanted := isSong && (tag == "RSMP" || tag == ".MMP" || tag == ".APS" || tag == "...C" ||
		tag == "..MT" || tag == ".BPR" || tag == "..TD" || tag == "DTFR") ||
		!isSong && (tag == "...R" || tag == ".PiM" && len(props.PluginSlots) == count)
	if !wanted || (width != 1 && width != 2 && width != 4) {
		_, err := io.CopyN(io.Discard, reader, int64(width)*int64(count))
		return err == nil
	}

	data := make([]byte, width*count)
	if _, err := io.ReadFull(reader, data); err != nil {
		return false
	}

	if tag == "...R" && props.InstrumentResamplers == nil {
		props.InstrumentResamplers = make([]*sampling.Resampler, count)
	}

	for index := range count {
		var raw [4]byte
		copy(raw[:], data[index*width:(index+1)*width])
		value := binary.LittleEndian.Uint32(raw[:])
		switch tag {
		case "..MT":
			if value <= song.TempoModern {
				props.Timing.Mode = int(value)
			}

		case ".BPR":
			if value > 0 && value <= 4096 {
				props.Timing.RowsPerBeat = int(value)
			}

		case "..TD":
			if value >= 32 && value <= song.MaxExtendedBPM {
				props.DefaultBPM = int(value)
			}

		case "DTFR":
			const precision = 10000
			if value < precision {
				props.Timing.Fraction = float64(value) / precision
			}

		case ".MMP":
			props.MixLevels.Set(value)
		case ".APS":
			props.SamplePreAmp.Set(value)
		case "...C":
			props.Channels = uint16(value)
		case ".PiM":
			if value > 250 {
				value = 0
			}

			props.PluginSlots[index] = value
		default:
			if value > uint32(sampling.SINC8) {
				continue
			}

			resampler := sampling.NewResampler(sampling.Mode(value))
			if isSong {
				props.SongResampler = resampler
			} else {
				props.InstrumentResamplers[index] = resampler
			}
		}
	}

	return true
}

func (props *OpenMPTProperties) readSwing(reader io.Reader, width int) bool {
	const maxEntries = 4096
	if width < 2 || width > 2+4*maxEntries {
		_, err := io.CopyN(io.Discard, reader, int64(width))
		return err == nil
	}

	data := make([]byte, width)
	if _, err := io.ReadFull(reader, data); err != nil {
		return false
	}

	count := int(binary.LittleEndian.Uint16(data))
	if count == 0 || width != 2+4*count {
		return true
	}

	const unity = 1 << 24
	swing := make([]float64, count)
	var sum float64
	for index := range swing {
		factor := binary.LittleEndian.Uint32(data[2+4*index:])
		swing[index] = float64(min(max(factor, unity/4), unity*4))
		sum += swing[index]
	}

	for index := range swing {
		swing[index] *= float64(count) / sum
	}

	props.Timing.Swing = swing
	return true
}
