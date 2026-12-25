package load

import (
	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/note"
)

type digiStop struct {
	channel.Data
}

func (digiStop) GetNote() note.Note { return note.StopNote{} }
