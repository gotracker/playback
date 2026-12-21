package sampling

type Increment int64

const unit = 1 << 32

func NewIncrement(ratio float64) Increment {
	return Increment(ratio * unit)
}

func (step Increment) Ratio() float64 {
	return float64(step) / unit
}

// Pos stores the integer and fractional portions of a position within a sample
type Pos struct {
	Pos       int
	Frac      float32
	low       uint8
	turnStart int
	turnEnd   int
	itTurn    bool
	reverse   bool
}

func (p *Pos) SetPingPong(begin, end int, it bool) {
	if begin != p.turnStart || end != p.turnEnd || it != p.itTurn {
		p.turnStart, p.turnEnd, p.itTurn, p.reverse = begin, end, it, false
	}
}

func (p Pos) Phase() uint32 {
	return uint32(p.Frac*unit) | uint32(p.low)
}

func (p *Pos) SetPhase(phase uint32) {
	p.Frac = float32(phase&0xffffff00) / unit
	p.low = uint8(phase)
}

func (p *Pos) reflect(base int) {
	phase := p.Phase()
	p.Pos = base - p.Pos
	if phase != 0 {
		p.Pos--
		p.SetPhase(-phase)
	}
}

// Add increments the internal position values by the specified amount
func (p *Pos) Add(amt float32) {
	p.Advance(NewIncrement(float64(amt)))
}

func (p *Pos) Advance(amt Increment) {
	if p.reverse {
		amt = -amt
	}

	phase := Increment(p.Phase()) + amt
	p.Pos += int(phase >> 32)
	p.SetPhase(uint32(phase))
	if p.turnEnd <= p.turnStart {
		return
	}

	if p.Pos >= p.turnEnd {
		p.reverse = true
		last := p.turnEnd - 1
		if p.itTurn {
			last--
		}

		p.reflect(p.turnEnd + last)
		if p.Pos < p.turnStart {
			p.Pos = p.turnStart
			p.SetPhase(0)
		}
	} else if amt < 0 && p.Pos < p.turnStart {
		p.reverse = false
		p.reflect(2 * p.turnStart)
		if p.Pos < p.turnStart || p.Pos >= (p.turnStart+p.turnEnd)/2 {
			p.Pos = p.turnStart
			p.SetPhase(0)
		}
	}
}
