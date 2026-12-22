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
		ramp := VoiceRamp(job.Source)
		if worker.integer != nil && ramp != nil {
			job.integer = worker.integer[index*size : end : end]
			clear(job.integer)
		}

		worker.stereo.integer = job.integer
		matrix := worker.stereo.matrix(job.Slot, job.Pan)
		job.Pos = worker.stereo.mixVoice(matrix, job.Source, job.Filter, job.Pos, job.increment(), ramp)
	}

	worker.center = nil
}
