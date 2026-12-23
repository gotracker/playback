package panning

import (
	"math"

	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/voice/types"
)

var (
	// DefaultPanningLeft is the default panning value for left channels
	DefaultPanningLeft = Panning(0x03)
	// DefaultPanning is the default panning value for unconfigured channels
	DefaultPanning = Panning(0x08)
	// DefaultPanningRight is the default panning value for right channels
	DefaultPanningRight = Panning(0x0C)

	MaxPanning = Panning(0x0F)
)

type Panning uint16

const (
	fineLeft  Panning = 256
	fineRight Panning = fineLeft + 256
	Surround  Panning = fineRight + 1
)

func FromMOD(value byte) Panning {
	if value == 255 {
		return fineRight
	}

	return fineLeft + Panning(value)
}

func FromColumn(value byte) Panning {
	return fineLeft + 4*(Panning(value)-128)
}

var (
	_ types.PanningInformationer[Panning] = Panning(0)
	_ types.PanningDeltaer[Panning]       = Panning(0)
)

func (p Panning) IsInvalid() bool {
	return p > MaxPanning && (p < fineLeft || p > Surround)
}

func (p Panning) ToPosition() panning.Position {
	if p == Surround {
		return panning.SurroundPosition
	}

	if p >= fineLeft {
		return panning.MakeStereoPosition(float32(p), float32(fineLeft), float32(fineRight))
	}

	return panning.MakeStereoPosition(float32(p), 0, 0x0F)
}

func (Panning) GetDefault() Panning {
	return DefaultPanning
}

func (Panning) GetMax() Panning {
	return MaxPanning
}

func (p Panning) FMA(multiplier, add float32) Panning {
	if p == Surround {
		return p
	}

	if p >= fineLeft {
		return fineLeft + Panning(min(max(math.FMA(float64(p-fineLeft), float64(multiplier), float64(add)), 0), 256))
	}

	return Panning(min(max(math.FMA(float64(p), float64(multiplier), float64(add)), 0), 0x0F))
}

func (p Panning) Fine() Panning {
	if p < fineLeft {
		return fineLeft + (p*256+8)/15
	}

	return p
}

func (p Panning) AddDelta(d types.PanDelta) Panning {
	if p == Surround {
		return p
	}

	if p >= fineLeft {
		return Panning(min(max(int(p)+int(d), int(fineLeft)), int(fineRight)))
	}

	return Panning(min(max(int16(p)+int16(d), 0), int16(MaxPanning)))
}

// PanningFromS3M returns a radian panning position from an S3M panning value
func PanningFromS3M(pos uint8) panning.Position {
	return Panning(pos).ToPosition()
}
