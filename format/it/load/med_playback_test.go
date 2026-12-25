package load

import (
	"bytes"
	"math"
	"testing"

	itFeature "github.com/gotracker/playback/format/it/feature"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
)

func medTestBank(data []byte, kind int, payload []byte) []byte {
	data[556+283] = 1
	data[52+6] = 64
	medTestWord(data, 52+2, 8)
	medTestOffset(data, 24, len(data))
	header := make([]byte, 10)
	medTestOffset(header, 0, len(data)+4)
	length := len(payload)
	if kind > 0 && kind&0x20 != 0 {
		length /= 2
	}

	medTestOffset(header, 4, length)
	medTestWord(header, 8, kind)
	data = append(data, header...)
	data = append(data, payload...)
	medTestOffset(data, 4, len(data))
	return data
}

func medTestNotes(version byte) []byte {
	data := medTestSong(nil, version, "Octaves")
	if version >= 2 {
		data = medTestSections(data, 0, []int{0})
	}

	if version == 0 {
		return medTestBlock(data, 0, 0, 1, 3, 13, 0x10, 0, 0, 15, 44, 0, 15, 255)
	}

	return medTestBlock(data, 0, 0, 1, 3, 13, 1, 0, 0, 0, 0, 15, 44, 0x80, 0, 0, 0)
}

