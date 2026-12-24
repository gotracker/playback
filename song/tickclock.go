package song

import "math/bits"

type TickClock struct {
	remainder      uint64
	swingRemainder uint64
	divisor        uint64
}

func scaleUnits(units, multiplier, remainder, divisor uint64) (uint64, uint64) {
	high, low := bits.Mul64(units, multiplier)
	low, carry := bits.Add64(low, remainder, 0)
	return bits.Div64(high+carry, low, divisor)
}

func (clock *TickClock) frames(units, divisor uint64) int {
	if clock.divisor != divisor && clock.divisor > 0 {
		clock.remainder, _ = scaleUnits(clock.remainder, divisor, 0, clock.divisor)
	}

	clock.divisor = divisor
	units += clock.remainder
	clock.remainder = units % divisor
	return max(1, int(units/divisor))
}
