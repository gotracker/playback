package machine

import (
	"testing"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/plugin"
)

type delayedHost struct{ plugin.Processor }

func (delayedHost) LatencyFrames() int { return 7 }

type impulseHost struct{ frame, delay int }

func (host *impulseHost) LatencyFrames() int        { return host.delay }
func (host *impulseHost) PendingFrames() int        { return max(0, host.delay+1-host.frame) }
func (*impulseHost) SetParameter(int, float32) bool { return false }

func (host *impulseHost) Process(input, output []mixing.StereoFrame, ctx plugin.Context) {
	for index, frame := range input {
		output[index] = frame
		if host.frame == host.delay {
			output[index][0]++
		}

		host.frame++
	}
}

func TestHostedParallelDelay(t *testing.T) {
	for _, size := range []int{1, 3, 16} {
		for _, chain := range []bool{false, true} {
			fast := &echoSlot{processor: &impulseHost{delay: 2}}
			slow := &echoSlot{processor: &impulseHost{delay: 7}}
			master := &echoSlot{processor: &impulseHost{delay: 0, frame: 1}, mix: filter.SlotMix{Flags: 1}}
			if chain {
				fast.mix.Output = 0x82
			}

			rack := echoSlots{slots: []*echoSlot{nil, fast, slow, master}}
			var mixer mixing.StereoMixer
			for offset := 0; offset < 24; offset += size {
				mixer.Begin(size, 1)
				if offset == 0 {
					mixer.Frames[0][0] = 1
				}

				rack.mix(&mixer, size, 48000, nil)
				for index, frame := range mixer.Frames {
					if offset+index == 7 {
						if frame[0] != 3 {
							t.Fatal(chain, size, offset, index, frame)
						}
					} else if frame[0] != 0 {
						t.Fatal("early return", chain, size, offset, index, frame)
					}
				}
			}

			if rack.pending() != 0 {
				t.Fatal("undrained delay", rack.pending())
			}
		}
	}
}

func TestHostedDelayReset(t *testing.T) {
	player := machine[stubPeriod, stubGV, stubGV, stubGV, stubPan]{}
	path := &echoPath{}
	player.echoes.slots = []*echoSlot{{paths: []*echoPath{path}}}
	delays := []*frameDelay{&player.echoes.masterDelay, &path.dryDelay, &path.inputDelay, &path.outputDelay}
	for _, change := range []plugin.Transition{plugin.Seek, plugin.Stop} {
		for _, delay := range delays {
			delay.resize(9)
			delay.shift(mixing.StereoFrame{1, 1})
		}

		player.publish(plugin.Transport{Transition: change})
		for _, delay := range delays {
			if delay.pending != 0 {
				t.Fatal("pending after reset", change)
			}

			for range 10 {
				if delay.shift(mixing.StereoFrame{}) != (mixing.StereoFrame{}) {
					t.Fatal("stale impulse", change)
				}
			}
		}
	}
}

func TestHostedDryDelay(t *testing.T) {
	for _, size := range []int{1, 5, 16} {
		path := echoPath{processor: delayedHost{}}
		for offset := 0; offset < 32; offset += size {
			path.bus.Frames = make([]mixing.StereoFrame, size)
			if offset == 0 {
				path.bus.Frames[0][0] = 1
			}

			path.alignDry(48000)
			for index, frame := range path.bus.Frames {
				if (frame[0] == 1) != (offset+index == 7) {
					t.Fatal(size, offset, index, frame)
				}
			}
		}

		if path.dryDelay.pending != 0 {
			t.Fatal(path.dryDelay.pending)
		}
	}
}
