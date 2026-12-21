package channel

import (
	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

func (m *Memory) oscillatorTick(tick int, speed DataEffect) (int, bool) {
	if tick == 0 {
		return 0, !m.IsProTracker()
	}

	return int(speed), true
}

func withOscillatorDo(ch index.Channel, m machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], speed int, depth float32, osc machine.Oscillator, fn func(value float32) error) error {
	value, err := m.GetNextChannelWavetableValue(ch, speed, depth, osc)
	if err != nil {
		return err
	}

	return fn(value)
}

func doArpeggio(ch index.Channel, m machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], tick int, arpSemitoneADelta, arpSemitoneBDelta int8) error {
	switch tick % 3 {
	case 0:
		fallthrough
	default:
		return m.DoChannelArpeggio(ch, 0)
	case 1:
		return m.DoChannelArpeggio(ch, arpSemitoneADelta)
	case 2:
		return m.DoChannelArpeggio(ch, arpSemitoneBDelta)
	}
}
