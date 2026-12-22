package machine

import (
	"testing"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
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

type midiInsertHost struct {
	messages [][3]byte
}

func (host *midiInsertHost) ResolveMIDI(plugin.MIDIConfig) (func() (plugin.MIDIEndpoint, error), bool) {
	return func() (plugin.MIDIEndpoint, error) { return host, nil }, true
}

func (host *midiInsertHost) ProcessMIDI(events []plugin.MIDIEvent, frames, rate int, send func(plugin.MIDIEvent)) error {
	for _, event := range events {
		host.messages = append(host.messages, event.Short)
	}

	return nil
}

func (*midiInsertHost) Close() error { return nil }

func TestMIDIInsertAudio(t *testing.T) {
	for _, test := range []struct {
		name string
		mix  filter.SlotMix
		want mixing.StereoFrame
	}{
		{"master", filter.SlotMix{Flags: 1}, mixing.StereoFrame{0.25, 0.125}},
		{"send", filter.SlotMix{Mode: 4}, mixing.StereoFrame{0.375, -0.125}},
		{"chain", filter.SlotMix{Output: 0x81}, mixing.StereoFrame{0.5, -0.375}},
	} {
		for _, mode := range []string{"stereo", "premix"} {
			t.Run(test.name+"/"+mode, func(t *testing.T) {
				host := &midiInsertHost{}
				insert := &echoSlot{processor: plugin.OpenMIDIRoute(host, nil), mix: test.mix}
				rack := echoSlots{slots: []*echoSlot{nil, insert}}
				if test.mix.Output != 0 {
					gain := &echoSlot{processor: &impulseHost{frame: 1}, mix: filter.SlotMix{Gain: 20}}
					rack.slots = append(rack.slots, gain)
				}

				parallel := &echoSlot{processor: &impulseHost{delay: 2, frame: 3}}
				rack.slots = append(rack.slots, parallel)
				message := [3]byte{0x90, 60, 64}
				insert.SendMIDI(message)

				const samples = 3
				var mixer mixing.StereoMixer
				mixer.Begin(samples, 1)
				output := &mixer
				if mode == "premix" {
					output = nil
				}

				if test.mix.Flags&1 == 0 {
					path := insert.path(mixing.SourceRoute{})
					path.begin(samples, 48000, 1, output)
					path.bus.Frames[0] = mixing.StereoFrame{0.125, -0.25}
				}

				if output != nil {
					mixer.Frames[0] = mixing.StereoFrame{0.25, 0.125}
					rack.mix(output, samples, 48000, nil)
				} else {
					stems := mixing.ChannelData{{
						Data:       mixing.MixBuffer{{Channels: 2, StaticMatrix: volume.StaticMatrix{0.25, 0.125}}},
						PanMatrix:  volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, 1}},
						Volume:     1,
						SamplesLen: samples,
					}}
					mixed := flattenEchoInput(samples, rack.mix(nil, samples, 48000, stems))
					for index, frame := range mixed {
						mixer.Frames[index] = mixing.StereoFrame{frame.Get(0), frame.Get(1)}
					}
				}

				if len(host.messages) != 1 || host.messages[0] != message {
					t.Fatalf("expected one MIDI note, got %x",
						host.messages)
				}

				for index, frame := range mixer.Frames {
					var want mixing.StereoFrame
					if index == 2 {
						want = test.want
					}

					if frame != want {
						t.Fatalf("frame %d: got %v, want %v",
							index,
							frame,
							want)
					}
				}
			})
		}
	}
}

func TestHostedParallelDelay(t *testing.T) {
	t.Run("stereo", func(t *testing.T) { testHostedParallelDelay(t, false) })
	t.Run("premix", func(t *testing.T) { testHostedParallelDelay(t, true) })
}

func testHostedParallelDelay(t *testing.T, premix bool) {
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
				if premix {
					var stems mixing.ChannelData
					if offset == 0 {
						stems = mixing.ChannelData{{
							Data:       mixing.MixBuffer{{Channels: 1, StaticMatrix: volume.StaticMatrix{1}}},
							PanMatrix:  volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, 0}},
							Volume:     1,
							SamplesLen: size,
						}}
					}

					var mix mixing.MixBuffer
					mix.Flatten(size, []mixing.ChannelData{rack.mix(nil, size, 48000, stems)})
					for index, sample := range mix {
						mixer.Frames[index][0] = sample.Get(0)
					}
				} else {
					if offset == 0 {
						mixer.Frames[0][0] = 1
					}

					rack.mix(&mixer, size, 48000, nil)
				}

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

func TestHostedPremixDrain(t *testing.T) {
	rack := echoSlots{slots: []*echoSlot{nil, {processor: &impulseHost{delay: 7, frame: 8}}}}
	pan := volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, 0}}
	input := mixing.MixBuffer{{Channels: 1}}
	flushed := 0
	stems := mixing.ChannelData{
		{
			Data:       input,
			Pos:        1,
			PanMatrix:  &pan,
			Volume:     0.5,
			SamplesLen: 3,
			Flush: func() {
				flushed++
				input[0].Set(0, 1)
			},
		},
		{
			Data:       mixing.MixBuffer{{Channels: 1, StaticMatrix: volume.StaticMatrix{1}}},
			Pos:        2,
			PanMatrix:  volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{0, 1}},
			Volume:     1,
			SamplesLen: 3,
		},
	}

	rack.mix(nil, 3, 48000, stems)
	if rack.pending() != 7 || flushed != 1 {
		t.Fatalf("pending %d, flushed %d",
			rack.pending(),
			flushed)
	}

	clear(input)
	pan = volume.Matrix{}
	output := rack.mix(nil, 7, 48000, nil)
	if len(output) < 2 || rack.pending() != 0 {
		t.Fatalf("drained %d stems with %d frames left",
			len(output),
			rack.pending())
	}

	for index := range 2 {
		var result mixing.MixBuffer
		result.Flatten(7, []mixing.ChannelData{output[index : index+1]})
		for frame, sample := range result {
			var want volume.StaticMatrix
			if frame == 5+index {
				want[index] = volume.Volume(index+1) / 2
			}

			if sample.StaticMatrix != want {
				t.Fatalf("stem %d frame %d: got %v, want %v",
					index,
					frame,
					sample,
					want)
			}
		}
	}
}

func TestHostedDelayReset(t *testing.T) {
	player := machine[stubPeriod, stubGV, stubGV, stubGV, stubPan]{}
	path := &echoPath{}
	player.echoes.slots = []*echoSlot{{paths: []*echoPath{path}}}
	player.echoes.stemDelays = make([]stemDelay, 1)
	stem := &player.echoes.stemDelays[0]
	stem.resize(9)
	delays := []*frameDelay{&player.echoes.masterDelay, &path.dryDelay, &path.inputDelay, &path.outputDelay}
	for _, change := range []plugin.Transition{plugin.Seek, plugin.Stop} {
		stem.shift(volume.StaticMatrix{1, 1})
		for _, delay := range delays {
			delay.resize(9)
			delay.shift(mixing.StereoFrame{1, 1})
		}

		player.publish(plugin.Transport{Transition: change})
		if stem.pending != 0 || stem.frames[0] != (volume.StaticMatrix{}) {
			t.Fatal("stale premix impulse", change)
		}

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
