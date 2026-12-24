package main

import (
	"slices"
	"testing"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	xmLayout "github.com/gotracker/playback/format/xm/layout"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
)

func rackEnergy(t *testing.T, data song.Data, user settings.UserSettings) [4]float64 {
	t.Helper()
	engine, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	out := sampler.NewSampler(48000, 4, 1, nil)
	var energy [4]float64
	blocks := 0
	out.OnSpeakers = func(row render.RowRender, samples []volume.Volume) {
		blocks++
		for index, sample := range samples {
			energy[index%4] += float64(sample * sample)
		}
	}

	for range 2 {
		if err := engine.Tick(out); err != nil {
			t.Fatal(err)
		}
	}

	if blocks != 2 {
		t.Fatalf("got %d blocks for two tracker ticks",
			blocks)
	}

	return energy
}

func TestCovoxRack(t *testing.T) {
	user := settings.UserSettings{Player: settings.PlayerPT2, Cards: slices.Repeat([]settings.Platform{settings.PlatformCovox}, 4)}
	for slot, speaker := range []int{0, 1, 3, 2} {
		data := xmSequence([]sequenceCell{{inst: 1}, {}, {}})
		data.ChannelSettings = slices.Repeat(data.ChannelSettings, 4)
		for row, raw := range data.Patterns[0] {
			voices := make(xmLayout.Row[period.Linear], 4)
			voices[slot] = raw.(xmLayout.Row[period.Linear])[0]
			data.Patterns[0][row] = voices
		}

		energy := rackEnergy(t, data, user)
		for lane, power := range energy {
			if (power > 0) != (lane == speaker) {
				t.Fatalf("channel %d should only reach speaker %d: %v",
					slot,
					speaker,
					energy)
			}
		}
	}
}

func TestGUSRack(t *testing.T) {
	user := settings.UserSettings{Player: settings.PlayerST321, Cards: []settings.Platform{settings.PlatformGUS, settings.PlatformGUS}, CardMap: []int{2}}
	data := s3mSequence([]sequenceCell{{inst: 1}, {}, {}}, false)
	data.ST3MasterVolume = 128 + 32
	data.ChannelSettings[0].Category = s3mfile.ChannelCategoryPCMLeft
	energy := rackEnergy(t, data, user)
	if energy[0]+energy[1] != 0 || energy[2]+energy[3] == 0 {
		t.Fatalf("expected only the second GUS: %v",
			energy)
	}
}

func TestRackEchoTails(t *testing.T) {
	var user settings.UserSettings
	user.Reset()
	user.Cards = []settings.Platform{settings.PlatformDefault, settings.PlatformDefault}
	engine, err := machine.NewMachine(echoSong(false), user)
	if err != nil {
		t.Fatal(err)
	}

	out := sampler.NewSampler(8000, 4, 1, nil)
	var frames []volume.Volume
	out.OnSpeakers = func(_ render.RowRender, samples []volume.Volume) {
		frames = append(frames, samples...)
	}

	for range 2 {
		if err := engine.Tick(out); err != nil {
			t.Fatal(err)
		}
	}

	drainer := engine.(interface {
		DrainSpeakers(*sampler.Sampler) (int, error)
	})
	for len(frames) < 641*4 {
		before := len(frames)
		if count, err := drainer.DrainSpeakers(out); err != nil || count <= 0 || count*4 != len(frames)-before {
			t.Fatalf("missing echo tail: %v",
				err)
		}
	}

	for repeat, index := range []int{320, 640} {
		var block [4]int32
		for lane := range block {
			block[lane] = frames[index*4+lane].ToIntSample(16)
		}
		if block[1-repeat] == 0 || block[3-repeat] == 0 || block[repeat] != 0 || block[2+repeat] != 0 {
			t.Fatalf("missing isolated front or rear echo at %d: %v",
				index,
				block)
		}
	}
}

func TestRackOriginalMix(t *testing.T) {
	for _, profile := range []panning.MixProfile{panning.Original, panning.Compatible} {
		for _, soft := range []bool{false, true} {
			user := settings.UserSettings{
				Cards:       []settings.Platform{settings.PlatformGUS, settings.PlatformSB16},
				MixProfile:  profile,
				SoftPanning: soft,
			}

			data, primary := user.PreparePlayback(xmSequence([]sequenceCell{{inst: 1}}))
			for card := range user.Cards {
				got := user.CardPlayback(data, card, 1)
				if got.OriginalMix != primary.OriginalMix || got.OriginalMix != (profile == panning.Original) {
					t.Errorf("profile %v, soft %t, card %d: OriginalMix = %t, primary = %t",
						profile,
						soft,
						card,
						got.OriginalMix,
						primary.OriginalMix)
				}
			}
		}
	}
}

