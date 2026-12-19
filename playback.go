package playback

import (
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/player/sampler"
)

// Playback is an interface for rendering a song to output data
type Playback interface {
	Configure([]feature.Feature) error

	// Tick is a convenience for Advance+Render; sampler must be non-nil.
	Tick(s *sampler.Sampler) error

	// Advance prepares one tick without rendering audio, starting at tick zero.
	// It returns song.ErrStopSong after the final playable tick, or immediately
	// if playback starts at the exclusive play-until position.
	Advance() error

	// Render produces audio for the current state using the provided sampler.
	Render(s *sampler.Sampler) error

	GetNumOrders() int
	CanOrderLoop() bool
	GetName() string
}
