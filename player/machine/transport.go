package machine

import (
	"fmt"
	"math"

	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/plugin"
)

type TransportControl interface {
	NotifyTransport(plugin.Transition)
	SeekBeat(float64) error
	FollowTempo(float64)
}

type timeline struct {
	position              plugin.Transport
	bar, fraction         float64
	patternChange, closed bool
	seekPending           bool
	external, residual    float64
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) signature() (int, int) {
	beat, measure := m.us.Transport.RowsPerBeat, m.us.Transport.RowsPerMeasure
	if beat <= 0 {
		beat = m.timing.RowsPerBeat
	}

	if beat <= 0 {
		beat = 4
	}

	if measure <= 0 {
		measure = beat * 4
	}

	return beat, max(beat, measure)
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) publish(position plugin.Transport) {
	position.AudibleFrame = position.Frame
	if queued := m.us.Transport.QueuedFrames; queued != nil {
		position.AudibleFrame -= max(0, queued())
	}

	if observer := m.us.Transport.Observer; observer != nil {
		observer.SetTransport(position)
	}

	m.echoes.publish(position)
	if m.rack != nil {
		for number := 1; number < len(m.rack.cards); number++ {
			m.rack.cards[number].effects.publish(position)
		}
	}
}

func (rack *echoSlots) publish(position plugin.Transport) {
	if position.Transition == plugin.Seek || position.Transition == plugin.Stop {
		rack.masterDelay.reset()
		for index := range rack.stemDelays {
			rack.stemDelays[index].reset()
		}
	}

	for _, slot := range rack.slots {
		if slot == nil || slot.mix.Flags&2 != 0 {
			continue
		}

		if position.Transition == plugin.Seek || position.Transition == plugin.Stop {
			for _, path := range slot.paths {
				path.inputDelay.reset()
				path.outputDelay.reset()
				path.dryDelay.reset()
			}
		}

		if host, ok := slot.processor.(plugin.TransportReceiver); ok {
			host.SetTransport(position)
		}
	}
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) publishDrain(frames int) {
	position := &m.echoes.timeline.position
	if position.Rate <= 0 || !position.Playing || frames <= 0 {
		return
	}

	position.Draining = true
	position.Frames = frames
	m.publish(*position)
	position.Frame += int64(frames)
	position.PPQ += float64(frames) * position.Tempo / (60 * float64(position.Rate))
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) publishTick(frames, rate int) {
	m.echoes.tickFrames = frames
	clock := &m.echoes.timeline
	if clock.closed || frames <= 0 || rate <= 0 || (m.us.Transport.Observer == nil && len(m.echoes.slots) == 0) {
		return
	}

	beat, measure := m.signature()
	current := m.ticker.current
	position := &clock.position
	barBeats := float64((measure + beat - 1) / beat)
	if position.Rate == 0 && position.Transition != plugin.Seek {
		position.Transition = plugin.Start
		for order := index.Order(0); order < current.Order; order++ {
			if pattern, err := m.songData.GetPatternByOrder(order); err == nil {
				clock.bar += float64((pattern.NumRows()+measure-1)/measure) * barBeats
			}
		}

		clock.bar += float64(int(current.Row)/measure) * barBeats
		clock.fraction = float64(int(current.Row)%measure) / float64(beat)
	} else if position.Transition != plugin.Seek && current.Tick == 0 && (clock.patternChange || int(current.Row)%measure == 0) {
		clock.bar += barBeats
		clock.fraction = 0
	}

	if clock.seekPending {
		position.Transition = plugin.Seek
		clock.seekPending = false
	}

	clock.patternChange = false
	position.Playing = true
	position.Draining = false
	position.Rate, position.Frames = rate, frames
	position.Numerator, position.Denominator = measure/beat, 4
	position.Tempo = float64(rate) * 60 / (float64(frames) * float64(max(1, m.tempo)) * float64(beat))
	m.echoes.bpm = m.bpm
	if clock.external > 0 {
		position.Tempo = clock.external
		m.echoes.bpm = int(math.Round(clock.external))
	}

	position.Bar, position.PPQ = clock.bar, clock.bar+clock.fraction
	if m.us.Transport.LegacyPPQ {
		position.PPQ = float64(position.Frame) / float64(rate) * position.Tempo / 60
		if int(current.Row)%measure == 0 {
			clock.bar = math.Floor(position.PPQ)
		}

		position.Bar = clock.bar
	}

	m.publish(*position)
	cycle := max(1, m.tempo+m.extraTicks)
	ticks := cycle * (1 + max(0, m.repeats) + current.Tick/cycle)
	clock.fraction += 1 / (float64(beat) * float64(ticks))
	position.Frame += int64(frames)
	position.PPQ = clock.bar + clock.fraction
	if m.us.Transport.LegacyPPQ {
		position.PPQ = float64(position.Frame) / float64(rate) * position.Tempo / 60
	}

	position.Transition = plugin.Steady
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) NotifyTransport(change plugin.Transition) {
	clock := &m.echoes.timeline
	position := &clock.position
	if clock.closed || position.Transition == plugin.End || position.Transition == plugin.Stop {
		return
	}

	switch change {
	case plugin.Resume:
		if !position.Playing && position.Transition != plugin.Seek {
			position.Transition = change
		}

	case plugin.Pause, plugin.Stop, plugin.End:
		if change == plugin.Pause && !position.Playing {
			return
		}

		position.Playing, position.Transition, position.Frames = false, change, 0
		m.publish(*position)
	}
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) FollowTempo(bpm float64) {
	if bpm == 0 || bpm >= 1 && bpm <= 1000 {
		m.echoes.timeline.external = bpm
	}
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SeekBeat(ppq float64) error {
	beat, measure := m.signature()
	if !(ppq >= 0 && ppq <= 16383.0/4) {
		return fmt.Errorf("invalid beat position %g",
			ppq)
	}

	remaining := int(ppq * float64(beat))
	for number := range m.songData.GetOrderList() {
		order := index.Order(number)
		pattern, err := m.songData.GetPatternByOrder(order)
		if err != nil {
			continue
		}

		if remaining >= pattern.NumRows() {
			remaining -= ((pattern.NumRows() + measure - 1) / measure) * measure
			if remaining < 0 {
				return fmt.Errorf("beat %g is between patterns",
					ppq)
			}

			continue
		}

		clock := &m.echoes.timeline
		m.NotifyTransport(plugin.Pause)
		m.buffers.workerRate = 0
		clock.position.Transition = plugin.Seek
		clock.fraction = float64(remaining%measure) / float64(beat)
		clock.bar, clock.residual = ppq-clock.fraction, 0
		tracker := &m.ticker
		tracker.next.loop.Reset()
		tracker.next.order.Set(order)
		tracker.next.row.Set(tickerRowBreak{row: index.Row(remaining)})
		clear(tracker.songLoop.visited)
		clear(tracker.songLoop.active)
		tracker.initial = false
		tracker.current.Tick = max(0, m.tempo+m.extraTicks-1)
		m.repeats = 0
		return nil
	}

	return fmt.Errorf("beat %g is outside song",
		ppq)
}