func medRender(t *testing.T, data song.Data, ticks int) [][]mixing.StereoFrame {
	t.Helper()
	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	out := sampler.NewSampler(48000, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{}
	audio := make([][]mixing.StereoFrame, ticks)
	for tick := range ticks {
		if err := player.Tick(out); err != nil {
			t.Fatalf("tick %d: %v",
				tick,
				err)
		}

		audio[tick] = append(audio[tick], out.Stereo.Frames...)
	}

	return audio
}

func TestMEDPlayback(t *testing.T) {
	for version := range byte(4) {
		data := medTestBank(medTestNotes(version), 0, bytes.Repeat([]byte{64}, 16))
		loaded, err := MED(bytes.NewBuffer(data), nil)
		if err != nil {
			t.Fatalf("MMD%d: %v",
				version,
				err)
		}

		audio := medRender(t, loaded, 5)
		const pcmStep = 1.0 / 32768
		if len(audio[0]) != 960 || len(audio[2]) != 718 || audio[1][900][0] <= 0 || audio[3][700][0] <= 0 || math.Abs(float64(audio[4][700][0])) >= pcmStep {
			t.Errorf("MMD%d: unexpected tick lengths %d, %d or audio %g, %g, %g",
				version,
				len(audio[0]),
				len(audio[2]),
				audio[1][900][0],
				audio[3][700][0],
				audio[4][700][0])
		}
	}
}

func TestMEDRelativeOffset(t *testing.T) {
	for _, test := range []struct {
		inst, command, param byte
	}{
		{0, 0x29, 1},
		{1, 0x29, 1},
		{0, 0x19, 4},
		{1, 0x19, 4},
	} {
		data := medTestSong(nil, 2, "Relative")
		medTestWord(data, 556, 3)
		data = medTestSections(data, 0, []int{1, 0, 2})
		block := len(data)
		data = medTestBlock(data, 0, 0, 1, 1, 13, test.inst, test.command, test.param)
		info := len(data)
		medTestOffset(data, block+4, info)
		data = append(data, make([]byte, 36)...)
		medTestOffset(data, info+16, len(data))
		data = append(data, make([]byte, 4)...)
		medTestOffset(data, len(data)-4, len(data))
		data = append(data, 2)
		data = medTestBlock(data, 0, 1, 1, 1, 13, 1, 0, 0)
		data = medTestBlock(data, 0, 2, 1, 2, 13, 0, 0, 0, 13, 1, 0, 0)
		pcm := append(bytes.Repeat([]byte{64}, 1024), bytes.Repeat([]byte{192}, 1024)...)
		data = medTestBank(data, 0, pcm)
		medTestWord(data, 52+2, 0)
		loaded, err := MED(bytes.NewReader(data), nil)
		if err != nil {
			t.Fatal(err)
		}

		audio := medRender(t, loaded, 8)
		if audio[1][700][0] <= 0 || audio[3][700][0] >= 0 || audio[5][700][0] >= 0 || audio[7][700][0] <= 0 {
			t.Fatalf("instrument %d command %x: expected start, offset, inherited offset, reset; got %v %v %v %v",
				test.inst,
				test.command,
				audio[1][700],
				audio[3][700],
				audio[5][700],
				audio[7][700])
		}
	}
}

func TestMEDSubsongPlayback(t *testing.T) {
	data := medTestBank(medTestNotes(3), 0, bytes.Repeat([]byte{64}, 16))
	second := len(data)
	data[51] = 1
	medTestOffset(data, 840, second)
	data = medTestSong(data, 3, "Second")
	data = medTestSections(data, second, []int{0})
	data = medTestBlock(data, second, 0, 1, 2, 37, 1, 0, 0, 0, 0, 0, 0)
	settings := second + 556
	medTestWord(data, settings+260, 100)
	data[settings+264], data[settings+265] = 0xa5, 3
	medTestOffset(data, settings+12, len(data))
	data = append(data, 32, 64, 64, 64)
	medTestOffset(data, settings+20, len(data))
	data = append(data, 16, 0, 0, 0)
	medTestOffset(data, 4, len(data))

	first, err := MED(bytes.NewReader(data), nil)
	if err != nil {
		t.Fatal(err)
	}

	selectSong := func(number int) (song.Data, error) {
		return MED(bytes.NewReader(data), []feature.Feature{itFeature.Sequence{Index: number}})
	}

	next, err := selectSong(1)
	if err != nil {
		t.Fatal(err)
	}

	loaded := next.(*layout.Song[period.Hertz])
	if loaded.Name != "Second" || loaded.InitialTempo != 3 || loaded.Timing.RowsPerBeat != 6 || loaded.InitialBPM != 150 || loaded.ChannelSettings[0].ChannelVolume != 64 {
		t.Fatal("incorrect second song settings")
	}

	left, right := medRender(t, first, 2)[1], medRender(t, next, 2)[1]
	if len(left) != 960 || len(right) != 800 || left[700][0] <= 0 || right[700][1] <= 0 || left[700][0] != 2*right[700][1] || right[700][0] > right[700][1]/100 {
		t.Fatalf("unexpected shared sample routing and timing: %d %v; %d %v",
			len(left),
			left[700],
			len(right),
			right[700])
	}

	for _, invalid := range []int{-1, 2} {
		if _, err := selectSong(invalid); err == nil {
			t.Errorf("accepted absent subsong %d", invalid)
		}
	}
}

func TestMEDSequenceJump(t *testing.T) {
	data := medTestSong(nil, 2, "Jump")
	medTestWord(data, 556, 2)
	sequence := len(data) + 6
	data = medTestSections(data, 0, []int{0, 1, 1, 0, 1})
	medTestOffset(data, sequence+32, len(data))
	data = append(data, 0, 1, 2, 2, 0, 3, 255, 255)
	data = medTestBlock(data, 0, 0, 1, 1, 13, 1, 0, 0)
	data = medTestBlock(data, 0, 1, 1, 1, 0x80, 0, 0, 0)
	data = medTestBank(data, 0, bytes.Repeat([]byte{64}, 16))
	loaded, err := MED(bytes.NewReader(data), nil)
	if err != nil {
		t.Fatal(err)
	}

	audio := medRender(t, loaded, 5)
	if audio[3][900][0] <= 0 || math.Abs(float64(audio[4][900][0])) >= 1.0/32768 {
		t.Fatal("order jump did not skip the first cut or changed the reused pattern")
	}
}
