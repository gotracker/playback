package load

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	s3mSettings "github.com/gotracker/playback/format/s3m/settings"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/loop"
)

func dsmRender(t *testing.T, data song.Data, ticks int) []mixing.StereoFrame {
	t.Helper()
	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(data, user)
	if err != nil && err.Error() == "could not identify machine type from song parameters" {
		machine.RegisterMachine(s3mSettings.GetMachineSettings(false))
		player, err = machine.NewMachine(data, user)
	}

	if err != nil {
		t.Fatal(err)
	}

	out := sampler.NewSampler(24000, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{}
	var frames []mixing.StereoFrame
	for range ticks {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		frames = append(frames, out.Stereo.Frames...)
	}

	if !slices.ContainsFunc(frames, func(frame mixing.StereoFrame) bool { return frame != (mixing.StereoFrame{}) }) {
		t.Fatal("silent playback")
	}

	return frames
}

func dsmTestChunk(tag string, payload []byte) []byte {
	raw := binary.LittleEndian.AppendUint32([]byte(tag), uint32(len(payload)))
	return append(raw, payload...)
}

func dsikFixture(padded bool) []byte {
	header := make([]byte, 192)
	copy(header, "RIFF control")
	header[34], header[36], header[38], header[40], header[42] = 1, 2, 1, 2, 2
	copy(header[44:], []byte{64, 64, 6, 125, 0, 128})
	header[64] = 1
	sample := make([]byte, 64)
	copy(sample, "TONE.RAW")
	sample[13], sample[15], sample[16], sample[20], sample[24] = 1, 54, 9, 1, 9
	binary.LittleEndian.PutUint32(sample[32:], 8363)
	copy(sample[36:], "tone")
	sample = append(sample, 160, 192, 192, 192, 192, 64, 64, 64, 64)
	raw := append([]byte("DSMF"), dsmTestChunk("SONG", header)...)
	raw = append(raw, dsmTestChunk("JUNK", []byte{1, 2, 3})...)
	if padded {
		raw = append(raw, 0)
	}

	raw = append(raw, dsmTestChunk("INST", sample)...)
	if padded {
		raw = append(raw, 0)
	}

	raw = append(raw, dsmTestChunk("PATT", []byte{0, 0, 0x10, 8, 0xa4, 0})...)
	events := []byte{0, 0, 0xf1, 49, 1, 48, 15, 3, 0, 0x11, 14, 0x23, 0x10, 15, 144, 0}
	raw = append(raw, dsmTestChunk("PATT", events)...)
	return dsmTestChunk("RIFF", raw)
}

func TestDSIK(t *testing.T) {
	raw := dsikFixture(true)
	loaded, err := DSIK(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	if data.Name != "RIFF control" || data.NumChannels != 2 || data.RestartOrder != 1 || !slices.Equal(data.OrderList, []index.Pattern{1, 0}) || len(data.Patterns) != 2 || len(data.Patterns[1]) != 64 || data.InitialTempo != 6 || data.InitialBPM != 125 {
		t.Fatal("incorrect DSIK song header or pattern count")
	}

	if data.ChannelSettings[0].InitialPanning != panning.FromMOD(0) || data.ChannelSettings[1].InitialPanning != panning.FromMOD(255) {
		t.Fatal("incorrect DSIK pan positions")
	}

	first := data.Patterns[1][0].(layout.Row)[1]
	next := data.Patterns[1][1].(layout.Row)
	pan := data.Patterns[0][0].(layout.Row)[0]
	if first.Note != 0x40 || first.Instrument != 1 || first.Volume != 48 || first.Command != 'A'-'@' || first.Info != 3 || next[0].Command != 'T'-'@' || next[0].Info != 144 || next[1].Command != 'E'-'@' || next[1].Info != 0xf3 || pan.Command != 'X'-'@' || pan.Info != 0xa4 {
		t.Fatal("incorrect packed DSIK event or effect translation")
	}

	inst := data.Instruments[0]
	pcm := inst.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
	repeat, ok := pcm.SustainLoop.(*loop.Normal)
	if !ok || repeat.Begin != 1 || repeat.End != 9 || pcm.Sample.Length() != 9 || inst.SampleRate != 8363 || inst.Static.Name != "tone" || inst.Static.Volume != 54 {
		t.Fatal("incorrect instrument after odd-sized chunk")
	}

	want := dsmRender(t, data, 5)
	for _, control := range [][]byte{dsikFixture(false), append([]byte("DSMF"), raw...)} {
		other, err := DSIK(bytes.NewReader(control), nil)
		if err != nil {
			t.Fatal(err)
		}

		if !slices.Equal(dsmRender(t, other, 5), want) {
			t.Fatal("DSIK container changed playback")
		}
	}

	for _, offset := range []int{0, 8, 12, 16, 20 + 36, 20 + 42} {
		bad := slices.Clone(raw)
		bad[offset] = 0xff
		if _, err := DSIK(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("accepted invalid DSIK field at %d", offset)
		}
	}

	if _, err := DSIK(bytes.NewReader(raw[:len(raw)-1]), nil); err == nil {
		t.Fatal("accepted truncated RIFF")
	}

	if _, err := dsikPattern([]byte{0xf0, 1, 2, 3, 4}, 1); err == nil {
		t.Fatal("accepted truncated effect")
	}
}

func dynamicFixture() []byte {
	const (
		bank     = 64 + 2 + 2 + 4*8
		patterns = bank + 2*32
	)
	raw := make([]byte, patterns+2*64*2*4)
	copy(raw, "DSm\x1a\x20Dynamic control     ")
	copy(raw[45:], []byte{2, 2, 2, 0, 100})
	copy(raw[64:], []byte{0, 15, 1, 0})
	copy(raw[68:], "track 00track 01track 10track 11")
	copy(raw[bank:], "tone")
	copy(raw[bank+22:], []byte{8, 9, 0, 0, 48, 1, 0, 8})
	copy(raw[bank+32+22:], []byte{16, 3, 0, 0, 60})
	copy(raw[patterns:], []byte{0, 0, 0x23, 5, 0, 0, 8, 7})
	copy(raw[patterns+512+4:], []byte{1, 50, 15, 3, 0, 0, 15, 144, 0, 0, 8, 0x43})
	raw = append(raw, 32, 64, 64, 64, 64, 192, 192, 192, 192)
	return append(raw, 0, 192, 0, 32, 0, 64)
}

func TestDynamicStudio(t *testing.T) {
	raw, control := dynamicFixture(), dsikFixture(true)
	if _, err := DSIK(bytes.NewReader(raw), nil); err == nil {
		t.Fatal("DSIK accepted Dynamic Studio")
	}

	if _, err := DynamicStudio(bytes.NewReader(control), nil); err == nil {
		t.Fatal("Dynamic Studio accepted RIFF DSM")
	}

	loaded, err := DynamicStudio(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	if data.Name != "Dynamic control" || data.NumChannels != 2 || len(data.Patterns) != 2 || !slices.Equal(data.OrderList, []index.Pattern{1, 0}) || len(data.Instruments) != 2 || data.GlobalVolume != 64 {
		t.Fatal("incorrect Dynamic Studio header, order or track layout")
	}

	first := data.Patterns[0][0].(layout.Row)
	note := data.Patterns[1][0].(layout.Row)[1]
	if first[0].Command != 'O'-'@' || first[0].Info != 5 || first[0].Volume != 16 || first[1].Command != 'S'-'@' || first[1].Info != 0x87 || note.Note != 0x40 || note.Instrument != 1 {
		t.Fatal("incorrect Dynamic Studio effects or cell ordering")
	}

	pcm := data.Instruments[1].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
	frame, err := pcm.Sample.Read()
	if err != nil || pcm.Sample.Length() != 3 || frame.Get(0) != -0.5 {
		t.Fatal("incorrect signed 16-bit sample after signed 8-bit sample")
	}

	dsik, err := DSIK(bytes.NewReader(control), nil)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(dsmRender(t, data, 5), dsmRender(t, dsik, 5)) {
		t.Fatal("Dynamic Studio playback differs from DSIK control")
	}

	for _, end := range []int{63, 67, 99, 163, len(raw) - 16, len(raw) - 1} {
		if _, err := DynamicStudio(bytes.NewReader(raw[:end]), nil); err == nil {
			t.Errorf("accepted Dynamic Studio truncation at %d", end)
		}
	}

	raw[4] = 0x21
	if _, err := DynamicStudio(bytes.NewReader(raw), nil); err == nil {
		t.Fatal("accepted unknown Dynamic Studio version")
	}
}

func TestDSIKPCM(t *testing.T) {
	for _, test := range []struct {
		flags uint16
		input []byte
		want  []byte
	}{
		{0, []byte{0, 128, 255}, []byte{128, 0, 127}},
		{dsmSigned, []byte{0, 128, 255}, []byte{0, 128, 255}},
		{dsmDelta, []byte{127, 1, 255}, []byte{127, 128, 127}},
		{dsmWide, []byte{1, 0, 2, 128, 3, 255}, []byte{1, 128, 2, 0, 3, 127}},
		{dsmWide | dsmDelta, []byte{255, 0, 1, 0, 255, 255}, []byte{255, 0, 0, 1, 255, 0}},
	} {
		sample, err := dsmPCM(test.input, nil, 3, 0, 0, 8363, 64, test.flags)
		if err != nil || !bytes.Equal(sample.Sample, test.want) {
			t.Fatalf("flags %02x: got %v, %v, want %v",
				test.flags,
				sample.Sample,
				err,
				test.want)
		}
	}

	if _, err := dsmPCM(nil, nil, ^uint32(0), 0, 0, 0, 0, dsmWide); err == nil {
		t.Fatal("accepted oversized sample")
	}
}
