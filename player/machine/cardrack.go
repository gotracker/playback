package machine

import (
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
)

type cardRack struct {
	pending          int
	drain            *sampler.Sampler
	cards            []rackCard
	assignment       []int
	limits           [settings.MaxCards]int
	limited          bool
	widths           []int
	inputs           [][]mixing.StereoFrame
	internal         *sampler.Sampler
	matrix           *mixing.SpeakerMatrix
	rate, channels   int
	headphones, bass bool
}

func newCardRack(data song.Data, user *settings.UserSettings, assignments []int, slots int) *cardRack {
	count := len(user.Cards)
	rack := &cardRack{
		cards:      make([]rackCard, count),
		assignment: make([]int, slots),
		inputs:     make([][]mixing.StereoFrame, count),
		widths:     make([]int, count),
		internal:   sampler.NewSampler(48000, 2, 1, nil),
	}

	copy(rack.assignment, assignments)
	var voices [settings.MaxCards]int
	for channel, card := range assignments {
		setting := data.GetChannelSettings(index.Channel(channel))
		if setting.IsEnabled() && !setting.GetOPLChannel().IsValid() {
			voices[card]++
		}
	}

	for number, platform := range user.Cards {
		card := &rack.cards[number]
		card.audio = user.CardPlayback(data, number, voices[number])
		rack.limits[number] = slots
		if user.UseHardwareLimits && platform.IsGUS() && slots > 32 {
			rack.limits[number], rack.limited = 32, true
		}
		_, _, _, mono := platform.PCM(voices[number])
		rack.widths[number] = 2
		if mono && card.audio.FM != settings.FMOPL3 && card.audio.FM != settings.FMDualOPL2 {
			rack.widths[number] = 1
		}
	}

	rack.internal.Stereo = &rack.cards[0].bus
	rack.drain = sampler.NewSampler(48000, 2, 1, nil)
	return rack
}

func singleCardRack(audio settings.Playback, platform settings.Platform, slots int) *cardRack {
	rack := &cardRack{
		cards:      []rackCard{{audio: audio, master: 1}},
		assignment: make([]int, slots),
		inputs:     make([][]mixing.StereoFrame, 1),
		widths:     []int{2},
		internal:   sampler.NewSampler(48000, 2, 1, nil),
		drain:      sampler.NewSampler(48000, 2, 1, nil),
	}

	if _, _, _, mono := platform.PCM(slots); mono && audio.FM != settings.FMOPL3 && audio.FM != settings.FMDualOPL2 {
		rack.widths[0] = 1
	}

	rack.internal.Stereo = &rack.cards[0].bus
	return rack
}
