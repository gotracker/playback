package pcm

import (
	"errors"
	"math"

	"github.com/gotracker/playback/mixing/volume"
)

type StreamConfig struct {
	PageFrames int
	Pages      int
}

func (cfg StreamConfig) normalize(length, channels int) (StreamConfig, error) {
	if cfg.PageFrames == 0 {
		cfg.PageFrames = 4096
	}

	if cfg.Pages == 0 {
		cfg.Pages = 4
	}

	if length <= 0 || channels < 1 || channels > len(volume.StaticMatrix{}) || cfg.PageFrames < 1 || cfg.Pages < 2 {
		return StreamConfig{}, errors.New("invalid sample or stream dimensions")
	}

	cfg.PageFrames = min(cfg.PageFrames, length)
	cfg.Pages = min(cfg.Pages, max(2, 1+(length-1)/cfg.PageFrames))
	if cfg.Pages > math.MaxInt/64 || cfg.PageFrames > math.MaxInt/32/(cfg.Pages+1) {
		return StreamConfig{}, ErrIndexOutOfRange
	}

	return cfg, nil
}
