package song

type TickClock struct {
	remainder float64
	divisor   float64
}

func (clock *TickClock) frames(units, divisor float64) int {
	if clock.divisor != divisor {
		if clock.divisor > 0 {
			clock.remainder *= divisor / clock.divisor
		}

		clock.divisor = divisor
	}

	units += clock.remainder
	count := max(1, int(units/divisor))
	clock.remainder = max(0, units-float64(count)*divisor)
	return count
}
