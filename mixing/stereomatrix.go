package mixing

import "github.com/gotracker/playback/mixing/volume"

// StereoMatrix maps a centered stereo pair into the stereo bus. The first
// index selects the output, the second selects the input. Gains may be negative.
type StereoMatrix [2][2]volume.Volume
