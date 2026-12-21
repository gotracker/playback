package channel

import (
	"fmt"

	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/voice/types"
)

// Tremolo defines a tremolo effect
type Tremolo ChannelCommand // 'R'

func (e Tremolo) String() string {
	return fmt.Sprintf("R%0.2x", DataEffect(e))
}

func (e Tremolo) Tick(ch index.Channel, m machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], tick int) error {
	mem, err := machine.GetChannelMemory[*Memory](m, ch)
	if err != nil {
		return err
	}

	x, y := mem.Tremolo(DataEffect(e))
	if speed, apply := mem.oscillatorTick(tick, x); apply {
		return withOscillatorDo(ch, m, speed, 127, machine.OscillatorTremolo, func(value float32) error {
			base, err := m.GetChannelVolume(ch)
			if err != nil {
				return err
			}

			if base == 0 {
				return m.SetChannelVolumeDelta(ch, 0)
			}

			divisor := 64
			if mem.FT2Waveforms() {
				divisor = 32
			}

			return m.SetChannelVolumeDelta(ch, types.VolumeDelta(int(value)*int(y)*4/divisor)/4)
		})
	}

	return nil
}

func (e Tremolo) TraceData() string {
	return e.String()
}
