package settings

import (
	"fmt"

	"github.com/gotracker/playback/song"
)

func (user *UserSettings) CardAssignments(channels int) ([]int, error) {
	count := len(user.Cards)
	if count > MaxCards || len(user.CardMap) > 0 && count < 2 {
		return nil, fmt.Errorf("invalid rack size %d for channel routing",
			count)
	}

	if count == 0 {
		return nil, nil
	}

	clockwise := count == 4 && (user.Player == PlayerPT2 || user.Player == PlayerPT23D)
	for _, platform := range user.Cards {
		_, _, _, mono := platform.PCM(1)
		clockwise = clockwise && mono
	}

	for channel, card := range user.CardMap {
		if card < 1 || card > count {
			return nil, fmt.Errorf("channel %d selects card %d outside 1..%d",
				channel+1,
				card,
				count)
		}
	}

	assignments := make([]int, channels)
	for channel := range assignments {
		card := channel % count
		if clockwise && card >= 2 {
			card = 5 - card
		}

		if channel < len(user.CardMap) {
			card = user.CardMap[channel] - 1
		}

		assignments[channel] = card
	}

	return assignments, nil
}

func (user UserSettings) ForCard(card int) UserSettings {
	user.Platform = user.Cards[card]
	user.ApplyPlatformDefaults()
	if user.ConfigureCard != nil {
		user.ConfigureCard(&user)
	}

	return user
}

func (user UserSettings) CardPlayback(data song.Data, card, voices int) Playback {
	user = user.ForCard(card)
	user.cardVoices = max(1, voices)
	data, mode := user.prepareFM(data)
	playback := user.Player.App().NewPlayback(data, &user)
	playback.OriginalMix, playback.FM = user.originalMix, mode
	if mode == FMRhythm {
		playback.InstrumentSource = data
	}

	return playback
}
