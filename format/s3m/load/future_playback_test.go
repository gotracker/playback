package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
	"testing"

	s3mSettings "github.com/gotracker/playback/format/s3m/settings"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
)

func futurePlayer(t *testing.T, raw []byte) (futureMachine, *sampler.Sampler) {
	t.Helper()
	data, err := FutureComposer(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	var user settings.UserSettings
	user.Reset()
	user.SongLoopCount = 0
	player, err := machine.NewMachine(data, user)
	if err != nil && err.Error() == "could not identify machine type from song parameters" {
		machine.RegisterMachine(s3mSettings.GetMachineSettings(false))
		player, err = machine.NewMachine(data, user)
	}

	if err != nil {
		t.Fatal(err)
	}

	out := sampler.NewSampler(48000, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{}
	return player.(futureMachine), out
}

func TestFutureComposerPlayback(t *testing.T) {
	var reference []mixing.StereoFrame
	for _, magic := range []string{"SMOD", "FC14"} {
		raw := futureFixture(magic)
		freq := int(binary.BigEndian.Uint32(raw[16:]))
		raw[freq+1], raw[freq+65] = 26, 27
		if magic == "FC14" {
			raw[100], raw[101], raw[116], raw[117] = 0, 0, 16, 16
			raw = raw[:binary.BigEndian.Uint32(raw[36:])]
			for _, width := range []int{16, 17} {
				raw = append(raw, bytes.Repeat([]byte{129}, width)...)
				raw = append(raw, bytes.Repeat([]byte{127}, 32-width)...)
			}
		}

		player, out := futurePlayer(t, raw)
		var audio []mixing.StereoFrame
		for tick, pitch := range []int{1712, 1140, 1712, 1140, 1712, 1140, 2152, 1076, 2152, 1076} {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			position := player.GetPosition()
			order, local, speed, level := 0, tick, 3, 32
			if tick >= 6 {
				order, local, speed, level = 1, tick-6, 2, 64
			}

			if tick%2 != 0 {
				level /= 4
			}

			if int(position.Order) != order || int(position.Row) != local/speed || position.Tick != local%speed {
				t.Fatalf("%s tick %d: position %+v",
					magic,
					tick,
					position)
			}

			if got, err := player.GetChannelPeriod(0); err != nil || int(got) != pitch {
				t.Fatalf("%s tick %d: period %d (%v), want %d",
					magic,
					tick,
					got,
					err,
					pitch)
			}

			if got, err := player.GetChannelVolume(0); err != nil || int(got) != level {
				t.Fatalf("%s tick %d: volume %d (%v), want %d",
					magic,
					tick,
					got,
					err,
					level)
			}

			frames := out.Stereo.Frames
			var cycles int
			for frame := 1; frame < len(frames); frame++ {
				if frames[frame-1][0] < 0 && frames[frame][0] >= 0 {
					cycles++
				}
			}

			want := 3546895 * 4 / (pitch * 50 * 32)
			if len(frames) != 960 || cycles < want || cycles > want+1 {
				t.Fatalf("%s tick %d: %d frames and %d waveform cycles, want 960 and %d..%d",
					magic,
					tick,
					len(frames),
					cycles,
					want,
					want+1)
			}

			audio = append(audio, frames...)
		}

		if err := player.Advance(); !errors.Is(err, song.ErrStopSong) {
			t.Fatalf("%s: expected end after 10 ticks: %v",
				magic,
				err)
		}

		if reference != nil && !slices.Equal(reference, audio) {
			t.Fatal("stored square waves do not match the built-in bank")
		}

		reference = audio
	}
}

func TestFutureComposerWaveSwap(t *testing.T) {
	for _, magic := range []string{"SMOD", "FC14"} {
		raw := futureFixture(magic)
		freq := int(binary.BigEndian.Uint32(raw[16:]))
		vol := int(binary.BigEndian.Uint32(raw[24:]))
		copy(raw[freq+64:], []byte{0xe2, 0, 0, 0xe4, 1, 0, 0xe1})
		copy(raw[vol+69:], []byte{64, 0xe1})
		raw = raw[:binary.BigEndian.Uint32(raw[32:])]
		words := byte(128)
		if magic == "FC14" {
			words--
			raw[100], raw[101] = 0, 0
		}

		for slot, value := range []byte{64, 192} {
			copy(raw[40+6*slot:], []byte{0, words, 0, 0, 0, 128})
			raw = append(raw, bytes.Repeat([]byte{value}, 256)...)
		}

		player, out := futurePlayer(t, raw)
		for range 2 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}
		}

		frames := out.Stereo.Frames
		crossing := slices.IndexFunc(frames, func(frame mixing.StereoFrame) bool { return frame[0] < 0 })
		if len(frames) != 960 || frames[0][0] <= 0 || crossing < 520 || crossing > 525 || frames[959][0] >= 0 {
			t.Fatalf("%s: E4 switched at frame %d, want the sample loop boundary near 523",
				magic,
				crossing)
		}
	}
}
