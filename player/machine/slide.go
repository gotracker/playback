package machine

import "fmt"

type slideFMA[Value any] interface {
	FMA(multiplier, add float32) Value
}

type VolumeFMA[TVolume Volume] interface {
	slideFMA[TVolume]
}

type PanningFMA[TPanning Panning] interface {
	slideFMA[TPanning]
}

func slideValue[Value interface{ IsInvalid() bool }](current Value, multiplier, add float32, name string) (Value, error) {
	operation, ok := any(current).(slideFMA[Value])
	if !ok {
		return current, fmt.Errorf("could not determine FMA interface for %s",
			name)
	}

	next := operation.FMA(multiplier, add)
	if next.IsInvalid() {
		return current, fmt.Errorf("%s out of range: %v",
			name,
			next)
	}

	return next, nil
}
