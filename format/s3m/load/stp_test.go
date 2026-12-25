package load

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
)

func stpFixture(version, command, param byte, sections bool) []byte {
	word, long := binary.BigEndian.AppendUint16, binary.BigEndian.AppendUint32
	raw := make([]byte, 204)
	copy(raw, "STP3")
	raw[5], raw[6], raw[7] = version, 3, 1
	copy(raw[8:], []byte{1, 0, 1})
	raw[137], raw[149], raw[201], raw[203] = 3, 50, 1, 82
	binary.BigEndian.PutUint16(raw[140:], 3546)
	raw = word(raw, 3)
	header := make([]byte, 82)
	copy(header, "dir/x")
	copy(header[32:], "slice")
	if version == 2 {
		header = make([]byte, 14+20)
		copy(header, "dir/x\x00\x01slice\x00")
		raw = long(raw, uint32(len(header)+2))
	}

	info := header[len(header)-20:]
	info[3], info[4], info[13], info[18] = 64, 48, 32, 8
	raw = append(raw, header...)
	if version == 0 {
		raw = word(raw, 2)
	} else if sections {
		raw = word(raw, 2)
		for _, value := range []uint32{48, 16, 0, 16} {
			raw = long(raw, value)
		}
	} else {
		raw = word(raw, 0)
	}

	for id := range 2 {
		width, rows := 4, 1
		if version != 0 {
			if id == 0 {
				width, rows = 6, 2
			}

			raw = word(raw, uint16(id))
			raw = word(raw, uint16(rows))
			raw = word(raw, uint16(width))
		}

		events := make([]byte, width*rows*4)
		if id == 1 {
			copy(events, []byte{3, 36, command, param})
		} else {
			copy(events[len(events)-4:], []byte{3, 48, 0x0f, 0x42})
		}

		raw = append(raw, events...)
	}

	if version != 0 {
		raw = append(raw, 255, 255, 0, 3, 0, 0, 0, 0, 0, 3, 7, 8, 9, 255, 255)
		raw = append(raw, make([]byte, 34)...)
	}

	raw = append(raw, bytes.Repeat([]byte{64}, 16)...)
	return append(raw, bytes.Repeat([]byte{192}, 48)...)
}

func stpLoad(t *testing.T, raw []byte) *layout.Song {
	t.Helper()
	loaded, err := STP(bytes.NewBuffer(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	return loaded.(*layout.Song)
}

func TestSTPVersions(t *testing.T) {
	for version := range byte(3) {
		data := stpLoad(t, stpFixture(version, 0, 0, false))
		width, rows := 6, 2
		if version == 0 {
			width, rows = 4, 1
		}

		if !slices.Equal(data.OrderList, []index.Pattern{1, 0, 1}) || data.NumChannels != width || len(data.Patterns[0]) != rows || data.InitialBPM != 125 || data.InitialTempo != 3 {
			t.Fatalf("incorrect v%d sequence or timing", version)
		}

		last := data.Patterns[0][rows-1].(*stpRow).Row[width-1]
		first := data.Patterns[1][0].(*stpRow).Row[0]
		if first.Note != 0x40 || first.Instrument != 3 || last.Note != 0x50 || last.Command != 'A'-'@' || last.Info != 4 || first.HasCommand() {
			t.Fatalf("incorrect v%d pattern events or fractional timing", version)
		}

		inst := data.Instruments[2]
		pcm := inst.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		if inst.Static.Name != "slice" || inst.Static.Filename != "dir/x" || inst.Static.Volume != 48 || int(inst.SampleRate) != [3]int{8363, 8363, 8608}[version] || pcm.Sample.Length() != 64 {
			t.Fatalf("wrong v%d sample: %+v rate %v",
				version,
				inst.Static,
				inst.SampleRate)
		}

		if pos, wrapped := pcm.SustainLoop.CalcPos(32, 64); !wrapped || pos != 0 {
			t.Fatalf("v%d normal loop was not retained", version)
		}

		dsmRender(t, data, 5)
	}
}

func TestSTPOrderTiming(t *testing.T) {
	for _, test := range []struct {
		command, param, initial byte
		ticks                   [][]int
	}{
		{0, 0, 0, [][]int{{3}, {3, 4}, {5}}},
		{0, 0, 1, [][]int{{4}, {4, 4}, {5}}},
		{0x14, 2, 0, [][]int{{3}, {3}, {3}}},
		{0x12, 0, 0, [][]int{{3}, {3}, {3}}},
	} {
		raw := stpFixture(1, 0, 0, false)
		raw[6], raw[11] = 4, 0
		raw[139] = test.initial
		const firstEvent = 204 + 2 + 82 + 2 + 6
		raw[firstEvent+2], raw[firstEvent+3] = test.command, test.param
		data := stpLoad(t, raw)
		for range 2 {
			player := etxPlayer(t, data)
			for order, rows := range test.ticks {
				for number, ticks := range rows {
					for tick := range ticks {
						if err := player.Advance(); err != nil {
							t.Fatal(err)
						}

						pos := player.GetPosition()
						if int(pos.Order) != order || int(pos.Row) != number || pos.Tick != tick {
							t.Fatalf("command %02x initial %d: got %+v, want %d:%d:%d",
								test.command,
								test.initial,
								pos,
								order,
								number,
								tick)
						}
					}
				}
			}

			if err := player.Advance(); err != nil {
				t.Fatal(err)
			}

			if pos := player.GetPosition(); pos.Order != 3 || pos.Row != 0 || pos.Tick != 0 {
				t.Fatalf("command %02x: unexpected end of second visit: %+v", test.command, pos)
			}
		}
	}
}

func TestSTPCues(t *testing.T) {
	for _, command := range []byte{0x16, 0x17, 0x18, 0x19} {
		data := stpLoad(t, stpFixture(1, command, 2, true))
		control := stpFixture(1, 0, 0, false)
		info := control[206+62:]
		length := 16
		if command == 0x16 {
			length = 32
		}

		info[3], info[13] = byte(length), byte(length)
		if command >= 0x18 {
			info[13] = 0
		}

		control = control[:len(control)-64+length]
		want := dsmRender(t, stpLoad(t, control), 2)
		got := dsmRender(t, data, 2)
		if !slices.Equal(got, want) {
			t.Errorf("command %02x02 did not play the expected PCM section", command)
		}
	}
}

func TestSTPRejectsMalformed(t *testing.T) {
	for version := range byte(3) {
		raw := stpFixture(version, 0x17, 1, true)
		for _, end := range []int{203, 205, 217, len(raw) - 65, len(raw) - 1} {
			if _, err := STP(bytes.NewReader(raw[:end]), nil); err == nil {
				t.Errorf("accepted v%d truncated at %d",
					version,
					end)
			}
		}

		for _, offset := range []int{0, 5, 6, 8, 149, 200, 204, 206} {
			bad := bytes.Clone(raw)
			bad[offset] = 255
			if offset == 206 && version < 2 {
				bad[203] = 81
			}

			if _, err := STP(bytes.NewReader(bad), nil); err == nil {
				t.Errorf("accepted v%d bad header field at %d",
					version,
					offset)
			}
		}
	}

	for _, offset := range []int{244, 246, 250, 262, 264, 266} {
		bad := stpFixture(2, 0x17, 1, true)
		bad[offset] = 255
		if _, err := STP(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("accepted malformed loop or pattern at %d", offset)
		}
	}
}
