package mixing

import "time"

type workerSchedule struct {
	queuedFrames func() int64
	start        time.Time
	last         float64
	average      float64
	width        int
	spareTicks   int
}

func (pool *VoiceWorkers) SetPlaybackQueue(queuedFrames func() int64) {
	pool.schedule = workerSchedule{queuedFrames: queuedFrames, width: 1}
}

func (pool *VoiceWorkers) BeginTick(frames int, reset bool) bool {
	schedule := &pool.schedule
	if schedule.queuedFrames == nil || frames <= 0 {
		schedule.start = time.Time{}
		return true
	}

	if reset {
		pool.SetPlaybackQueue(schedule.queuedFrames)
	}

	schedule.adjust(schedule.queuedFrames(), int64(frames), len(pool.helpers)+1)
	schedule.start = time.Now()
	return schedule.width > 1
}

func (pool *VoiceWorkers) EndTick(budget time.Duration) {
	schedule := &pool.schedule
	if schedule.start.IsZero() {
		return
	}

	if budget > 0 {
		schedule.observe(time.Since(schedule.start), budget)
	}

	schedule.start = time.Time{}
}

func (schedule *workerSchedule) observe(elapsed, budget time.Duration) {
	schedule.last = float64(elapsed) / float64(budget)
	if schedule.average == 0 {
		schedule.average = schedule.last
	} else {
		schedule.average += (schedule.last - schedule.average) / 4
	}
}

func (schedule *workerSchedule) adjust(queued, frames int64, ceiling int) {
	switch {
	case queued <= 0 || schedule.last >= 1:
		schedule.width = ceiling
	case queued < frames || schedule.last >= 0.75 || schedule.average >= 0.60:
		schedule.width = min(ceiling, schedule.width+1)
	case schedule.average < 0.25 && schedule.last < 0.25 && schedule.width > 1:
		schedule.spareTicks++
		if schedule.spareTicks < 4 {
			return
		}

		schedule.width--
	}

	schedule.spareTicks = 0
}
