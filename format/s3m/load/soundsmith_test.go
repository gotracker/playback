package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"math"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	s3mSettings "github.com/gotracker/playback/format/s3m/settings"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
)

func ssTestDOC() []byte {
	bank := make([]byte, 65538+92)
	bank[0] = 1
	pair := bank[65538+32:]
	pair[1], pair[2], pair[7] = 2, 1, 3
	for pos := range 480 {
		bank[2+512+pos] = []byte{192, 192, 192, 192, 64, 64, 64, 64}[pos%8]
	}

	return bank
}

func ssTestASIF() []byte {
	form := []byte("FORM\x00\x00\x00\x00ASIF")
	chunk := func(name string, data []byte) {
		form = append(form, name...)
		form = binary.BigEndian.AppendUint32(form, uint32(len(data)))
		form = append(form, data...)
		if len(data)%2 != 0 {
			form = append(form, 0)
		}
	}

	inst := make([]byte, 47)
	inst[33], inst[34], inst[38] = 1, 1, 2
	chunk("INST", inst)
	wave := make([]byte, 18)
	wave[0], wave[1] = 1, 'A'
	wave[2], wave[4] = 8, 1
	chunk("WAVE", append(wave, 128, 0, 255, 128, 64, 64, 0, 0))
	binary.BigEndian.PutUint32(form[4:], uint32(len(form)-8))
	return form
}

func TestSoundSmithBanks(t *testing.T) {
	bank := ssTestDOC()
	waves, err := soundSmithDOC(bank)
	if err != nil || len(waves) != 1 || len(waves[0].pcm) != 480 || waves[0].start != 256 || !waves[0].loop {
		t.Fatalf("DOC RAM wave range or loop: %v", err)
	}

	bank[65538+33] = 255
	if _, err := soundSmithDOC(bank); err == nil {
		t.Fatal("accepted wave extending past DOC RAM")
	}

	raw := ssTestASIF()
	wave, err := soundSmithASIF(raw)
	if err != nil || wave.loop || !bytes.Equal(wave.pcm, []byte{128, 0, 255, 128, 64, 64}) {
		t.Fatalf("ASIF one-shot: %+v, %v", wave, err)
	}

	for end := range len(raw) {
		if _, err := soundSmithASIF(raw[:end]); err == nil {
			t.Fatalf("accepted ASIF truncated at %d", end)
		}
	}
}

func ssFixture(signature string, stride int) []byte {
	raw := make([]byte, 600+3*stride)
	copy(raw, signature)
	binary.LittleEndian.PutUint16(raw[6:], uint16(stride))
	raw[8], raw[20], raw[44], raw[45] = 4, 5, 255, 42
	copy(raw[21:], "Lead ")
	raw[470], raw[471], raw[473] = 2, 0xff, 1
	notes, events, params := raw[600:], raw[600+stride:], raw[600+2*stride:]
	notes[0], events[0], params[0] = 36, 0x1f, 2
	notes[14], events[14], params[14] = 48, 0x13, 127
	notes[28], notes[42] = 128, 129
	events[13], params[13] = 5, 251
	events[27], params[27] = 6, 9
	notes[896], events[896], params[896] = 24, 0x10, 0x47
	return raw
}

func TestSoundSmithPlayback(t *testing.T) {
	for _, test := range []struct {
		magic, format string
		stride        int
	}{
		{"SONGOK", "ss", 1792}, {"IAN9OK", "mtp", 1792}, {"IAN92a", "mtp", 0x8000},
	} {
		t.Run(test.magic, func(t *testing.T) {
			raw := ssFixture(test.magic, test.stride)
			if SoundSmithFormat(raw) != test.format {
				t.Fatal("incorrect signature classification")
			}

			var calls []string
			resolver := feature.ResourceResolver{ModuleName: `C:\music\renamed.ss`, Open: func(name string) (io.ReadCloser, error) {
				calls = append(calls, name)
				if name != "renamed.D" {
					return nil, fs.ErrNotExist
				}

				return io.NopCloser(bytes.NewReader(ssTestDOC())), nil
			}}

			loaded, err := SoundSmith(bytes.NewReader(raw), []feature.Feature{resolver})
			if err != nil {
				t.Fatal(err)
			}

			data := loaded.(*layout.Song)
			if !slices.Equal(calls, []string{"renamed.ss.D", "renamed.D"}) || data.NumChannels != 14 || data.InitialBPM != 125 || data.InitialTempo != 4 || len(data.Patterns) != test.stride/896 || len(data.OrderList) != 2 || data.ChannelSettings[0].InitialPanning != panning.FromMOD(128) {
				t.Fatalf("invalid SoundSmith defaults or resolver names: %v", calls)
			}

			first, next := data.Patterns[0][0].(layout.Row), data.Patterns[0][1].(layout.Row)
			last := data.Patterns[1][0].(layout.Row)[0]
			if first[0].Note != 0x40 || next[0].Note != 0x50 || next[0].Volume != 32 || first[13].Command != channel.MODFineSlideCommand || first[13].Info != 0xaf || next[13].Info != 0xb3 || last.Note != 0x30 || last.Command != 'J'-'@' || last.Info != 0x47 {
				t.Fatal("incorrect pitch, effects or plane stride")
			}

			lead := data.Instruments[0]
			pcm := lead.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
			if pos, ok := pcm.SustainLoop.CalcPos(480, 480); !ok || pos != 256 || lead.Static.Volume != 64 || lead.Static.Name != "Lead" || pcm.Sample.Length() != 480 {
				t.Fatal("invalid DOC sample or loop")
			}

			ssCheckPlayback(t, data)
		})
	}
}

