package pull

import (
	"errors"
	"math"
)

const CommandCapacity = 64

var (
	ErrQueueFull      = errors.New("pull: command queue full")
	ErrInvalidCommand = errors.New("pull: invalid host parameter or value")
)

type Parameter uint8

const (
	Gain Parameter = iota
	Balance
)

type Command struct {
	Frame      uint64
	Parameter  Parameter
	Value      float32
	RampFrames uint32
}

func (command Command) valid() bool {
	switch command.Parameter {
	case Gain:
		return command.Value >= 0 && command.Value <= math.MaxFloat32
	case Balance:
		return command.Value >= -1 && command.Value <= 1
	default:
		return false
	}
}
