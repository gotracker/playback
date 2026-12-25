package common

import (
	"encoding/binary"
	"io"
	"math"
	"strings"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/song"
	optional "github.com/heucuva/optional"
)

type OpenMPTProperties struct {
	Timing               song.Timing
	DefaultBPM           int
	RestartOrder         uint32
	Macros               *filter.MacroTable
	FilterPlugins        map[int]filter.Info
	ChannelPlugins       []uint32
	PluginSlots          []uint32
	InstrumentRampUp     []uint16
	InstrumentResamplers []*sampling.Resampler
	SongResampler        *sampling.Resampler
	MixLevels            optional.Value[uint32]
	SamplePreAmp         optional.Value[uint32]
	Channels             uint16
}

func (props *OpenMPTProperties) Read(reader io.Reader, instruments int) {
	props.ReadUntilMPTM(reader, instruments, false)
}

func (props *OpenMPTProperties) ReadUntilMPTM(reader io.Reader, instruments int, legacyTunings bool) (bool, error) {
	var tag [4]byte
	started, songProperties := false, false
	for {
		size, err := io.ReadFull(reader, tag[:])
		if err == io.EOF {
			return false, nil
		}

		if err != nil {
			if legacyTunings && err == io.ErrUnexpectedEOF && (strings.HasPrefix("HSCT", string(tag[:size])) || strings.HasPrefix("228", string(tag[:size]))) {
				return true, err
			}

			if !started && err == io.ErrUnexpectedEOF && !strings.HasPrefix("STPM", string(tag[:size])) && !strings.HasPrefix("XTPM", string(tag[:size])) {
				return false, nil
			}

			return false, err
		}

		switch {
		case legacyTunings && string(tag[:]) == "HSCT":
			return true, nil
		case legacyTunings && string(tag[:]) == "228\x02":
			size, err := io.ReadFull(reader, tag[:2])
			return strings.HasPrefix("TC", string(tag[:size])), err
		case string(tag[:]) == "228\x04":
			size, err := io.ReadFull(reader, tag[:])
			return strings.HasPrefix("mptm", string(tag[:size])), err
		case !started && string(tag[:]) == "XTPM":
			started = true
		case !songProperties && string(tag[:]) == "STPM":
			started, songProperties = true, true
			instruments = 1
		case !started:
			return false, nil
		case !props.readProperty(reader, string(tag[:]), instruments, songProperties):
			return false, io.ErrUnexpectedEOF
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

	wanted := isSong && (tag == "RSMP" || tag == ".MMP" || tag == ".APS" || tag == "...C" || tag == "..PR" ||
		tag == "..MT" || tag == ".BPR" || tag == "..TD" || tag == "DTFR") ||
		!isSong && (tag == "...R" || tag == "..RV" || tag == ".PiM" && len(props.PluginSlots) == count)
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

	if tag == "..RV" {
		props.InstrumentRampUp = make([]uint16, count)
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
			if value < song.TempoPrecision {
				props.Timing.Fraction = int(value)
			}

		case ".MMP":
			props.MixLevels.Set(value)
		case ".APS":
			props.SamplePreAmp.Set(value)
		case "..PR":
			props.RestartOrder = value
		case "...C":
			props.Channels = uint16(min(value, math.MaxUint16))
		case "..RV":
			props.InstrumentRampUp[index] = uint16(min(value, math.MaxUint16))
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

	swing := make([]uint32, count)
	for index := range swing {
		swing[index] = binary.LittleEndian.Uint32(data[2+4*index:])
	}

	props.Timing.SetSwing(swing)
	return true
}
