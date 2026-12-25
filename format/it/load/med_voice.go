package load

import (
	itPanning "github.com/gotracker/playback/format/it/panning"
	itVoice "github.com/gotracker/playback/format/it/voice"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/voice"
)

type medRenderVoice = voice.RenderVoice[period.Hertz, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]

type medNativeVoice interface {
	medRenderVoice
	voice.RenderSampler[period.Hertz]
	voice.FreqModulator[period.Hertz]
	voice.AmpModulator[itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume]
	voice.PanModulator[itPanning.Panning]
	voice.VolumeEnvelope[itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume]
	SetArpeggioRatio(float64)
	SamplePitchRatio() float64
	PrepareVolumeRamp(frequency.Frequency, int, volume.Volume, panning.MixProfile) bool
	StereoGainRamp() *mixing.StereoRamp
}

type medVoiceFactory struct {
	synths map[int]*medSynth
}

func (factory *medVoiceFactory) NewVoice(config voice.VoiceConfig[period.Hertz, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]) medRenderVoice {
	return &medVoice{medNativeVoice: itVoice.New(config).(medNativeVoice), factory: factory}
}

type medVoice struct {
	medNativeVoice
	factory *medVoiceFactory
	program medProgram
	pos     sampling.Pos
}

func (current *medVoice) Setup(inst *instrument.Instrument[period.Hertz, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]) error {
	current.program = medProgram{medSynth: current.factory.synths[inst.InstrumentNumber()]}
	return current.medNativeVoice.Setup(inst)
}

func (current *medVoice) Clone(background bool) voice.Voice {
	clone := *current
	clone.medNativeVoice = current.medNativeVoice.Clone(background).(medNativeVoice)
	return &clone
}

func (current *medVoice) Attack() {
	current.medNativeVoice.Attack()
	current.pos = sampling.Pos{}
	current.program.start(current.program.medSynth)
}

func (current *medVoice) Tick() error {
	if err := current.medNativeVoice.Tick(); err != nil {
		return err
	}

	program := &current.program
	if program.medSynth == nil {
		return nil
	}

	previous := program.wave
	program.tick()
	if program.wave != previous {
		if previous == 0 {
			current.pos, _ = current.medNativeVoice.GetPos()
		}

		if current.pos.Pos >= len(program.waves[program.wave]) {
			current.pos = sampling.Pos{}
		}

		if program.wave == 0 {
			return current.medNativeVoice.SetPos(current.pos)
		}
	}

	return nil
}

func (current *medVoice) SamplePitchRatio() float64 {
	ratio := current.medNativeVoice.SamplePitchRatio()
	if current.program.medSynth != nil {
		pitch, _ := current.GetFinalPeriod()
		ratio *= current.program.ratio(float64(pitch))
	}

	return ratio
}

func (current *medVoice) GetPos() (sampling.Pos, error) {
	if current.program.wave != 0 {
		return current.pos, nil
	}

	return current.medNativeVoice.GetPos()
}

func (current *medVoice) SetPos(pos sampling.Pos) error {
	if current.program.wave == 0 {
		return current.medNativeVoice.SetPos(pos)
	}

	pos.Pos %= len(current.program.waves[current.program.wave])
	current.pos = pos
	return nil
}

func (current *medVoice) GetSample(pos sampling.Pos) volume.Matrix {
	program := &current.program
	if program.medSynth == nil {
		return current.medNativeVoice.GetSample(pos)
	}

	gain := volume.Volume(program.level) / 64
	if program.wave == 0 {
		return current.medNativeVoice.GetSample(pos).Apply(gain)
	}

	wave := program.waves[program.wave]
	index := max(0, pos.Pos) % len(wave)
	left, right := int8(wave[index]), int8(wave[(index+1)%len(wave)])
	value := float32(left) + pos.Frac*(float32(right)-float32(left))
	if current.StereoGainRamp() == nil {
		gain *= current.GetFinalVolume()
	}

	out := volume.Matrix{Channels: 1}
	out.Set(0, gain*volume.Volume(value)/128)
	return out
}
