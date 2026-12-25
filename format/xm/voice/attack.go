package voice

import (
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
)

type scalarAttack struct {
	start, target   volume.Volume
	length, elapsed int
	position        [4]int
}

func (attack *scalarAttack) prepare(rate, frames int, duration uint16, gain volume.Volume) {
	previous := attack.at(attack.elapsed)
	if duration == 0 || gain <= previous {
		*attack = scalarAttack{target: gain}
		return
	}

	if gain != attack.target {
		attack.start, attack.target = previous, gain
		attack.length, attack.elapsed = mixing.InstrumentRampSamples(rate, duration), 0
	}

	for lane := range attack.position {
		attack.position[lane] = attack.elapsed
	}

	attack.elapsed = min(attack.length, attack.elapsed+frames)
}

func (attack *scalarAttack) at(frame int) volume.Volume {
	if frame >= attack.length {
		return attack.target
	}

	return attack.start + (attack.target-attack.start)*volume.Volume(frame)/volume.Volume(attack.length)
}

func (attack *scalarAttack) next(lane int) volume.Volume {
	attack.position[lane]++
	return attack.at(attack.position[lane])
}

func (attack *scalarAttack) ProcessMono(samples []volume.Volume) {
	attack.ProcessChannel(0, samples)
}

func (attack *scalarAttack) ProcessChannel(lane int, samples []volume.Volume) {
	for frame, sample := range samples {
		samples[frame] = sample.ApplySingle(attack.next(lane))
	}
}
