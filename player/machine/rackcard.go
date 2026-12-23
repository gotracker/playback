package machine

import (
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/voice/mixer"
)

type rackCard struct {
	master, lastGain volume.Volume
	audio            settings.Playback
	bus              mixing.StereoMixer
	offset           mixing.SampleOffsets
	effects          echoSlots
	fm               opl2Synth
	buffer           mixer.Buffer
}
