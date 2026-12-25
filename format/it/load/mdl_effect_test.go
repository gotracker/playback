package load

import (
	"bytes"
	"slices"
	"testing"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/period"
)

func TestMDLSimultaneousEffects(t *testing.T) {
	for _, test := range []struct {
		name                          string
		volume, commands, left, right byte
		column                        int
		effect, param                 byte
		offset                        uint16
	}{
		{"vibrato and slide", 255, 0x14, 0, 12, 64, 'K', 0x30, 0},
		{"tone portamento and slide", 0, 0x23, 0, 8, 193, 'D', 2, 0},
		{"tone portamento with volume", 128, 0x23, 0, 8, 32, 'G', 0, 0},
		{"keep vibrato speed", 0, 0x14, 0x42, 8, 87, 'H', 0x42, 0},
		{"move pitch slide", 0, 0x31, 16, 6, 119, 'Q', 6, 0},
		{"second tempo wins", 0, 0x77, 123, 145, -1, 'T', 145, 0},
		{"volume leaves one slot", 100, 0xf7, 140, 4, 25, 'A', 4, 0},
		{"break outranks speed", 80, 0xfd, 0x32, 5, 20, 'C', 32, 0},
		{"panning and tremolo", 0, 0x48, 96, 0x12, 176, 'R', 0x12, 0},
		{"offset and shared tremolo", 0, 0x4e, 0xf0, 0x23, -1, 'O', 0x23, 0},
		{"extended offset", 0, 0x0e, 0xf1, 0x23, -1, 'O', 0x23, 0x123},
		{"extended offset with volume", 64, 0x0e, 0xf1, 0x23, 16, 'O', 0x23, 0x123},
		{"second offset with volume", 128, 0xe0, 0, 0xf2, 32, 'O', 0, 0x200},
	} {
		t.Run(test.name, func(t *testing.T) {
			var cell channel.Data[period.Hertz]
			offset := applyMDLEffects(&cell, test.volume, test.commands, test.left, test.right)
			if cell.What.HasVolPan() != (test.column >= 0) || test.column >= 0 && int(cell.VolPan) != test.column || !cell.What.HasCommand() || byte(cell.Effect)+'@' != test.effect || byte(cell.EffectParameter) != test.param || offset != test.offset {
				t.Fatalf("got %+v, column %d, offset %x",
					cell,
					cell.VolPan,
					offset)
			}
		})
	}
}

func TestMDLTwoColumnPlayback(t *testing.T) {
	input := mdlModernModule()
	track := bytes.Index(input, []byte("TR")) + 10
	copy(input[track:], []byte{0xff, 49, 3, 0, 0x24, 0x42, 12})
	data, err := MDL(bytes.NewReader(input), nil)
	if err != nil {
		t.Fatal(err)
	}

	loaded := data.(*layout.Song[period.Hertz])
	actual := renderMDLDBM(t, loaded, 2)
	row := loaded.Patterns[0][0].(layout.Row[period.Hertz])
	row[0] = channel.Data[period.Hertz]{
		What: itfile.ChannelDataFlagNote | itfile.ChannelDataFlagInstrument | itfile.ChannelDataFlagVolPan | itfile.ChannelDataFlagCommand,
		Note: 48, Instrument: 3, VolPan: 98, Effect: 'H' - '@', EffectParameter: 0x42,
	}
	reference := renderMDLDBM(t, loaded, 2)
	row[0].What &^= itfile.ChannelDataFlagVolPan
	withoutSlide := renderMDLDBM(t, loaded, 2)
	if !slices.Equal(actual, reference) || slices.Equal(actual, withoutSlide) {
		t.Fatal("MDL vibrato plus down-slide did not match the D3 / H42 reference row")
	}
}
