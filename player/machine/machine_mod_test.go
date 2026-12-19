package machine_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/gotracker/playback/format"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/output"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
)

func TestMODRendersBeforeNextRowMutesNote(t *testing.T) {
	const header, pattern = 1084, 64 * 4 * 4
	mod := make([]byte, header+pattern+32)
	mod[43], mod[45], mod[49] = 16, 64, 16 // sample length and loop in words, full volume
	mod[950] = 1
	copy(mod[1080:], "M.K.")
	copy(mod[header:], []byte{0x01, 0xac, 0x1f, 1}) // sample 1, period 428, F01
	copy(mod[header+16:], []byte{0, 0, 0x0c, 0})    // C00 on row 1
	for i := 0; i < 16; i++ {
		mod[header+pattern+i] = 0x7f
		mod[header+pattern+16+i] = 0x80
	}

	data, f, err := format.LoadFromReader("mod", bytes.NewReader(mod))
	if err != nil {
		t.Fatal(err)
	}
	var us settings.UserSettings
	if err := f.ConvertFeaturesToSettings(&us, nil); err != nil {
		t.Fatal(err)
	}
	player, err := machine.NewMachine(data, us)
	if err != nil {
		t.Fatal(err)
	}

	mixer := mixing.Mixer{Channels: 2}
	blocks := 0
	s := sampler.NewSampler(44100, 2, 1, func(p *output.PremixData) {
		if blocks < 2 {
			pcm := mixer.Flatten(p.SamplesLen, p.Data, p.MixerVolume, sampling.Format16BitLESigned)
			// Check sustained output rather than the transition at the row boundary.
			audible := len(bytes.Trim(pcm[len(pcm)/2:], "\x00")) != 0
			if audible != (blocks == 0) {
				t.Errorf("row %d: audible = %v", blocks, audible)
			}
		}

		blocks++
	})
	for i := 0; i < 64; i++ {
		if err := player.Tick(s); err != nil {
			t.Fatalf("row %d: %v", i, err)
		}
	}

	if err := player.Tick(s); !errors.Is(err, song.ErrStopSong) || blocks != 64 {
		t.Fatalf("expected stop after 64 blocks, got %v after %d", err, blocks)
	}
}
