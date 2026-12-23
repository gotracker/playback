package period

// Period is an interface that defines a sampler period
type Period interface {
	IsInvalid() bool
}

type Hertz uint32

func (pitch Hertz) ITZeroSpeedPorta(target Hertz) Hertz {
	return max(pitch, target)
}

func (pitch Hertz) IsInvalid() bool {
	return pitch == 0
}
