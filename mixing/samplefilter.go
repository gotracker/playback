package mixing

import "github.com/gotracker/playback/mixing/volume"

// SampleFilter is the channel filter applied before routing.
type SampleFilter interface {
	ApplyFilter(volume.Matrix) volume.Matrix
}
