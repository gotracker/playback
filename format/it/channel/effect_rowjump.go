package channel

import (
	"fmt"

	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

// RowJump defines a row jump effect
type RowJump[TPeriod period.Period] DataEffect // 'C'

func (e RowJump[TPeriod]) String() string {
	return fmt.Sprintf("C%0.2x", DataEffect(e))
}

func (e RowJump[TPeriod]) RowEnd(ch index.Channel, m machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]) error {
	row, _ := machine.ExtendedParameter(m, ch, int(e), 1)
	if row > int(^index.Row(0)) {
		return nil
	}

	return m.SetRow(index.Row(row), true)
}

func (e RowJump[TPeriod]) TraceData() string {
	return e.String()
}
