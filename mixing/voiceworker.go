package mixing

import "github.com/gotracker/playback/mixing/panning"

type voiceWorker struct {
	start   chan []VoiceJob
	frames  []StereoFrame
	integer []mixFrame
	stereo  StereoMixer
	premix  Mixer
	center  panning.PanMixer
	stats   Telemetry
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
		job.integer = nil
		if worker.integer != nil && VoiceRamp(job.Source) != nil {
			job.integer = worker.integer[index*size : end : end]
			clear(job.integer)
		}

		worker.stereo.integer = job.integer
		job.Pos = worker.stereo.MixVoiceFixed(job.Slot, job.Pan, job.Source, job.Filter, job.Pos, job.increment())
	}

	worker.center = nil
}
