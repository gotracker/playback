package song

import (
	"math/big"
	"math/bits"
)

type TickClock struct {
	remainder      uint64
	swingRemainder uint64
	divisor        uint64
	scale          uint64
	fraction       big.Rat
}

func scaleUnits(units, multiplier, remainder, divisor uint64) (uint64, uint64) {
	high, low := bits.Mul64(units, multiplier)
	low, carry := bits.Add64(low, remainder, 0)
	return bits.Div64(high+carry, low, divisor)
}

func (clock *TickClock) setDivisor(divisor, scale uint64) {
	if clock.divisor == divisor && clock.scale == scale {
		return
	}

	if clock.divisor != 0 {
		var previous, current, carry, factor big.Int
		previous.Mul(previous.SetUint64(clock.divisor), factor.SetUint64(clock.scale))
		current.Mul(current.SetUint64(divisor), factor.SetUint64(scale))
		carry.Mul(carry.SetUint64(clock.remainder), factor.SetUint64(clock.scale))
		carry.Add(&carry, factor.SetUint64(clock.swingRemainder))

		var ratio big.Rat
		clock.fraction.Add(&clock.fraction, ratio.SetInt(&carry))
		clock.fraction.Mul(&clock.fraction, ratio.SetFrac(&current, &previous))
		carry.Quo(clock.fraction.Num(), clock.fraction.Denom())
		clock.fraction.Sub(&clock.fraction, ratio.SetInt(&carry))

		var rest big.Int
		carry.QuoRem(&carry, factor.SetUint64(scale), &rest)
		clock.remainder, clock.swingRemainder = carry.Uint64(), rest.Uint64()
	}

	clock.divisor, clock.scale = divisor, scale
}

func (clock *TickClock) frames(units uint64) int {
	units += clock.remainder
	clock.remainder = units % clock.divisor
	return max(1, int(units/clock.divisor))
}
