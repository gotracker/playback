package mixing

type ST3Clock struct {
	clock         int
	tickRemainder int64
}

func NewST3Clock(card *CardDAC) ST3Clock {
	if card != nil {
		return ST3Clock{clock: card.clock / card.divisor}
	}

	return ST3Clock{clock: 22000}
}

func (timer *ST3Clock) TickSamples(rate, bpm int) int {
	period := timer.clock * 125 / (max(1, bpm) * 50)
	total := int64(period)*int64(rate) + timer.tickRemainder
	timer.tickRemainder = total % int64(timer.clock)
	return int(total / int64(timer.clock))
}
