package channel

import (
	"fmt"

	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/voice/oscillator"
)

// SetVibratoWaveform defines a set vibrato waveform effect
type SetVibratoWaveform ChannelCommand // 'S3x'

func (e SetVibratoWaveform) String() string {
	return fmt.Sprintf("S%0.2x", DataEffect(e))
}

func (e SetVibratoWaveform) RowStart(ch index.Channel, m machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]) error {
	return setWaveform(ch, m, machine.OscillatorVibrato, oscillator.WaveTableSelect(e))
}

func setWaveform(ch index.Channel, m machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], which machine.Oscillator, selector oscillator.WaveTableSelect) error {
	mem, err := machine.GetChannelMemory[*Memory](m, ch)
	if err != nil {
		return err
	}

	if mem.FT2Waveforms() {
		return m.SetChannelOscillatorWaveform(ch, which, selector&7)
	}

	return m.SetChannelOscillatorWaveform(ch, which, selector&3)
}

func (e SetVibratoWaveform) TraceData() string {
	return e.String()
}
