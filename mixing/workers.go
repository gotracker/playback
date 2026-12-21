package mixing

import (
	"errors"
	"math"
	"sync"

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

	insert   filter.Filter
	amiga    filter.AmigaLPF
	resonant filter.ResonantFilter
}

func (job *VoiceJob) increment() sampling.Increment {
	if job.Increment != 0 {
		return job.Increment
	}

	return sampling.NewIncrement(float64(job.Step))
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

type VoiceWorkers struct {
	workers   []voiceWorker
	jobs      []VoiceJob
	frames    []StereoFrame
	maxFrames int
	ready     sync.WaitGroup
	stopped   sync.WaitGroup
}

type voiceWorker struct {
	start  chan []VoiceJob
	frames []StereoFrame
	stereo StereoMixer
	premix Mixer
	center panning.PanMixer
	stats  Telemetry
}

func NewVoiceWorkers(count, maxVoices, maxFrames int) (*VoiceWorkers, error) {
	if count < 1 || count > maxVoices || maxFrames < 1 || maxVoices > math.MaxInt/8/maxFrames {
		return nil, errors.New("invalid voice worker count or capacity")
	}

	pool := &VoiceWorkers{
		workers:   make([]voiceWorker, count),
		jobs:      make([]VoiceJob, maxVoices),
		frames:    make([]StereoFrame, maxVoices*maxFrames),
		maxFrames: maxFrames,
	}

	pool.stopped.Add(count - 1)
	for index := range pool.workers {
		worker := &pool.workers[index]
		worker.stereo.multi = make(blockBuffer, 4)
		worker.premix.scratch = &mixerScratch{multi: worker.stereo.multi}
		if index < count-1 {
			worker.start = make(chan []VoiceJob, 1)
			go worker.run(pool)
		}
	}

	return pool, nil
}

func (pool *VoiceWorkers) Close() {
	for index := range pool.workers {
		if start := pool.workers[index].start; start != nil {
			close(start)
		}
	}

	pool.stopped.Wait()
	pool.workers, pool.jobs, pool.frames = nil, nil, nil
}

func (pool *VoiceWorkers) Jobs(frames int) []VoiceJob {
	if pool == nil || frames <= 0 || frames > pool.maxFrames {
		return nil
	}

	return pool.jobs
}

func (worker *voiceWorker) run(pool *VoiceWorkers) {
	defer pool.stopped.Done()
	for jobs := range worker.start {
		worker.render(jobs)
		pool.ready.Done()
	}
}

func (worker *voiceWorker) render(jobs []VoiceJob) {
	size := len(worker.frames) / len(jobs)
	for index := range jobs {
		job := &jobs[index]
		if worker.frames == nil {
			job.Pos = worker.premix.MixVoiceFixed(job.Stem, worker.center, job.Source, job.Filter, job.Pos, job.increment())
			continue
		}

		end := (index + 1) * size
		worker.stereo.Frames = worker.frames[index*size : end : end]
		clear(worker.stereo.Frames)
		job.Pos = worker.stereo.MixVoiceFixed(job.Slot, job.Pan, job.Source, job.Filter, job.Pos, job.increment())
	}

	worker.center = nil
}

func (pool *VoiceWorkers) Render(count int, stereo *StereoMixer, premix *Mixer, center panning.PanMixer) {
	if count == 0 {
		return
	}

	var stats *Telemetry
	if stereo != nil {
		stats = stereo.Telemetry
	} else {
		stats = premix.Telemetry
	}

	active := min(count, len(pool.workers))
	pool.ready.Add(active - 1)
	for index := range active {
		worker := &pool.workers[index]
		first, end := index*count/active, (index+1)*count/active
		var local *Telemetry
		if stats != nil {
			worker.stats.VoiceBlocks.count = 0
			worker.stats.Fallbacks = FallbackCounts{}
			local = &worker.stats
		}

		if stereo != nil {
			size := len(stereo.Frames)
			worker.frames = pool.frames[first*size : end*size : end*size]
			worker.stereo.center = stereo.center
			worker.stereo.profile = stereo.profile
			worker.stereo.Telemetry = local
		} else {
			worker.frames = nil
			worker.premix.Channels = premix.Channels
			worker.premix.Telemetry = local
			worker.center = center
		}

		jobs := pool.jobs[first:end:end]
		if index == active-1 {
			worker.render(jobs)
		} else {
			worker.start <- jobs
		}
	}

	pool.ready.Wait()

	if stats != nil {
		stats.WorkerVoices += uint64(count)
		for index := range active {
			local := &pool.workers[index].stats
			stats.VoiceBlocks.appendTimes(&local.VoiceBlocks)
			for reason, fallbacks := range local.Fallbacks {
				stats.Fallbacks[reason] += fallbacks
			}
		}
	}

	if stereo != nil {
		size := len(stereo.Frames)
		for index := range count {
			job := &pool.jobs[index]
			frames := pool.frames[index*size : (index+1)*size]
			if graph := stereo.Graph; graph != nil && graph.sources != nil {
				if taps, ok := graph.sources.lookup(job.Slot, job.Source); ok {
					graph.sendVoice(taps, frames)
					continue
				}
			}

			for frame, sample := range frames {
				stereo.Frames[frame][0] += sample[0]
				stereo.Frames[frame][1] += sample[1]
			}
		}
	}
}
