package load

import (
	"math"

	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
)

const ftmPitchUnits = 64

type ftmTick struct {
	levels [ftmChannels]byte
	pitch  [ftmChannels]uint16
	speed  byte
	bpm    uint16
	global byte
	cut    byte
	play   byte
}

func (event ftmTick) apply(player stmMachine) error {
	if event.speed != 0 {
		if err := player.SetTempo(int(event.speed)); err != nil {
			return err
		}
	}

	if event.bpm != 0 {
		if err := player.SetBPM(int(event.bpm)); err != nil {
			return err
		}
	}

	if event.global != 0 {
		if err := player.SetGlobalVolume(volume.Volume(event.global - 1)); err != nil {
			return err
		}
	}

	for lane, level := range event.levels {
		track := index.Channel(lane)
		if event.cut&(1<<lane) != 0 {
			if err := player.ChannelStop(track); err != nil {
				return err
			}
		} else if event.play&(1<<lane) != 0 {
			if err := player.DoChannelRetrigger(track, 0, false); err != nil {
				return err
			}
		}

		if pitch := event.pitch[lane]; pitch != 0 {
			const referenceRate = 8363
			base := player.ConvertToPeriod(channel.NoteFromS3MNote(amfPitch(36)))
			ratio := math.Exp2(-float64(pitch-1)/(12*ftmPitchUnits)) * referenceRate / ftmSampleRate
			if err := player.SetChannelPeriod(track, period.Amiga(math.Round(float64(base)*ratio))); err != nil {
				return err
			}
		}

		if level != 0 {
			if err := player.SlideChannelVolume(track, 0, float32(level-1)); err != nil {
				return err
			}
		}
	}

	return nil
}
