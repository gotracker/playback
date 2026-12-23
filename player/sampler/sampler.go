package sampler

import (
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/output"
	"github.com/gotracker/playback/player/render"
)

// Sampler is a container of sampler/mixer settings.
//
// Concurrency and ownership:
//   - OnGenerate and OnStereo run synchronously. OnGenerate receives independent
//     premix data unless ReusePremix is true. Reused data, including metadata,
//     belongs to the machine and must be consumed or copied during the callback.
//   - OnStereo requires Stereo and nil OnGenerate. It receives the row and the
//     final, mastered bus. Copy or swap out Frames before asynchronous use.
//   - Mixer should be configured before playback starts; do not mutate it while playback or callbacks run.
//   - External goroutines must not race with Sampler state (SampleRate, StereoSeparation, Mixer).
type Sampler struct {
	SampleRate         int
	RenderPeriodFrames int
	BaseClockRate      frequency.Frequency
	OnGenerate         func(premix *output.PremixData)
	ReusePremix        bool
	OnStereo           func(render.RowRender, *mixing.StereoMixer)
	OnSpeakers         func(render.RowRender, []volume.Volume)
	Headphones         bool
	BassFeed           bool
	StereoSeparation   float32

	// Stereo opts into direct, built-in stereo mixing. Set OnGenerate to nil
	// and consume Stereo.Frames before the next Render on this sampler.
	Stereo  *mixing.StereoMixer
	Workers *mixing.VoiceWorkers

	mixer mixing.Mixer
}

// NewSampler returns a new sampler object based on the input settings
func NewSampler(samplesPerSec, channels int, stereoSeparation float32, onGenerate func(premix *output.PremixData)) *Sampler {
	s := Sampler{
		SampleRate: samplesPerSec,
		OnGenerate: onGenerate,
		mixer: mixing.Mixer{
			Channels: channels,
		},
		StereoSeparation: stereoSeparation,
	}
	return &s
}

// Mixer returns a pointer to the current mixer object
func (s *Sampler) Mixer() *mixing.Mixer {
	return &s.mixer
}

// MixerConfig returns a copy of the current mixer settings without exposing mutability.
func (s *Sampler) MixerConfig() mixing.Mixer {
	return mixing.Mixer{Channels: s.mixer.Channels, DisableBlockVoices: s.mixer.DisableBlockVoices}
}

// GetPanMixer returns the panning mixer that can generate a matrix
// based on input pan value
func (s *Sampler) GetPanMixer() mixing.PanMixer {
	return mixing.GetPanMixer(s.mixer.Channels)
}
