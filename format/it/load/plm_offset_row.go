package load

import (
	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/song"
)

type plmOffsetRow struct {
	layout.Row[period.Hertz]
	relative uint32
	lengths  *[256]int
}

func (row *plmOffsetRow) PlaybackChannelWithState(lane, key, instrument, _, _ int) song.ChannelData[volume.Volume] {
	if row.relative&(1<<lane) == 0 {
		return row.Row.PlaybackChannel(lane)
	}

	cell := row.Row[lane]
	if !cell.HasNote() && key > 0 && key < 120 {
		cell.What |= itfile.ChannelDataFlagNote
		cell.Note = itfile.Note(key)
	}

	if cell.HasInstrument() {
		instrument = cell.GetInstrument()
	}

	if instrument <= 0 || instrument >= len(row.lengths) {
		return cell
	}

	position := int(int64(row.lengths[instrument]) * int64(cell.EffectParameter) / 256)
	return sampleStartCell{Data: cell, start: true, position: position}
}
