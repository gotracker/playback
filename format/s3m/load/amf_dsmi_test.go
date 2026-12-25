package load

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/instrument"
)

func dsmiFixture(version byte, compact, short bool) []byte {
	var raw []byte
	if compact {
		raw = []byte{'D', 'M', 'F', version}
	} else {
		raw = make([]byte, 36)
		copy(raw, "AMF")
		raw[3] = version
		copy(raw[4:], "Mapped tracks")
	}

	raw = append(raw, 3, 2, 2, 0)
	channels := 4
	if version >= 9 {
		channels = 2
		raw = append(raw, 2, 0xe0, 100)
		raw = append(raw, make([]byte, 14)...)
		if version >= 12 {
			raw = append(raw, make([]byte, 16)...)
		}
	}

	if version >= 13 {
		raw = append(raw, 150, 4)
	}

	for order := range 2 {
		if version == 14 {
			raw = append(raw, byte(3+order), 0)
		}

		raw = append(raw, byte(1+order), 0, byte(2-order), 0)
		raw = append(raw, make([]byte, 2*(channels-2))...)
	}

	for _, number := range []byte{2, 1, 2} {
		raw = append(raw, 1, 'A'+number)
		if !compact {
			raw = append(raw, make([]byte, 44)...)
		}

		raw = append(raw, number, 0, 0, 0, 4, 0)
		if version < 10 {
			raw = append(raw, 0xab, 0x20, 64, 1, 0, 4, 0)
		} else {
			raw = append(raw, 0, 0, 0xab, 0x20, 64, 1, 0)
			if !short {
				raw = append(raw, 0, 0, 4, 0, 0)
				if !compact {
					raw = append(raw, 0)
				}
			}
		}
	}

	raw = append(raw, 2, 0, 1, 0)
	for _, track := range [][]byte{
		{1, 0x80, 0, 1, 67, 48, 2, 0, 0},
		{0, 60, 0xff, 0, 0x80, 1, 0, 0x83, 57, 1, 0x82, 0xfe},
	} {
		count := byte(len(track) / 3)
		if version == 1 {
			count--
		}

		raw = append(raw, count, 0, 1)
		raw = append(raw, track...)
	}

	if compact {
		return append(raw, 192, 32, 32, 64, 64, 32, 0, 0)
	}

	return append(raw, 192, 224, 0, 64, 64, 96, 96, 96)
}

func TestDSMIVersions(t *testing.T) {
	for _, test := range []struct {
		version byte
		compact bool
		short   bool
	}{
		{1, false, false}, {8, false, false}, {9, false, false}, {10, false, false},
		{10, false, true}, {11, false, false}, {12, false, false}, {13, false, false},
		{14, false, false}, {10, true, false}, {14, true, false},
	} {
		name := fmt.Sprintf("v%d/compact=%t/short=%t",
			test.version,
			test.compact,
			test.short)
		t.Run(name, func(t *testing.T) {
			raw := dsmiFixture(test.version, test.compact, test.short)
			loaded, err := DSMI(bytes.NewReader(raw), nil)
			if err != nil {
				t.Fatal(err)
			}

			data := loaded.(*layout.Song)
			channels, speed, bpm, rows := 2, 6, 125, 64
			if test.version < 9 {
				channels = 4
			}

			if test.version >= 13 {
				speed, bpm = 4, 150
			}

			if test.version == 14 {
				rows = 3
			}

			if data.NumChannels != channels || data.InitialTempo != speed || data.InitialBPM != bpm || len(data.Patterns[0]) != rows || len(data.Patterns[1]) != min(rows+1, 64) {
				t.Fatal("incorrect channel count, timing or order lengths")
			}

			if !test.compact && data.Name != "Mapped tracks" || test.compact && data.Name != "" || test.version >= 11 && data.ChannelSettings[1].InitialPanning != panning.Surround {
				t.Fatal("incorrect title or panning")
			}

			first := data.Patterns[0][0].(layout.Row)[0]
			second := data.Patterns[0][1].(layout.Row)
			reused := data.Patterns[1][0].(layout.Row)[1]
			if first.Note != 0x40 || first.Instrument != 2 || first.Volume != 57 || reused.Note != first.Note || reused.Instrument != first.Instrument || reused.Channel() != 1 {
				t.Fatal("incorrect reused track or instrument mapping")
			}

			if second[0].Command != 'D'-'@' || second[0].Info != 2 || second[1].Note != 0x47 || data.Patterns[0][2].(layout.Row)[1].Note != 0xfe {
				t.Fatal("incorrect track map, note, effect or instrument")
			}

			amfPlayRow(t, data, speed)
			for number, want := range [][]float32{{-0.5, -0.25}, {0.5, 0.75, -1, -0.5}, {-0.5, -0.25}} {
				pcm := data.Instruments[number].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
				if pos, wrapped := pcm.SustainLoop.CalcPos(4, 4); !wrapped || pos != 1 {
					t.Fatalf("instrument %d loop", number)
				}

				for _, expected := range want {
					frame, err := pcm.Sample.Read()
					if err != nil || float32(frame.Get(0)) != expected {
						t.Fatalf("instrument %d: got %v, want %v",
							number,
							frame.Get(0),
							expected)
					}
				}
			}
		})
	}
}

func TestDSMIRejects(t *testing.T) {
	for _, short := range []bool{false, true} {
		version10 := dsmiFixture(10, false, short)
		if _, err := DSMI(bytes.NewReader(version10[:len(version10)-1]), nil); err == nil {
			t.Fatalf("accepted truncated v10 PCM, short=%t", short)
		}
	}

	raw := dsmiFixture(14, true, false)
	for _, end := range []int{3, 8, 41, 54, 115, len(raw) - 10, len(raw) - 1} {
		if _, err := DSMI(bytes.NewReader(raw[:end]), nil); err == nil {
			t.Fatalf("accepted compact truncation at %d", end)
		}
	}

	binary.LittleEndian.PutUint16(raw[43:], 0xffff)
	for _, invalid := range [][]byte{raw, []byte("DDMF\x08"), []byte("DMF\x09"), []byte("AMF\x0f"), []byte("ASYLUM Music Format V1.0\x00")} {
		if _, err := DSMI(bytes.NewReader(invalid), nil); err == nil {
			t.Fatal("accepted invalid DSMI version, magic or row count")
		}
	}
}
