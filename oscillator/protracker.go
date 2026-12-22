package oscillator

import (
	"github.com/gotracker/playback/voice/oscillator"
)

var (
	protrackerSineTable = [32]int8{
		0, 12, 25, 37, 49, 60, 71, 81, 90, 98, 106, 112, 117, 122, 125, 126,
		127, 126, 125, 122, 117, 112, 106, 98, 90, 81, 71, 60, 49, 37, 25, 12,
	}
	protrackerRandomTable = [64]int8{
		98, -127, -43, 88, 102, 41, -65, -94, 125, 20, -71, -86, -70, -32, -16, -96,
		17, 72, 107, -5, 116, -69, -62, -40, 10, -61, 65, 109, -18, -38, -13, -76,
		-23, 88, 21, -94, 8, 106, 21, -112, 6, 109, 20, -88, -30, 9, -127, 118,
		42, -34, 89, -4, -51, -72, 21, -29, 112, 123, 84, -101, -92, 98, -54, -95,
	}
)

// GetProtrackerSine returns the sine value for a particular position using the
// Protracker-compliant half-period sine table
func GetProtrackerSine(pos int) float32 {
	sin := float32(protrackerSineTable[pos&31]) / 127
	if pos&32 != 0 {
		return -sin
	}
	return sin
}

func FT2AutoWave(shape, phase uint8) (int, uint8) {
	switch oscillator.WaveTableSelect(shape) {
	case WaveTableSelectSquareRetrigger:
		if phase < 128 {
			return -64, phase
		}

		return 64, phase
	case WaveTableSelectSawtoothRetrigger:
		return (64-int(phase)/2)&127 - 64, phase
	case WaveTableSelectInverseSawtoothRetrigger:
		return (64+int(phase)/2)&127 - 64, phase
	case WaveTableSelectRandomRetrigger:
		return int(protrackerRandomTable[phase&63]), phase + 1
	default:
		return -int(impulseSineTable[phase]), phase
	}
}

// protrackerOscillator is an oscillator using the protracker sine table
type protrackerOscillator struct {
	Table oscillator.WaveTableSelect
	Pos   int8
}

// NewProtrackerOscillator creates a new Protracker-compatible oscillator
func NewProtrackerOscillator() oscillator.Oscillator {
	return &protrackerOscillator{}
}

type modPlugVibrato struct {
	protrackerOscillator
	oldEffects bool
}

func NewModPlugVibrato(oldEffects bool) oscillator.Oscillator {
	wave := &modPlugVibrato{oldEffects: oldEffects}
	wave.HardReset()
	return wave
}

func (wave modPlugVibrato) Clone() oscillator.Oscillator { return &wave }

func (wave *modPlugVibrato) Reset() {
	if wave.Table <= WaveTableSelectRandomRetrigger {
		wave.HardReset()
	}
}

func (wave *modPlugVibrato) HardReset() {
	wave.Pos = 16
	if wave.oldEffects {
		wave.Pos = 0
	}
}

func (wave *modPlugVibrato) NextWave(speed int, depth float32) float32 {
	if !wave.oldEffects {
		depth = -depth
	}

	value := wave.GetWave(127) * depth / 128
	wave.Advance(speed)
	return value
}

type protrackerPanbrello struct {
	protrackerOscillator
}

func NewProtrackerPanbrello() oscillator.Oscillator { return &protrackerPanbrello{} }

func (osc protrackerPanbrello) Clone() oscillator.Oscillator { return &osc }

func (osc *protrackerPanbrello) NextWave(speed int, depth float32) float32 {
	wave := osc.protrackerOscillator
	wave.Pos = int8((int(uint8(osc.Pos)) + 16) >> 2)
	osc.Pos += int8(speed)
	return wave.GetWave(depth)
}

func (o protrackerOscillator) Clone() oscillator.Oscillator {
	return &o
}

// GetWave returns the wave amplitude for the current position
func (o protrackerOscillator) GetWave(depth float32) float32 {
	pos := int(o.Pos) & 63
	var wave int
	switch o.Table {
	case WaveTableSelectSineRetrigger, WaveTableSelectSineContinue:
		wave = int(protrackerSineTable[pos&31])
		if pos >= 32 {
			wave = -wave
		}

	case WaveTableSelectSawtoothRetrigger, WaveTableSelectSawtoothContinue, WaveTableSelectInverseSawtoothRetrigger:
		wave = -4 * pos
		if pos >= 32 {
			wave += 255
		}

		if o.Table == WaveTableSelectInverseSawtoothRetrigger {
			wave = -wave
		}

	case WaveTableSelectSquareRetrigger, WaveTableSelectSquareContinue:
		wave = 127
		if pos >= 32 {
			wave = -wave
		}

	case WaveTableSelectRandomRetrigger, WaveTableSelectRandomContinue:
		wave = int(protrackerRandomTable[pos])
	}

	return float32(wave) * depth / 127
}

func (o protrackerOscillator) FT2Ramp(depth float32, vibrato oscillator.Oscillator) float32 {
	if vibrato == nil {
		return -o.GetWave(depth)
	}

	ramp := int(o.Pos&31) * 4
	if source, ok := vibrato.(*protrackerOscillator); ok && source.Pos&32 != 0 {
		ramp = 127 - ramp
	}

	if o.Pos&32 != 0 {
		ramp = -ramp
	}

	return float32(ramp) * depth / 127
}

// Advance advances the oscillator position by the specified amount
func (o *protrackerOscillator) Advance(speed int) {
	o.Pos = int8((int(o.Pos) + speed) & 63)
}

// SetWaveform sets the waveform for the current oscillator
func (o *protrackerOscillator) SetWaveform(table oscillator.WaveTableSelect) {
	o.Table = table
}

func (o protrackerOscillator) GetWaveform() oscillator.WaveTableSelect {
	return o.Table
}

// Reset resets the position of the oscillator
func (o *protrackerOscillator) Reset() {
	o.reset(false)
}

// HardReset resets the position of the oscillator regardless of how the wavetable operates
func (o *protrackerOscillator) HardReset() {
	o.reset(true)
}

func (o *protrackerOscillator) reset(hard bool) {
	doReset := hard
	switch o.Table {
	case WaveTableSelectSineRetrigger, WaveTableSelectSawtoothRetrigger, WaveTableSelectSquareRetrigger, WaveTableSelectRandomRetrigger:
		doReset = true
	}

	if doReset {
		o.Pos = 0
	}
}
