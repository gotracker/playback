package mixing

import (
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
)

type VoiceJob struct {
	Slot      int
	Source    sampling.SampleStream
	Filter    SampleFilter
	Pos       sampling.Pos
	Step      float32
	Increment sampling.Increment
	Pan       panning.Position
	Stem      MixBuffer
	Send      *StereoMixer
	Weight    uint8

	insert   filter.Filter
	amiga    filter.AmigaLPF
	resonant filter.ResonantFilter
	integer  []mixFrame
}

func (job *VoiceJob) increment() sampling.Increment {
	if job.Increment != 0 {
		return job.Increment
	}

	return sampling.NewIncrement(float64(job.Step))
}

func (job *VoiceJob) destination(stereo *StereoMixer) *StereoMixer {
	if job.Send != nil {
		return job.Send
	}

	return stereo
}

func (job *VoiceJob) SaveInsert(insert filter.Filter) bool {
	switch stage := insert.(type) {
	case nil:
	case *filter.AmigaLPF:
		job.amiga = *stage
	case *filter.ResonantFilter:
		job.resonant = *stage
	default:
		return false
	}

	job.insert = insert
	return true
}

func (job *VoiceJob) RestoreInsert() {
	switch stage := job.insert.(type) {
	case *filter.AmigaLPF:
		*stage = job.amiga
	case *filter.ResonantFilter:
		*stage = job.resonant
	}
}

const monoWeight = 2

func (job *VoiceJob) weight() int {
	if job.Weight == 0 {
		return monoWeight
	}

	return int(job.Weight)
}
