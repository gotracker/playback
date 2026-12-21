package synth

import (
	"fmt"
	"math"
	"slices"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

type Generator func(channel int, pos sampling.Pos) volume.Volume

type Source struct {
	channels int
	generate Generator
}

func NewProcedural(channels int, generate Generator) (*Source, error) {
	if channels != 1 && channels != 2 && channels != 4 {
		return nil, fmt.Errorf("unsupported synth channel count: %d", channels)
	}

	if generate == nil {
		return nil, fmt.Errorf("missing synth generator")
	}

	return &Source{channels: channels, generate: generate}, nil
}

func NewWavetable(tables ...[]volume.Volume) (*Source, error) {
	var waves [4][]volume.Volume
	source, err := NewProcedural(len(tables), func(channel int, pos sampling.Pos) volume.Volume {
		wave := waves[channel]
		phase := float64(pos.Frac)
		index := (phase - math.Floor(phase)) * float64(len(wave))
		if index >= float64(len(wave)) {
			index = 0
		}

		base := int(index)
		next := base + 1
		if next == len(wave) {
			next = 0
		}

		return wave[base] + volume.Volume(index-float64(base))*(wave[next]-wave[base])
	})
	if err != nil {
		return nil, err
	}

	for channel, wave := range tables {
		if len(wave) == 0 {
			return nil, fmt.Errorf("empty wavetable for channel %d",
				channel)
		}

		waves[channel] = slices.Clone(wave)
	}
	return source, nil
}

func (src *Source) GetSample(pos sampling.Pos) volume.Matrix {
	sample := volume.Matrix{Channels: src.channels}
	for channel := range src.channels {
		sample.Set(channel, src.generate(channel, pos))
	}

	return sample.Apply(1)
}

func (src *Source) SupportsMono() bool { return src.channels == 1 }
func (src *Source) BlockChannels() int { return src.channels }

func (src *Source) PrepareMonoVoice() (mixing.MonoSource, mixing.MonoStage, bool) {
	return src, mixing.MonoStage{Gain: 1}, src.SupportsMono()
}

func (src *Source) PrepareBlockVoice() (mixing.BlockSource, mixing.BlockStage, bool) {
	return src, mixing.BlockStage{Gain: 1}, src.channels > 1
}

func (src *Source) RenderMono(dst []volume.Volume, pos sampling.Pos, step float32) sampling.Pos {
	return src.render(pos, sampling.NewIncrement(float64(step)), dst)
}

func (src *Source) RenderStereo(left, right []volume.Volume, pos sampling.Pos, step float32) sampling.Pos {
	return src.render(pos, sampling.NewIncrement(float64(step)), left, right)
}

func (src *Source) RenderQuad(dst [4][]volume.Volume, pos sampling.Pos, step float32) sampling.Pos {
	return src.render(pos, sampling.NewIncrement(float64(step)), dst[:]...)
}

func (src *Source) RenderFixed(pos sampling.Pos, step sampling.Increment, dst [4][]volume.Volume) sampling.Pos {
	return src.render(pos, step, dst[:src.channels]...)
}

func (src *Source) render(pos sampling.Pos, step sampling.Increment, lanes ...[]volume.Volume) sampling.Pos {
	for idx := range lanes[0] {
		for channel, lane := range lanes {
			lane[idx] = src.generate(channel, pos)
		}

		pos.Advance(step)
	}

	return pos
}
