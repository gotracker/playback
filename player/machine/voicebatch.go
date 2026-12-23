package machine

import (
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/voice"
)

type voiceBatch[TPeriod Period] struct {
	jobs   []mixing.VoiceJob
	stems  mixing.ChannelData
	queued int
}

func (batch *voiceBatch[TPeriod]) flush(frame *renderFrame) error {
	if batch.queued == 0 {
		return nil
	}

	frame.workers.Render(batch.queued, frame.stereo, frame.details.Mix, frame.centerAheadPan)
	jobs := batch.jobs[:batch.queued]
	var err error
	for index := range jobs {
		job := &jobs[index]
		source := job.Source.(voice.RenderSampler[TPeriod])
		if batch.stems != nil {
			if ramp := mixing.VoiceRamp(source); ramp != nil {
				ramp.ApplyStem(&batch.stems[job.Slot], frame.centerAheadPan)
				if frame.buffers != nil {
					frame.buffers.slots[job.Slot].Data = batch.stems[job.Slot]
				}
			}
		}

		err = voice.FinishTick(source, source.SetPos(job.Pos))
		if err != nil {
			for later := index + 1; later < len(jobs); later++ {
				jobs[later].RestoreInsert()
			}

			break
		}
	}

	clear(jobs)
	batch.queued = 0
	return err
}
