package period

import (
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/system"
)

// AmigaConverter defines a sampler period that follows the AmigaConverter-style approach of note
// definition. Useful in calculating resampling.
type AmigaConverter struct {
	System          system.ClockableSystem
	MinPeriod       Amiga
	MaxPeriod       Amiga
	SlideTo0Allowed bool
}

var _ PeriodConverter[Amiga] = (*AmigaConverter)(nil)

func (c AmigaConverter) GetSystem() system.System {
	return c.System
}

// GetFrequency returns the frequency defined by the period
func (c AmigaConverter) GetFrequency(p Amiga) frequency.Frequency {
	if p.IsInvalid() {
		return 0
	}
	return c.System.GetBaseClock() / frequency.Frequency(p<<Amiga(c.System.GetOctaveShift()))
}

// GetSamplerAdd returns the number of samples to advance an instrument by given the period
func (c AmigaConverter) GetSamplerAdd(p Amiga, instrumentRate, outputRate frequency.Frequency) float64 {
	if p.IsInvalid() {
		return 0
	}
	//return float64(c.System.GetCommonPeriod()) / float64(p<<Amiga(c.System.GetOctaveShift())) * float64(instrumentRate/outputRate)
	// this produces a slightly more correct value than above
	return float64(c.GetFrequency(p) * (instrumentRate / (c.System.GetCommonRate() * outputRate)))
}

func (c AmigaConverter) GetPeriod(n note.Note) Amiga {
	switch n.Type() {
	case note.SpecialTypeEmpty, note.SpecialTypeRelease, note.SpecialTypeStop, note.SpecialTypeStopOrRelease:
		return Amiga(0)
	case note.SpecialTypeNormal:
		semi := note.Semitone(n.(note.Normal))
		key := semi.Key()
		octave := int(semi.Octave())

		keyPeriod, valid := c.System.GetSemitonePeriod(key)
		if !valid {
			return Amiga(0)
		}

		p := Amiga(keyPeriod) >> octave

		return p.Clamp(c.MinPeriod, c.MaxPeriod)
	case note.SpecialTypeInvalid:
		fallthrough
	default:
		panic("unsupported note type")
	}
}

func (c AmigaConverter) GetMaxPeriod() Amiga { return c.MaxPeriod }

func AmigaPeriodLimit(pc PeriodConverter[Amiga]) int64 {
	if bounded, ok := pc.(interface{ GetMaxPeriod() Amiga }); ok {
		return int64(bounded.GetMaxPeriod())
	}

	return 1<<16 - 1
}

func (c AmigaConverter) PortaToNote(p Amiga, delta Delta, target Amiga) (Amiga, error) {
	return p.PortaTo(delta, target, c.MinPeriod, c.MaxPeriod), nil
}

func (c AmigaConverter) PortaDown(p Amiga, delta Delta) (Amiga, error) {
	return p.PortaDown(delta, c.MinPeriod, c.MaxPeriod, c.SlideTo0Allowed), nil
}

func (c AmigaConverter) PortaUp(p Amiga, delta Delta) (Amiga, error) {
	return p.PortaUp(delta, c.MinPeriod, c.MaxPeriod, c.SlideTo0Allowed), nil
}

func (c AmigaConverter) AddDelta(p Amiga, delta Delta) (Amiga, error) {
	return p.Add(delta, c.MinPeriod, c.MaxPeriod, c.SlideTo0Allowed), nil
}

func (c AmigaConverter) clamp(p Amiga) Amiga {
	return min(max(p, c.MinPeriod), c.MaxPeriod)
}

type TunedAmigaConverter struct {
	AmigaConverter
	ReferenceOctave uint
}

var tunedPeriods = [...]uint64{1712, 1616, 1524, 1440, 1356, 1280, 1208, 1140, 1076, 1016, 960, 907}

func (c TunedAmigaConverter) GetPeriod(key note.Note) Amiga {
	return c.GetPeriodAtRate(key, c.System.GetCommonRate())
}

func (c TunedAmigaConverter) GetPeriodAtRate(key note.Note, rate frequency.Frequency) Amiga {
	normal, ok := key.(note.Normal)
	if !ok {
		return 0
	}

	if rate < 1 {
		rate = c.System.GetCommonRate()
	}

	semi := note.Semitone(normal)
	divisor := uint64(rate) << semi.Octave()
	pitch := uint64(c.System.GetCommonRate()) * (tunedPeriods[semi.Key()] << c.ReferenceOctave) / divisor
	return Amiga(max(uint64(c.MinPeriod), min(pitch, uint64(c.MaxPeriod))))
}

func (c TunedAmigaConverter) GetFrequency(pitch Amiga) frequency.Frequency {
	if pitch.IsInvalid() {
		return 0
	}

	const unitsPerHz = 16
	clock := uint64(c.System.GetCommonRate()) * tunedPeriods[0]
	return frequency.Frequency(clock*unitsPerHz/uint64(pitch)) / unitsPerHz
}

func (c TunedAmigaConverter) GetSamplerAdd(pitch Amiga, _ frequency.Frequency, outputRate frequency.Frequency) float64 {
	return float64(c.GetFrequency(pitch) / outputRate)
}
