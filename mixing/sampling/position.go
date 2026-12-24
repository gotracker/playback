package sampling

import (
	"math"
	"math/bits"
)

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
	Pos  int
	Frac float32

	increment      Increment
	low            uint8
	turnStart      int
	turnEnd        int
	itTurn         bool
	imprecise      bool
	xmTurn         bool
	NearestAtUnity bool
	TrackLoopStep  bool
	reverse        bool
	reverseLoop    bool
	wrapped        bool
	lowHold        uint32
}

func (p Pos) WithIncrement(step Increment) Pos {
	p.increment = step
	return p
}

func (p Pos) PreviousForwardFrame() int {
	return p.Pos + int((int64(p.Phase())-int64(p.increment))>>32)
}

func (p Pos) UseNearest() bool {
	return p.NearestAtUnity && p.increment == unit
}

func (p Pos) IsReverse() bool { return p.reverse }

func (p *Pos) SetReverse(reverse bool) {
	if p.reverse == reverse {
		return
	}

	if !reverse && p.reverseLoop {
		if p.wrapped {
			p.Pos += p.turnEnd - p.turnStart
		}

		p.SetPingPong(0, 0, false)
	}

	if p.lowHold != 0 {
		p.SetPhase(p.lowHold)
		p.lowHold = 0
	}

	p.reverse = reverse
}

func (p *Pos) SetReverseLoop(begin, end int) {
	if !p.reverse || begin < 0 || end <= begin || p.Pos < begin {
		return
	}

	if !p.reverseLoop || p.turnStart != begin || p.turnEnd != end {
		p.wrapped = false
	}

	p.turnStart, p.turnEnd = begin, end
	p.reverseLoop = true
	if p.Pos >= end {
		p.wrapped = true
		p.Pos = begin + (p.Pos-begin)%(end-begin)
	}
}

func (p *Pos) SetPingPong(begin, end int, it bool) {
	p.SetPingPongMode(begin, end, it, false)
}

func (p *Pos) SetPingPongMode(begin, end int, it, imprecise bool) {
	p.xmTurn = false
	if p.reverseLoop {
		p.reverseLoop = false
		p.wrapped = false
		p.turnStart, p.turnEnd = 0, 0
	}

	if begin != p.turnStart || end != p.turnEnd || it != p.itTurn || imprecise != p.imprecise {
		p.turnStart, p.turnEnd, p.itTurn, p.reverse = begin, end, it, false
		p.imprecise = imprecise
		p.wrapped = false
		p.lowHold = 0
	}
}

func (p *Pos) UseXMPingPong() {
	p.xmTurn = p.turnEnd > p.turnStart && !p.itTurn && !p.imprecise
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

func (p Pos) pingPongCycle() (returnFrame, cycle int) {
	length := p.turnEnd - p.turnStart
	returnFrame = 2*length - 1
	if p.itTurn {
		returnFrame--
	}

	cycle = returnFrame
	if !p.itTurn || length < 4 {
		cycle++
	}

	return returnFrame, cycle
}

func (p Pos) InterpolationPosition() (int, float32) {
	if !p.wrapped {
		return p.Pos, p.Frac
	}

	if p.reverseLoop {
		return p.Pos + (p.turnEnd - p.turnStart), p.Frac
	}

	returnFrame, cycle := p.pingPongCycle()
	if !p.reverse {
		return p.Pos + cycle, p.Frac
	}

	p.reflect(2*p.turnStart + returnFrame)
	if p.lowHold != 0 {
		p.SetPhase(p.lowHold)
	}

	return p.Pos, p.Frac
}

// Add increments the internal position values by the specified amount
func (p *Pos) Add(amt float32) {
	p.Advance(NewIncrement(float64(amt)))
}

func (p Pos) EndFrame(end int, step Increment, frames int) int {
	if step <= 0 || frames <= 0 || p.Pos < 0 || p.Pos >= end {
		return 0
	}

	whole, phase := uint64(end-1-p.Pos), ^p.Phase()
	if p.reverse {
		whole, phase = uint64(p.Pos), p.Phase()
	}

	high, low := whole>>32, whole<<32|uint64(phase)
	var last uint64
	if high == 0 {
		last = low / uint64(step)
	} else if high < uint64(step) {
		last, _ = bits.Div64(high, low, uint64(step))
	} else {
		return 0
	}

	if last >= uint64(frames) {
		return 0
	}

	return int(last) + 1
}

func (p Pos) ForwardSpan(step Increment, frames int) (Pos, bool) {
	if frames <= 0 || p.reverse || p.turnEnd > p.turnStart || step < 0 || step > math.MaxInt64/Increment(frames) {
		return p, false
	}

	start := p.Pos
	p.Advance(step * Increment(frames))
	return p, p.Pos >= start
}

func (p *Pos) Advance(amt Increment) {
	frames, fraction := int(amt>>32), int64(uint32(amt))
	if p.reverse {
		frames, fraction = -frames, -fraction
	}

	phase := int64(p.Phase()) + fraction - int64(p.lowHold)
	p.lowHold = 0
	p.Pos += frames + int(phase>>32)
	p.SetPhase(uint32(phase))
	if p.turnEnd <= p.turnStart || p.Pos < p.turnEnd && (p.Pos >= p.turnStart || !p.reverse && amt >= 0) {
		return
	}

	length := p.turnEnd - p.turnStart
	if p.reverseLoop {
		p.wrapped = true
		distance := (p.Pos - p.turnStart) % length
		if distance < 0 {
			distance += length
		}

		p.Pos = p.turnStart + distance
		return
	}

	if length == 1 {
		p.Pos = p.turnStart
		p.SetPhase(0)
		return
	}

	if p.xmTurn || p.imprecise {
		p.trackerTurn()
		return
	}

	p.wrapped = true
	returnFrame, cycle := p.pingPongCycle()
	if p.reverse {
		p.reflect(2*p.turnStart + returnFrame)
	}

	distance := (p.Pos - p.turnStart) % cycle
	if distance < 0 {
		distance += cycle
	}

	p.Pos = p.turnStart + distance
	p.reverse = distance >= length
	if p.reverse {
		if distance == returnFrame {
			p.Pos = p.turnStart
			p.lowHold = p.Phase()
			p.SetPhase(0)
		} else {
			p.reflect(2*p.turnStart + returnFrame)
		}
	}
}

func (p *Pos) trackerTurn() {
	if p.Pos < p.turnStart {
		p.reflect(2 * p.turnStart)
		if p.Pos >= (p.turnStart+p.turnEnd)/2 {
			p.Pos = p.turnStart
			p.SetPhase(0)
		}

		p.reverse = false
		return
	}

	if p.xmTurn {
		if p.Pos-p.turnEnd < p.turnEnd-p.turnStart {
			p.reflect(2 * p.turnEnd)
		} else {
			p.Pos = p.turnStart
			p.SetPhase(0)
		}

		p.reverse = true
		return
	}

	phase := p.Phase()
	p.Pos = 2*p.turnEnd - p.Pos
	if phase == 0 {
		p.Pos--
	}

	p.SetPhase(-phase)
	if p.Pos <= p.turnStart || p.Pos >= p.turnEnd {
		p.Pos = p.turnEnd - 1
		if p.itTurn {
			p.Pos--
		}
	}

	p.reverse = true
}
