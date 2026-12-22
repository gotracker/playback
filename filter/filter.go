package filter

import (
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing/volume"
)

type Info struct {
	Slot   SlotMix
	Name   string
	Params any
	Saved  *SavedPlugin
}

type PluginID struct {
	Type, Unique [4]byte
}

type SavedPlugin struct {
	PluginID
	Shell, Version uint32
	Library        [64]byte
	Name           [32]byte
	Data           []byte
	Program        int32
}

type SlotMix struct {
	Flags, Mode, Gain uint8
	DryRatio          float32
	Output            uint32
}

// Filter is an interface to a filter
type Filter interface {
	Filter(volume.Matrix) volume.Matrix
	SetPlaybackRate(playbackRate frequency.Frequency)
	UpdateEnv(uint8)
	Clone() Filter
}

type finiteFilter struct {
	stage  Filter
	frames int
}

func WithTail(stage Filter, frames int) Filter {
	if stage == nil || frames <= 0 {
		return stage
	}

	return &finiteFilter{stage: stage, frames: frames}
}

func (f *finiteFilter) TailFrames() int                          { return f.frames }
func (f *finiteFilter) Filter(input volume.Matrix) volume.Matrix { return f.stage.Filter(input) }
func (f *finiteFilter) SetPlaybackRate(rate frequency.Frequency) { f.stage.SetPlaybackRate(rate) }
func (f *finiteFilter) UpdateEnv(value uint8)                    { f.stage.UpdateEnv(value) }
func (f *finiteFilter) Clone() Filter                            { return WithTail(f.stage.Clone(), f.frames) }

// Factory is a function type that builds a filter with an input parameter taking a value between 0 and 1
type Factory func(instrument frequency.Frequency) Filter