func ssCheckPlayback(t *testing.T, data *layout.Song) {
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

	position := player.(interface{ GetPosition() machine.Position }).GetPosition
	out := sampler.NewSampler(48000, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{}
	for tick := range 9 {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		pos := position()
		frames := out.Stereo.Frames
		if len(frames) != 960 || int(pos.Row) != tick/2%4 || int(pos.Order) != tick/8 {
			t.Fatalf("tick %d: position %+v, frames %d", tick, pos, len(frames))
		}

		crossings := 0
		for frame := 1; frame < len(frames); frame++ {
			if frames[frame-1][0] > 0 && frames[frame][0] <= 0 {
				crossings++
			}
		}

		switch tick {
		case 0, 2, 8:
			period := map[int]float64{0: 1712, 2: 856, 8: 3424}[tick]
			want := int(math.Round(3546895 * 4 / period * 0.02 / 8))
			if crossings != want {
				t.Fatalf("tick %d: %d cycles, want %d", tick, crossings, want)
			}
		case 4, 5, 6, 7:
			const pcmStep = 1.0 / 32768
			if tick == 4 {
				if crossings > 4 {
					t.Fatalf("STP ramp lasted %d cycles", crossings)
				}

				frames = frames[len(frames)-1:]
			}

			for _, frame := range frames {
				if math.Abs(float64(frame[0])) >= pcmStep || math.Abs(float64(frame[1])) >= pcmStep {
					t.Fatalf("STP still audible on tick %d: %v", tick, frame)
				}
			}
		}
	}
}

func TestSoundSmithResources(t *testing.T) {
	raw := ssFixture("IAN92a", 1792)
	footer := make([]byte, 30)
	footer[2], footer[28] = 1, 1
	raw = append(raw, footer...)
	if _, err := SoundSmith(bytes.NewReader(raw), nil); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing resolver: %v", err)
	}

	for _, resource := range []string{"DOC.DATA", "Lead", ""} {
		resolver := feature.ResourceResolver{Open: func(name string) (io.ReadCloser, error) {
			if name != resource {
				return nil, fs.ErrNotExist
			}

			if name == "Lead" {
				return io.NopCloser(bytes.NewReader(ssTestASIF())), nil
			}

			return io.NopCloser(bytes.NewReader(ssTestDOC())), nil
		}}

		loaded, err := SoundSmith(bytes.NewReader(raw), []feature.Feature{&resolver})
		if resource == "" {
			if !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("missing bank: %v", err)
			}

			continue
		}

		if err != nil {
			t.Fatal(err)
		}

		data := loaded.(*layout.Song)
		if data.ChannelSettings[0].InitialPanning != panning.FromMOD(64) || data.ChannelSettings[1].InitialPanning != panning.FromMOD(192) {
			t.Fatal("incorrect footer pan")
		}
	}
}

func TestSoundSmithBounds(t *testing.T) {
	raw := ssFixture("SONGOK", 1792)
	calls := 0
	resolver := feature.ResourceResolver{Open: func(name string) (io.ReadCloser, error) {
		calls++
		if name == "DOC.DATA" {
			return io.NopCloser(bytes.NewReader([]byte{1, 0})), nil
		}

		return nil, fs.ErrNotExist
	}}
	load := func(data []byte) error {
		_, err := SoundSmith(bytes.NewReader(data), []feature.Feature{resolver})
		return err
	}

	for _, field := range []int{0, 6, 8, 470, 472} {
		bad := bytes.Clone(raw)
		bad[field] = 0xff
		if err := load(bad); err == nil {
			t.Fatalf("accepted invalid field at %d", field)
		}
	}

	for _, end := range []int{599, 600, 600 + 1792, len(raw) - 1} {
		if err := load(raw[:end]); err == nil {
			t.Fatalf("accepted truncation at %d", end)
		}
	}

	if calls != 0 {
		t.Fatal("invalid module requested a resource")
	}

	if err := load(raw); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("invalid bank reported as %v", err)
	}

	raw[470], raw[50] = 1, 6
	copy(raw[51:], "Unused")
	raw[600+1792+896] = 0x20
	resolver.Open = func(name string) (io.ReadCloser, error) {
		if name != "DOC.DATA" {
			t.Fatalf("unexpected request for %q", name)
		}

		return io.NopCloser(bytes.NewReader(ssTestDOC())), nil
	}
	if err := load(raw); err != nil {
		t.Fatal(err)
	}
}
