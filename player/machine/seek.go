package machine

import (
	"errors"

	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
)

var ErrUnreachable = errors.New("seek target is unreachable")
var ErrSeekLimit = errors.New("seek tick limit exceeded")

type SeekControl interface {
	FramesTo(order index.Order, row index.Row, rate, maxTicks int) (int64, error)
	SeekTo(order index.Order, row index.Row, rate, maxTicks int) error
}

type seekPlayer[Pitch Period, Global, Mix, Level Volume, Pan Panning] struct {
	*machine[Pitch, Global, Mix, Level, Pan]
	source   song.Data
	original settings.UserSettings
}

func (player *seekPlayer[Pitch, Global, Mix, Level, Pan]) FramesTo(order index.Order, row index.Row, rate, maxTicks int) (int64, error) {
	next, frames, err := player.preroll(order, row, rate, maxTicks)
	if err != nil {
		return 0, err
	}

	return frames, next.Close()
}

func (player *seekPlayer[Pitch, Global, Mix, Level, Pan]) SeekTo(order index.Order, row index.Row, rate, maxTicks int) error {
	next, _, err := player.preroll(order, row, rate, maxTicks)
	if err != nil {
		return err
	}

	if err := next.restoreHosts(player.us); err != nil {
		next.Close()
		return err
	}

	previous := player.machine
	next.us = previous.us
	previous.us.Transport.Observer, previous.us.Transport.QueuedFrames = nil, nil
	var highest uint64
	for slot := range previous.VoiceSlots() {
		highest = max(highest, previous.voiceChannel(slot).Generation())
	}

	next.voiceGenerationBase = previous.voiceGenerationBase + highest + 1
	next.echoes.timeline.seekPending = true
	player.machine = next
	return previous.Close()
}

func restoreRandomSeed(target, original any) {
	if generator, ok := target.(interface{ RestoreRandomSeed(any) }); ok {
		generator.RestoreRandomSeed(original)
	}
}

func (player *seekPlayer[Pitch, Global, Mix, Level, Pan]) preroll(order index.Order, row index.Row, rate, maxTicks int) (*machine[Pitch, Global, Mix, Level, Pan], int64, error) {
	if rate <= 0 || maxTicks <= 0 || player.echoes.timeline.closed {
		return nil, 0, errors.New("seek requires an open player, positive sample rate and tick limit")
	}

	pattern, err := player.songData.GetPatternByOrder(order)
	if errors.Is(err, song.ErrStopSong) || errors.Is(err, index.ErrNextPattern) || err == nil && int(row) >= pattern.NumRows() {
		return nil, 0, ErrUnreachable
	}

	if err != nil {
		return nil, 0, err
	}

	isolate := func(user *settings.UserSettings) {
		user.Start.Order.Reset()
		user.Start.Row.Reset()
		user.Transport.Observer, user.Transport.QueuedFrames = seekProcessor(nil), nil
		user.Tracer, user.MissingPlugin, user.VST2Host = nil, nil, nil
		user.SlotHost = &player.echoes
	}

	user := player.original
	isolate(&user)
	if configure := user.ConfigureCard; configure != nil {
		user.ConfigureCard = func(card *settings.UserSettings) {
			configure(card)
			isolate(card)
		}
	}

	isolated, err := NewMachine(player.source, user)
	if errors.Is(err, song.ErrStopSong) {
		return nil, 0, ErrUnreachable
	}

	if err != nil {
		return nil, 0, err
	}

	next := isolated.(*seekPlayer[Pitch, Global, Mix, Level, Pan]).machine
	if player.rack != nil && next.rack == nil {
		next.rack = singleCardRack(next.audio, next.us.Platform, next.VoiceSlots())
	}

	for number := range next.channels {
		channel, original := &next.channels[number], &player.channels[number]
		restoreRandomSeed(channel.cv, original.cv)
		for effect, oscillator := range channel.osc {
			restoreRandomSeed(oscillator, original.osc[effect])
		}
	}

	restoreEffects := func(target, source *echoSlots) {
		for number, slot := range target.slots {
			if slot != nil && !slot.hosted && number < len(source.slots) && source.slots[number] != nil {
				restoreRandomSeed(slot.processor, source.slots[number].processor)
			}
		}
	}

	restoreEffects(&next.echoes, &player.echoes)
	if next.rack != nil {
		for number := 1; number < len(next.rack.cards); number++ {
			restoreEffects(&next.rack.cards[number].effects, &player.rack.cards[number].effects)
		}
	}

	next.FollowTempo(player.echoes.timeline.external)
	out := sampler.NewSampler(rate, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{}
	var frames int64
	for ticks := 0; ; ticks++ {
		if err = advancePosition(&next.ticker, next); err != nil {
			break
		}

		next.ticker.initial = true
		position := next.GetPosition()
		if position.Order == order && position.Row == row && position.Tick == 0 {
			return next, frames, nil
		}

		if ticks == maxTicks {
			err = ErrSeekLimit
			break
		}

		if err = next.Tick(out); err != nil {
			break
		}

		frames += int64(len(out.Stereo.Frames))
	}

	next.Close()
	if errors.Is(err, song.ErrStopSong) {
		err = ErrUnreachable
	}

	return nil, 0, err
}
