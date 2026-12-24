package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"unicode/utf8"

	"github.com/gotracker/playback/format/it/layout"
	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/period"
	"golang.org/x/text/encoding/charmap"
)

const mptMiddleC = 60

func mptTuningName(raw []byte, useUTF8 bool, saved uint32) (string, error) {
	if useUTF8 {
		if !utf8.Valid(raw) {
			return "", errors.New("MPTM: invalid UTF-8 tuning name")
		}

		return string(raw), nil
	}

	charset := charmap.CodePage437
	if saved != 0 {
		charset = charmap.Windows1252
	}

	return charset.NewDecoder().String(string(raw))
}

func readMPTTunings[TPeriod period.Period](source *layout.Song[TPeriod], fields mptFields, saved uint32) error {
	rootUTF8 := fields.number("UTF8Tuning", 1, 0)
	if rootUTF8 < 0 {
		return errors.New("MPTM: invalid tuning encoding flag")
	}

	collection := make(map[string]*[120]float64)
	if raw := fields.value("0"); raw != nil {
		tunings, err := readMPTFields(raw, "TC")
		if err != nil {
			return err
		}

		collectionUTF8 := tunings.number("UTF8", 1, 0)
		if collectionUTF8 < 0 {
			return errors.New("MPTM: invalid collection encoding flag")
		}

		for _, entry := range tunings["2"] {
			items, err := readMPTFields(entry, "CTB244RTI")
			if err != nil {
				return err
			}

			text := bytes.NewBuffer(items.value("0"))
			if length := mptAdaptive(text, 2); length <= 0 || length != text.Len() {
				return errors.New("MPTM: invalid tuning name")
			}

			itemUTF8 := items.number("UTF8", 1, 0)
			if itemUTF8 < 0 {
				return errors.New("MPTM: invalid tuning name encoding flag")
			}

			name, err := mptTuningName(text.Bytes(), rootUTF8 != 0 || collectionUTF8 != 0 || itemUTF8 != 0, saved)
			if err != nil {
				return err
			}

			if collection[name] != nil {
				return fmt.Errorf("MPTM: duplicate tuning %q", name)
			}

			collection[name], err = mptRatios(items)
			if err != nil {
				return fmt.Errorf("MPTM tuning %q: %w", name, err)
			}
		}
	}

	assignments := fields.value("1")
	if assignments == nil {
		return nil
	}

	const maxTuningNames = 500
	instruments := len(source.InstrumentNoteMap)
	input := bytes.NewBuffer(assignments)
	var count uint16
	if err := binary.Read(input, binary.LittleEndian, &count); err != nil || count == 0 || count > maxTuningNames {
		return errors.New("MPTM: missing or invalid instrument tuning map")
	}

	byID := make(map[uint16]string, count)
	for range count {
		length, err := input.ReadByte()
		if err != nil || length == 0 || input.Len() < int(length)+2 {
			return errors.New("MPTM: incomplete tuning reference")
		}

		name, err := mptTuningName(input.Next(int(length)), rootUTF8 != 0, saved)
		if err != nil {
			return err
		}

		id := binary.LittleEndian.Uint16(input.Next(2))
		if _, exists := byID[id]; exists {
			return fmt.Errorf("MPTM: duplicate tuning ID %d", id)
		}

		byID[id] = name
	}

	if input.Len() != 2*instruments {
		return errors.New("MPTM: incomplete instrument tuning assignments")
	}

	for number := range instruments {
		id := binary.LittleEndian.Uint16(input.Next(2))
		name, ok := byID[id]
		if !ok {
			return fmt.Errorf("MPTM: unassigned tuning ID %d", id)
		}

		if name == "->MPT_ORIGINAL_IT<-" {
			continue
		}

		ratios := collection[name]
		if ratios == nil {
			if name != "12TET" && name != "12TET [[fs15 1.17.02.49]]" {
				return fmt.Errorf("MPTM: unresolved tuning %q", name)
			}

			ratios = new([120]float64)
			for key := range ratios {
				ratios[key] = math.Exp2(float64(key-mptMiddleC) / 12)
			}

			collection[name] = ratios
		}

		data, ok := any(source).(*layout.Song[period.Hertz])
		if !ok {
			return errors.New("MPTM: tunings require frequency-based playback")
		}

		if data.TunedPeriods == nil {
			data.TunedPeriods = make(map[uint8]*[120]period.Hertz)
			data.TuningRatios = make(map[uint8]*[120]float64)
		}

		instrumentID := uint8(number + 1)
		table := new([120]period.Hertz)
		for key, mapping := range data.InstrumentNoteMap[instrumentID] {
			if mapping == 0 {
				continue
			}

			sample, remap := mapping.Split()
			if sample < 0 || sample >= len(data.Instruments) || int(remap) >= len(ratios) {
				return fmt.Errorf("MPTM: invalid tuning key %d for instrument %d", key, instrumentID)
			}

			mapped := data.Instruments[sample]
			if mapped.Static.AutoVibrato.Enabled {
				return fmt.Errorf("MPTM: tuned vibrato is unsupported for instrument %d key %d", instrumentID, key)
			}

			if pcm, ok := mapped.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning]); ok && !pcm.PitchFiltMode && pcm.PitchFiltEnv.Enabled && len(pcm.PitchFiltEnv.Values) != 0 {
				return fmt.Errorf("MPTM: tuned pitch envelope is unsupported for instrument %d", instrumentID)
			}

			hz := math.Round(float64(mapped.SampleRate) * ratios[remap])
			if hz < 1 || hz > math.MaxInt32 {
				return fmt.Errorf("MPTM: unsupported frequency for instrument %d key %d", instrumentID, key)
			}

			table[key] = period.Hertz(hz)
		}

		data.TunedPeriods[instrumentID] = table
		data.TuningRatios[instrumentID] = ratios
	}

	return nil
}