func TestRackCardPreamp(t *testing.T) {
	for _, instrument := range []byte{1, 2} {
		var want []volume.Volume
		for _, cards := range [][]settings.Platform{nil, {settings.PlatformGUS, settings.PlatformSB16}, {settings.PlatformSB16, settings.PlatformGUS}} {
			data := fmSequence(sequenceCell{inst: instrument})
			data.MixingVolume, data.FMVolume = 32, 26
			user := settings.UserSettings{Platform: settings.PlatformSB16, Cards: cards}
			lanes, start := 2, 0
			if len(cards) != 0 {
				card := slices.Index(cards, settings.PlatformSB16)
				user.CardMap = []int{card + 1}
				lanes, start = 4, card*2
			}

			engine, err := machine.NewMachine(data, user)
			if err != nil {
				t.Fatal(err)
			}

			out := sampler.NewSampler(44100, lanes, 1, nil)
			var got []volume.Volume
			out.OnSpeakers = func(_ render.RowRender, samples []volume.Volume) {
				for index := start; index < len(samples); index += lanes {
					got = append(got, samples[index], samples[index+1])
				}
			}

			if err := engine.Tick(out); err != nil {
				t.Fatal(err)
			}

			if len(cards) == 0 {
				want = got
			} else if !slices.Equal(got, want) || !slices.ContainsFunc(got, func(sample volume.Volume) bool { return sample != 0 }) {
				t.Fatalf("SB16 instrument %d changed on %v",
					instrument,
					cards)
			}
		}
	}
}

func TestStatefulSeekSpeakerFM(t *testing.T) {
	for _, cards := range [][]settings.Platform{nil, {settings.PlatformSB16}} {
		user := settings.UserSettings{Platform: settings.PlatformSB16, Cards: cards}
		player, err := machine.NewMachine(rhythmSong(t, 2), user)
		if err != nil {
			t.Fatal(err)
		}

		const rate = 48000
		out := sampler.NewSampler(rate, 4, 1, nil)
		var block []volume.Volume
		out.OnSpeakers = func(_ render.RowRender, samples []volume.Volume) {
			block = slices.Clone(samples)
		}

		for range 4 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}
		}

		want := block
		if !slices.ContainsFunc(want, func(value volume.Volume) bool { return value != 0 }) {
			t.Fatal("silent FM control", cards)
		}

		fresh, err := machine.NewMachine(rhythmSong(t, 2), user)
		if err != nil {
			t.Fatal(err)
		}

		for number, current := range []machine.MachineTicker{player, fresh} {
			if err := current.(machine.SeekControl).SeekTo(0, 3, rate, 3); err != nil {
				t.Fatal(err)
			}

			block = nil
			if err := current.Tick(out); err != nil || !slices.Equal(want, block) {
				t.Error("speaker FM state changed across seek", cards, number, err)
			}
		}
	}
}

func TestSingleCardOverride(t *testing.T) {
	calls := 0
	user := settings.UserSettings{
		Cards: []settings.Platform{settings.PlatformSB16},
		ConfigureCard: func(card *settings.UserSettings) {
			calls++
			if card.Platform != settings.PlatformSB16 || !card.OpenMPTOPL3 {
				t.Fatal("SB16 defaults missing before override")
			}
			card.OpenMPTOPL3 = false
		},
	}

	_, audio := user.PreparePlayback(rhythmSong(t, 2))
	if calls != 1 || audio.FM != settings.FMOPL2 {
		t.Fatalf("single SB16: callback ran %d times, FM mode %v",
			calls,
			audio.FM)
	}
}

func TestRackRhythmInstruments(t *testing.T) {
	for kind := byte(3); kind <= 7; kind++ {
		data := rhythmSong(t, kind)
		for _, cards := range [][]settings.Platform{
			{settings.PlatformDefault, settings.PlatformSB16},
			{settings.PlatformSB16, settings.PlatformDefault},
		} {
			user := settings.UserSettings{
				Cards: cards,
				ConfigureCard: func(card *settings.UserSettings) {
					card.OPL2Rhythm = card.Platform == settings.PlatformSB16
				},
			}

			for slot, platform := range cards {
				user.CardMap = []int{slot + 1}
				energy := rackEnergy(t, data, user)
				for pair := range cards {
					active := energy[2*pair]+energy[2*pair+1] > 0
					if active != (pair == slot && platform == settings.PlatformSB16) {
						t.Errorf("type %d, cards %q, assigned %d: energy %v",
							kind,
							cards,
							slot,
							energy)
					}
				}
			}
		}

		if fmEnergy(renderSequence(t, data, 1)[0]) != 0 {
			t.Fatalf("type %d altered the source instruments",
				kind)
		}
	}
}

func TestMixedRackFM(t *testing.T) {
	data := fmSequence(sequenceCell{inst: 1}, sequenceCell{}, sequenceCell{})
	data.ChannelSettings[0].Category = s3mfile.ChannelCategoryOPL2Melody
	user := settings.UserSettings{Player: settings.PlayerPT2, Cards: []settings.Platform{settings.PlatformGUS, settings.PlatformSB16}, CardMap: []int{2}}
	energy := rackEnergy(t, data, user)
	if energy[0]+energy[1] != 0 || energy[2] == 0 || energy[3] != 0 {
		t.Fatalf("expected the second card's left FM channel: %v",
			energy)
	}
}
