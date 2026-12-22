package mixing

import (
	"errors"
	"math"
	"sync"

	"github.com/gotracker/playback/mixing/panning"
)

type VoiceWorkers struct {
	helpers   []voiceWorker
	jobs      []VoiceJob
	frames    []StereoFrame
	integer   []mixFrame
	maxFrames int
	schedule  workerSchedule
	ready     sync.WaitGroup
	stopped   sync.WaitGroup
}

func NewVoiceWorkers(count, maxVoices, maxFrames int) (*VoiceWorkers, error) {
	if count < 1 || count > maxVoices || maxFrames < 1 || maxVoices > math.MaxInt/8/maxFrames {
		return nil, errors.New("invalid voice worker count or capacity")
	}

	caller := (maxVoices + count - 1) / count
	pool := &VoiceWorkers{
		helpers:   make([]voiceWorker, count-1),
		jobs:      make([]VoiceJob, maxVoices),
		frames:    make([]StereoFrame, (maxVoices-caller)*maxFrames),
		maxFrames: maxFrames,
	}

	pool.stopped.Add(len(pool.helpers))
	for index := range pool.helpers {
		worker := &pool.helpers[index]
		worker.stereo.multi = make(blockBuffer, 4)
		worker.premix.scratch = &mixerScratch{multi: worker.stereo.multi}
		worker.start = make(chan []VoiceJob, 1)
		go worker.run(pool)
	}

	return pool, nil
}

func (pool *VoiceWorkers) Close() {
	for index := range pool.helpers {
		close(pool.helpers[index].start)
	}

	pool.stopped.Wait()
	pool.helpers, pool.jobs, pool.frames, pool.integer = nil, nil, nil, nil
	pool.schedule = workerSchedule{}
}

func (pool *VoiceWorkers) Jobs(frames int) []VoiceJob {
	if pool == nil || frames <= 0 || frames > pool.maxFrames {
		return nil
	}

	return pool.jobs
}

func (pool *VoiceWorkers) width(count, frames, work int) int {
	const framesPerWorker = 512
	if work < 4*monoWeight {
		return 1
	}

	limit := work * min(frames, framesPerWorker) / (framesPerWorker * monoWeight)
	if pool.schedule.queuedFrames != nil {
		limit = min(limit, pool.schedule.width)
	}

	return max(1, min(count, len(pool.helpers)+1, limit))
}

func partition(jobs []VoiceJob, work, parts, minimum int) (int, int) {
	if parts == 1 {
		return len(jobs), work
	}

	target := (work + parts - 1) / parts
	count, used := 0, 0
	for count < len(jobs)-parts+1 {
		weight := jobs[count].weight()
		if count >= minimum && used+weight-target >= target-used {
			break
		}

		used += weight
		count++
	}

	return count, used
}

func (pool *VoiceWorkers) Render(count int, stereo *StereoMixer, premix *Mixer, center panning.PanMixer) {
	if count == 0 {
		return
	}

	var stats *Telemetry
	var frames int
	if stereo != nil {
		stats = stereo.Telemetry
		frames = len(stereo.Frames)
	} else {
		stats = premix.Telemetry
		frames = len(pool.jobs[0].Stem)
	}

	work := 0
	for index := range count {
		work += pool.jobs[index].weight()
	}

	active := pool.width(count, frames, work)
	minimum := 1
	if stereo != nil && active > 1 {
		minimum = max(1, count-len(pool.frames)/frames)
	}

	caller, used := partition(pool.jobs[:count], work, active, minimum)
	work -= used
	helpers := pool.helpers[:active-1]
	integer := stereo != nil && len(stereo.integer) != 0
	if integer && len(helpers) != 0 && pool.integer == nil {
		pool.integer = make([]mixFrame, len(pool.frames))
	}

	if stats != nil {
		stats.WorkerVoices += uint64(count)
		stats.BackgroundVoices += uint64(count - caller)
	}

	if len(helpers) != 0 {
		pool.ready.Add(len(helpers))
	}

	first := caller
	for index := range helpers {
		worker := &helpers[index]
		jobs, cost := partition(pool.jobs[first:count], work, len(helpers)-index, 1)
		work -= cost
		end := first + jobs

		var local *Telemetry
		if stats != nil {
			worker.stats.VoiceBlocks.count = 0
			worker.stats.Fallbacks = FallbackCounts{}
			local = &worker.stats
		}

		if stereo != nil {
			start, stop := (first-caller)*frames, (end-caller)*frames
			worker.frames = pool.frames[start:stop:stop]
			worker.integer = nil
			if integer {
				worker.integer = pool.integer[start:stop:stop]
			}

			worker.stereo.center = stereo.center
			worker.stereo.profile = stereo.profile
			worker.stereo.Telemetry = local
		} else {
			worker.frames = nil
			worker.premix.Channels = premix.Channels
			worker.premix.Telemetry = local
			worker.center = center
		}

		worker.start <- pool.jobs[first:end:end]
		first = end
	}

	for index := range caller {
		job := &pool.jobs[index]
		if stereo != nil {
			bus := job.destination(stereo)
			job.Pos = bus.MixVoiceFixed(job.Slot, job.Pan, job.Source, job.Filter, job.Pos, job.increment())
		} else {
			job.Pos = premix.MixVoiceFixed(job.Stem, center, job.Source, job.Filter, job.Pos, job.increment())
		}
	}

	if len(helpers) == 0 {
		return
	}

	pool.ready.Wait()

	if stats != nil {
		for index := range helpers {
			local := &helpers[index].stats
			stats.VoiceBlocks.appendTimes(&local.VoiceBlocks)
			for reason, fallbacks := range local.Fallbacks {
				stats.Fallbacks[reason] += fallbacks
			}
		}
	}

	if stereo != nil {
		size := len(stereo.Frames)
		for index := range count - caller {
			job := &pool.jobs[caller+index]
			bus := job.destination(stereo)
			if job.integer != nil {
				integerSum{}.Mix(bus.integer, job.integer)
				continue
			}

			frames := pool.frames[index*size : (index+1)*size]
			if graph := bus.Graph; graph != nil && graph.sources != nil {
				if taps, ok := graph.sources.lookup(job.Slot, job.Source); ok {
					graph.sendVoice(taps, frames)
					continue
				}
			}

			StereoSum{}.Mix(bus.Frames, frames)
		}
	}
}