func mptRatios(fields mptFields) (*[120]float64, error) {
	const (
		general        = 0
		groupGeometric = 1
		geometric      = 3
	)
	typeID := fields.number("2", 2, -1)
	minimum := fields.number("RTI1", 2, -1)
	if minimum < 0 || typeID != general && typeID != groupGeometric && typeID != geometric {
		return nil, errors.New("unsupported tuning type or missing note range")
	}

	minimum = int(int16(minimum))
	var ratios []float32
	if typeID != geometric {
		input := bytes.NewBuffer(fields.value("RTI0"))
		count := mptAdaptive(input, 2)
		if count < 1 || count > 256 || input.Len() != count*4 {
			return nil, errors.New("invalid ratio table")
		}

		ratios = make([]float32, count)
		if err := binary.Read(input, binary.LittleEndian, ratios); err != nil {
			return nil, err
		}

		for _, ratio := range ratios {
			if !(ratio > 0) || math.IsInf(float64(ratio), 0) {
				return nil, errors.New("invalid tuning ratio")
			}
		}
	}

	length := len(ratios)
	group := fields.number("RTI2", 2, 0)
	var factor float64
	if typeID != general {
		length = fields.number("RTI4", 2, -1)
		encoded := fields.value("RTI3")
		if length < 1 || length < len(ratios) || len(encoded) != 4 || typeID == geometric && (group < 1 || group > math.MaxInt16) {
			return nil, errors.New("invalid tuning group")
		}

		factor = float64(math.Float32frombits(binary.LittleEndian.Uint32(encoded)))
		if !(factor > 0) || math.IsInf(factor, 0) {
			return nil, errors.New("invalid tuning group ratio")
		}
	}

	table := new([120]float64)
	for key := range table {
		note := key - mptMiddleC
		index := note - minimum
		switch {
		case index < 0 || index >= length:
			table[key] = 1
		case typeID == geometric:
			table[key] = math.Pow(factor, float64(note)/float64(group))
		case typeID == groupGeometric:
			table[key] = float64(ratios[index%len(ratios)]) * math.Pow(factor, float64(index/len(ratios)))
		default:
			table[key] = float64(ratios[index])
		}
	}

	return table, nil
}
