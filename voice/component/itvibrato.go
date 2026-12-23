package component

import (
	"math"

	"github.com/gotracker/playback/internal/itpitch"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/voice/autovibrato"
	"github.com/gotracker/playback/voice/types"
)

type itVibrato[Pitch types.Period] func(*AutoVibratoModulator[Pitch], Pitch) (Pitch, float64, error)

func itVibratoFor[Pitch types.Period](settings autovibrato.AutoVibratoSettings[Pitch]) itVibrato[Pitch] {
	if settings.Mode == autovibrato.ModPlug && settings.SampleRate > 0 {
		if adjust, ok := any(itVibrato[period.Amiga](modPlugVibrato)).(itVibrato[Pitch]); ok {
			return adjust
		}
	}

	if settings.PC == nil {
		return nil
	}

	for _, candidate := range [...]any{itVibrato[period.Hertz](hertzVibrato), itVibrato[period.Amiga](amigaVibrato)} {
		if adjust, ok := candidate.(itVibrato[Pitch]); ok {
			return adjust
		}
	}

	return converterVibrato[Pitch]
}

func itAutoSlide(base int64, delta int) int64 {
	coarse := itpitch.CoarseFixed(delta / 4)
	value := base * coarse >> 16
	if fine := delta % 4; fine != 0 {
		ratio := itpitch.FineFixed(fine)
		value += (base * ratio >> 16) - base
	}

	return value
}

func (mod *AutoVibratoModulator[TPeriod]) itDelta() int {
	return mod.keyed.wave * (mod.keyed.depth / 256) / 64
}

func hertzVibrato(mod *AutoVibratoModulator[period.Hertz], pitch period.Hertz) (period.Hertz, float64, error) {
	delta := mod.itDelta()
	if delta == 0 {
		return pitch, 1, nil
	}

	fixed := min(max(itAutoSlide(int64(pitch)<<8, delta), 256), math.MaxInt32)
	whole := fixed >> 8
	return period.Hertz(whole), float64(fixed>>4) / float64(whole<<4), nil
}

func amigaVibrato(mod *AutoVibratoModulator[period.Amiga], pitch period.Amiga) (period.Amiga, float64, error) {
	delta := mod.itDelta()
	if delta == 0 {
		return pitch, 1, nil
	}

	fixed := min(max(itAutoSlide(int64(pitch)<<8, -delta), 256), period.AmigaPeriodLimit(mod.settings.PC)<<8)
	whole := fixed >> 8
	return period.Amiga(whole), float64(whole<<8) / float64(fixed), nil
}

func converterVibrato[Pitch types.Period](mod *AutoVibratoModulator[Pitch], pitch Pitch) (Pitch, float64, error) {
	delta := mod.itDelta()
	if delta == 0 {
		return pitch, 1, nil
	}

	adjusted, err := mod.settings.PC.AddDelta(pitch, period.Delta(delta))
	ratio := float64(itAutoSlide(65536, delta)) / 65536
	return adjusted, ratio / itpitch.Fine(delta), err
}

func modPlugVibrato(mod *AutoVibratoModulator[period.Amiga], pitch period.Amiga) (period.Amiga, float64, error) {
	base := int64(mod.settings.SampleRate) * 1712 * 16
	delta := mod.keyed.wave * mod.keyed.depth / 256
	if pitch == 0 || delta == 0 || base < int64(pitch) {
		return pitch, 1, nil
	}

	direction := -1
	if delta < 0 {
		delta, direction = -delta, 1
	}

	steps := delta >> 8
	first := itpitch.CoarseFixed(direction * steps)
	second := itpitch.CoarseFixed(direction * (steps + 1))
	scale := first + (second-first)*int64((delta>>2)&63)/64
	fixed := max(1, int64(pitch)*scale/256)
	return pitch, float64(base*256/fixed) / float64(base/int64(pitch)), nil
}
