package mixing

import "github.com/gotracker/playback/mixing/volume"

type speakerTap struct {
	card, lane, speaker int
	gain                volume.Volume
}
