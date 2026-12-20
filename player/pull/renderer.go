package pull

import (
	"errors"
	"io"
	"sync/atomic"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
)

var ErrInUse = errors.New("pull: renderer already in use")

type Ticker interface {
	Tick(*sampler.Sampler) error
}

type Renderer struct {
	source    Ticker
	output    *sampler.Sampler
	pending   []mixing.StereoFrame
	owned     atomic.Bool
	stopped   atomic.Bool
	sourceEnd error
	end       error
	host      automation
}

func New(source Ticker, output *sampler.Sampler) (*Renderer, error) {
	if source == nil || output == nil || output.SampleRate <= 0 || output.Mixer().Channels != 2 ||
		output.Stereo == nil || output.OnGenerate != nil || output.OnStereo != nil {
		return nil, errors.New("pull requires a ticker and a direct stereo sampler without callbacks")
	}

	renderer := &Renderer{source: source, output: output}
	renderer.host.incoming = make(chan Command, CommandCapacity)
	renderer.host.gain.value = 1
	return renderer, nil
}

func (r *Renderer) Render(dst []mixing.StereoFrame) (int, error) {
	if !r.owned.CompareAndSwap(false, true) {
		clear(dst)
		return 0, ErrInUse
	}

	defer r.owned.Store(false)
	count, err := r.render(dst)
	if err != nil {
		r.stopped.Store(true)
	}

	return count, err
}

func (r *Renderer) render(dst []mixing.StereoFrame) (int, error) {
	written := 0
	for written < len(dst) {
		if len(r.pending) == 0 && r.end == nil {
			if r.sourceEnd == nil {
				r.sourceEnd = r.source.Tick(r.output)
			}

			if r.sourceEnd == nil || (errors.Is(r.sourceEnd, song.ErrStopSong) && r.output.Stereo.Drain()) {
				r.pending = r.output.Stereo.Frames
				if len(r.pending) == 0 {
					r.end = io.ErrNoProgress
				}
			} else {
				r.end = r.sourceEnd
			}
		}

		if r.end != nil {
			clear(dst[written:])
			return written, r.end
		}

		count := min(len(dst)-written, len(r.pending), BlockFrames)
		r.host.render(dst[written:written+count], r.pending[:count])
		r.pending = r.pending[count:]
		written += count
	}

	return written, nil
}
