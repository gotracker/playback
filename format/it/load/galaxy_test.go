package load

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/period"
)

func galaxyTestPattern(index byte, data ...byte) []byte {
	chunk := binary.LittleEndian.AppendUint32([]byte{index}, uint32(len(data)))
	return append(chunk, data...)
}

func galaxyTestChunk(id string, data []byte, padded bool) []byte {
	chunk := binary.LittleEndian.AppendUint32([]byte(id), uint32(len(data)))
	chunk = append(chunk, data...)
	if padded && len(data)%2 != 0 {
		chunk = append(chunk, 0)
	}

	return chunk
}

func galaxyTestRIFF(form string, chunks ...[]byte) []byte {
	body := append([]byte(form), bytes.Join(chunks, nil)...)
	return galaxyTestChunk("RIFF", body, false)
}

func galaxyTestMain(isAM bool) []byte {
	main := make([]byte, 75)
	copy(main, "Galaxy title longer than the IT name field")
	main[65], main[66], main[67], main[72] = 2, 3, 125, 128
	main[73], main[74] = 32, 160
	if isAM {
		main[73] = 64
		return galaxyTestChunk("INIT", main, true)
	}

	return galaxyTestChunk("MAIN", main, false)
}

func TestGalaxyRIFF(t *testing.T) {
	for _, form := range []string{"AM  ", "AMFF"} {
		isAM := form == "AM  "
		main := galaxyTestMain(isAM)
		orders := galaxyTestChunk("ORDR", []byte{2, 2, 0xfe, 0xff}, isAM)
		pattern := galaxyTestChunk("PATT", galaxyTestPattern(2, 0, 0), isAM)
		control := galaxyTestRIFF(form, pattern, galaxyTestChunk("JUNK", []byte{5}, isAM), main, orders)
		data, err := Galaxy(bytes.NewBuffer(control), nil)
		if err != nil {
			t.Fatal(err)
		}

		loaded := data.(*layout.Song[period.Hertz])
		if loaded.Name != "Galaxy title longer than the IT name field" || loaded.InitialTempo != 3 || loaded.InitialBPM != 125 || loaded.GlobalVolume != 128 || loaded.GetNumChannels() != 2 {
			t.Fatalf("incorrect header for %q", form)
		}

		if len(loaded.Patterns) != 3 || len(loaded.Patterns[0]) != 64 || len(loaded.Patterns[2]) != 1 || loaded.OrderList[0] != 2 || !loaded.ChannelSettings[1].Muted || loaded.ChannelSettings[0].InitialPanning != 128 {
			t.Fatalf("incorrect patterns, orders or channel settings for %q", form)
		}

		invalid := map[string][]byte{
			"WAVE":          galaxyTestRIFF("WAVE", main, orders, pattern),
			"DSM":           galaxyTestRIFF("DSMF", main, orders, pattern),
			"wrong header":  galaxyTestRIFF(form, galaxyTestMain(!isAM), orders, pattern),
			"duplicate":     galaxyTestRIFF(form, main, orders, pattern, pattern),
			"short orders":  galaxyTestRIFF(form, main, galaxyTestChunk("ORDR", []byte{1, 2}, isAM), pattern),
			"missing index": galaxyTestRIFF(form, main, galaxyTestChunk("ORDR", []byte{0, 3}, isAM), pattern),
			"bad padding":   galaxyTestRIFF(form, main, orders, pattern, galaxyTestChunk("JUNK", []byte{5}, !isAM)),
			"short header":  control[:11],
			"short stream":  control[:len(control)-1],
			"trailing byte": append(bytes.Clone(control), 0),
		}
		for name, offset := range map[string]int{"RIFF": 0, "outer size": 4, "chunk size": 16, "pattern size": 21} {
			invalid[name] = bytes.Clone(control)
			invalid[name][offset] ^= 0xff
		}

		signature := j2bAMFFSignature
		if isAM {
			signature = j2bAMSignature
		}

		for name, raw := range invalid {
			if _, err := Galaxy(bytes.NewReader(raw), nil); err == nil {
				t.Errorf("accepted %s in %q",
					name,
					form)
			}

			if _, err := J2B(bytes.NewReader(galaxyPack(t, raw, signature)), nil); err == nil {
				t.Errorf("accepted wrapped %s in %q",
					name,
					form)
			}
		}
	}
}

func TestGalaxyPattern(t *testing.T) {
	for _, isAM := range []bool{false, true} {
		volume := byte(32)
		if isAM {
			volume = 64
		}

		chunk := galaxyTestPattern(2, 2,
			0xe1, 3, 15, 5, 61, volume, 0,
			0x40, 0, 0x80, 0x81, 0x42, 13, 0,
			0x41, 0, 0x81, 0x80, 0x23, 25, 0)
		pattern, err := galaxyPattern(chunk, 2, isAM)
		if err != nil {
			t.Fatal(err)
		}

		first := pattern[0].(layout.Row[period.Hertz])[1]
		if !first.HasNote() || first.Note != 60 || first.Instrument != 5 || first.VolPan != 32 || first.Effect.ToRune() != 'A' || first.EffectParameter != 3 {
			t.Errorf("unexpected first event: %v", first)
		}

		second := pattern[1].(layout.Row[period.Hertz])
		if !second[0].Note.IsNoteOff() || second[0].HasInstrument() || second[1].Effect.ToRune() != 'C' || second[1].EffectParameter != 42 {
			t.Errorf("unexpected release or break: %v", second)
		}

		last := pattern[2].(layout.Row[period.Hertz])
		if !last[1].Note.IsNoteFade() || last[0].Effect.ToRune() != 'E' || last[0].EffectParameter != 0xe3 {
			t.Errorf("unexpected fade or slide: %v", last)
		}
	}

	for _, data := range [][]byte{nil, {0}, {0, 0x80, 4}, {0, 0x40, 1}, {0, 0x20}, {0, 0x41, 1, 61, 0}, {0, 0, 0}} {
		if _, err := galaxyPattern(galaxyTestPattern(0, data...), 1, false); err == nil {
			t.Errorf("accepted invalid pattern %x", data)
		}
	}
}
