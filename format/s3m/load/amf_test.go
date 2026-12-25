package load

import (
	"testing"

	s3mSettings "github.com/gotracker/playback/format/s3m/settings"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
)

func amfPlayRow(t *testing.T, data song.Data, ticks int) int {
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
	out := sampler.NewSampler(48000, 2, 0.5, nil)
	out.Stereo = &mixing.StereoMixer{}
	var audible bool
	var frames int
	for tick := range ticks {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		if position().Row != 0 {
			t.Fatalf("first row ended before tick %d", tick)
		}

		frames += len(out.Stereo.Frames)
		for _, frame := range out.Stereo.Frames {
			if frame[0] != 0 || frame[1] != 0 {
				audible = true
				break
			}
		}
	}

	if err := player.Advance(); err != nil {
		t.Fatal(err)
	}

	if !audible || position().Row != 1 {
		t.Fatalf("audible=%t, position after first row: %+v",
			audible,
			position())
	}

	return frames
}
