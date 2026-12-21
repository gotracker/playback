package playback

import (
	"fmt"

	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/oscillator"
	"github.com/gotracker/playback/voice/types"
)

type Panbrello[Pitch period.Period, Global, Mix, Level song.Volume, Pan song.Panning] struct {
	Command byte
	Param   byte
	Speed   byte
	Depth   byte
}

func (effect Panbrello[Pitch, Global, Mix, Level, Pan]) String() string {
	return fmt.Sprintf("%c%02x", effect.Command, effect.Param)
}

func (effect Panbrello[Pitch, Global, Mix, Level, Pan]) TraceData() string { return effect.String() }

func (effect Panbrello[Pitch, Global, Mix, Level, Pan]) RowStart(ch index.Channel, player machine.Machine[Pitch, Global, Mix, Level, Pan]) error {
	if effect.Command != 'Y' {
		return player.SetChannelOscillatorWaveform(ch, machine.OscillatorPanbrello, oscillator.WaveTableSelect(effect.Param&7))
	}

	return nil
}

func (effect Panbrello[Pitch, Global, Mix, Level, Pan]) Tick(ch index.Channel, player machine.Machine[Pitch, Global, Mix, Level, Pan], tick int) error {
	if effect.Command != 'Y' {
		return nil
	}

	wave, err := player.GetNextChannelWavetableValue(ch, int(effect.Speed), 127, machine.OscillatorPanbrello)
	if err != nil {
		return err
	}

	return player.SetChannelPanningDelta(ch, types.PanDelta((int(wave)*int(effect.Depth)+2)/8))
}

func (effect Panbrello[Pitch, Global, Mix, Level, Pan]) RowEnd(ch index.Channel, player machine.Machine[Pitch, Global, Mix, Level, Pan]) error {
	return player.SetChannelPanningDelta(ch, 0)
}
