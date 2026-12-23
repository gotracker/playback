package main

import (
	"slices"
	"testing"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/filter"
	s3mLayout "github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/plugin"
)

type st3Delay struct {
	block []mixing.StereoFrame
}

func (delay *st3Delay) OpenSlot(number uint32, _ *filter.SavedPlugin, _ *filter.SlotMix) (plugin.Processor, bool, error) {
	return delay, number == 1, nil
}

func (delay *st3Delay) SetParameter(int, float32) bool { return false }
func (delay *st3Delay) PendingFrames() int             { return len(delay.block) }

func (delay *st3Delay) Process(input, output []mixing.StereoFrame, _ plugin.Context) {
	clear(output)
	copy(output, delay.block)
	delay.block = delay.block[:0]
	if fmEnergy(input) != 0 {
		delay.block = append(delay.block, input...)
	}
}

func TestST3PluginSend(t *testing.T) {
	data := s3mSequence([]sequenceCell{{inst: 1}, {}, {}}, false)
	data.NumChannels, data.ST3MasterVolume = 2, 0xa0
	data.ChannelSettings[0].Category = s3mfile.ChannelCategoryPCMLeft
	right := data.ChannelSettings[0]
	right.Category, right.OutputChannelNum = s3mfile.ChannelCategoryPCMRight, 1
	data.ChannelSettings = append(data.ChannelSettings, right)
	data.ChannelOrders = append(data.ChannelOrders, 1)
	left := data.Patterns[0][0].(s3mLayout.Row)[0]
	other := left
	other.What |= 1
	other.Instrument = 2
	data.Patterns[0][0] = s3mLayout.Row{left, other}
	data.Instruments[0].Static.PluginSlot = 1
	user := settings.UserSettings{Player: settings.PlayerST321, Platform: settings.PlatformSBPro2}
	user.SoundBlasterFilterOverride.Set(false)
	play := func() *mixing.StereoMixer {
		t.Helper()
		engine, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(8000)
		out.StereoSeparation = 1
		if err := engine.Tick(out); err != nil {
			t.Fatal(err)
		}

		return out.Stereo
	}

	dry := play().Frames
	if !slices.ContainsFunc(dry, func(pair mixing.StereoFrame) bool { return pair[0] != 0 && pair[1] != 0 }) {
		t.Fatal("expected both native channels to be audible")
	}

	user.SlotHost = new(st3Delay)
	wet := play()
	for index, pair := range wet.Frames {
		if pair != (mixing.StereoFrame{0, dry[index][1]}) {
			t.Fatalf("frame %d: dry channel changed or delayed channel leaked: %v",
				index,
				pair)
		}
	}

	if !wet.Drain() || len(wet.Frames) != len(dry) {
		t.Fatal("missing ST3 plugin tail")
	}

	for index, pair := range wet.Frames {
		if pair != (mixing.StereoFrame{dry[index][0], 0}) {
			t.Fatalf("frame %d: wrong plugin return: %v",
				index,
				pair)
		}
	}

	if wet.Drain() {
		t.Fatal("plugin tail did not finish")
	}
}
