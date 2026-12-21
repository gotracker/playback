package channel

import (
	"fmt"

	xmPanning "github.com/gotracker/playback/format/xm/panning"
	xmVolume "github.com/gotracker/playback/format/xm/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

type columnSlide[TPeriod period.Period] xmVolume.VolEffect

func (e columnSlide[TPeriod]) String() string    { return fmt.Sprintf("%02X", byte(e)) }
func (e columnSlide[TPeriod]) TraceData() string { return e.String() }

func (e columnSlide[TPeriod]) Tick(ch index.Channel, m machine.Machine[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning], tick int) error {
	command, amount := e>>4, float32(e&15)
	fine := command == 8 || command == 9
	if fine != (tick == 0) {
		return nil
	}

	switch command {
	case 0xd:
		if amount == 0 {
			return m.SlideChannelPan(ch, 0, 0)
		}

		return m.SlideChannelPan(ch, 1, -amount)
	case 0xe:
		return m.SlideChannelPan(ch, 1, amount)
	case 6, 8:
		amount = -amount
	}

	return m.SlideChannelVolume(ch, 1, amount)
}

func volumeEffectFactory[TPeriod period.Period](mem *Memory, v xmVolume.VolEffect) EffectXM {
	switch {
	case v <= 0x0f: // nothing
		return nil
	case v >= 0x10 && v <= 0x5f: // volume set - handled elsewhere
		// really should be v >= 0x10 && v <= 0x50
		return nil
	case v >= 0x60 && v <= 0x9f, v >= 0xd0 && v <= 0xef:
		if v&15 == 0 && v != 0xd0 {
			return nil
		}

		return columnSlide[TPeriod](v)
	case v >= 0xA0 && v <= 0xAf: // set vibrato speed
		mem.VibratoSpeed(DataEffect(v) & 0x0f)
		return nil
	case v >= 0xB0 && v <= 0xBf: // vibrato
		return Vibrato[TPeriod](DataEffect(v) & 0x0f)
	case v >= 0xC0 && v <= 0xCf: // set panning
		return SetCoarsePanPosition[TPeriod](v & 0x0f)
	case v >= 0xF0: // tone portamento
		return PortaToNote[TPeriod](v&0x0f) * 16
	}
	return UnhandledVolCommand[TPeriod]{Vol: v}
}
