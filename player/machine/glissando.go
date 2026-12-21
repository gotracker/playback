package machine

import (
	"sort"

	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/voice"
)

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelGlissando(ch index.Channel, enabled bool) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		c.glissando = enabled
		return nil
	})
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) glissandoTick(clock ticker) bool {
	if clock.mode != LoopMOD || clock.current.Tick != 0 {
		return true
	}

	profile, ok := c.memory.(interface{ IsProTracker() bool })
	return !ok || !profile.IsProTracker()
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) restorePortaBase() error {
	if base, set := c.target.PortaBase.Get(); set {
		c.target.PortaBase.Reset()
		return c.cv.(voice.FreqModulator[TPeriod]).SetPeriod(base)
	}

	return nil
}

func glissandoPeriod[Pitch period.Period](pc period.PeriodConverter[Pitch], base Pitch, rate frequency.Frequency, fine note.Finetune) Pitch {
	if base.IsInvalid() {
		return base
	}

	xm, ft2 := pc.(finetuneConverter[Pitch])
	tuned, sampleRate := pc.(interface {
		GetPeriodAtRate(note.Note, frequency.Frequency) Pitch
	})
	last := 119
	if ft2 {
		last = 118
	}

	lookup := func(key int, offset note.Finetune) Pitch {
		switch {
		case ft2:
			return xm.GetPeriodWithFinetune(key, fine+offset)
		case sampleRate:
			return tuned.GetPeriodAtRate(note.Normal(key), rate)
		default:
			return pc.GetPeriod(note.Normal(key))
		}
	}

	target := pc.GetFrequency(base)
	key := sort.Search(last, func(key int) bool {
		return pc.GetFrequency(lookup(key, 64)) >= target
	})
	return lookup(key, 0)
}
