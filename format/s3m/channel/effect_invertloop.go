package channel

import (
	"fmt"

	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

type invertLoop uint8

func (e invertLoop) String() string    { return fmt.Sprintf("EF%X", byte(e)) }
func (e invertLoop) TraceData() string { return e.String() }

func (e invertLoop) RowStart(ch index.Channel, m machine.Machine[period.Amiga, volume.Volume, volume.FineVolume, volume.Volume, panning.Panning]) error {
	mem, err := machine.GetChannelMemory[*Memory](m, ch)
	if err != nil {
		return err
	}

	mem.invertSpeed, mem.invertStart = uint8(e), true
	return nil
}

func (m *Memory) InvertMODLoop(tick int, samples []byte) {
	start := m.invertStart
	m.invertStart = false
	if m.invertSpeed == 0 || len(samples) == 0 || tick == 0 && !start {
		return
	}

	m.invertDelay += [...]int{0, 5, 6, 7, 8, 10, 11, 13, 16, 19, 22, 26, 32, 43, 64, 128}[m.invertSpeed]
	if m.invertDelay >= 128 {
		m.invertDelay = 0
		m.invertOffset = (m.invertOffset + 1) % len(samples)
		samples[m.invertOffset] = ^samples[m.invertOffset]
	}
}
