package machine

import (
	"errors"
	"maps"
	"slices"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/plugin"
)

type seekProcessor map[int]float32

func (processor seekProcessor) SetParameter(index int, value float32) bool {
	processor[index] = value
	return true
}

func (seekProcessor) PendingFrames() int { return 0 }

func (seekProcessor) SetTransport(plugin.Transport) {}

func (seekProcessor) Process(input, output []mixing.StereoFrame, _ plugin.Context) {
	copy(output, input)
}

func (rack *echoSlots) OpenSlot(number uint32, _ *filter.SavedPlugin, mix *filter.SlotMix) (plugin.Processor, bool, error) {
	if int(number) >= len(rack.slots) || rack.slots[number] == nil {
		return nil, true, nil
	}

	if slot := rack.slots[number]; slot.hosted {
		*mix = slot.mix
		mix.DryRatio = slot.initialDryRatio
		return make(seekProcessor), true, nil
	}

	return nil, false, nil
}

func (m *machine[Pitch, Global, Mix, Level, Pan]) restoreHosts(user settings.UserSettings) error {
	if !slices.ContainsFunc(m.echoes.slots, func(slot *echoSlot) bool { return slot != nil && slot.hosted }) {
		return nil
	}

	var fresh echoSlots
	if err := fresh.setup(m.songData, nil, user.VST2Host, user.SlotHost); err != nil {
		fresh.close()
		return err
	}

	for number, slot := range m.echoes.slots {
		if slot == nil || !slot.hosted {
			continue
		}

		if number >= len(fresh.slots) || fresh.slots[number] == nil || !fresh.slots[number].hosted {
			fresh.close()
			return errors.New("hosted processor unavailable during seek")
		}

		values := slot.processor.(seekProcessor)
		replacement := fresh.slots[number]
		replacement.mix.DryRatio = slot.mix.DryRatio
		if _, midi := replacement.processor.(interface {
			SetMIDIParameter(int, float32, func(byte) byte) bool
		}); !midi {
			for _, parameter := range slices.Sorted(maps.Keys(values)) {
				if !replacement.SetParameter(parameter, values[parameter]) {
					if adapter, ok := replacement.processor.(*plugin.VST2); ok && adapter.Bypassed() {
						fresh.close()
						return errors.New("VST2 parameter restoration failed during seek")
					}
				}
			}
		}

		m.echoes.slots[number], fresh.slots[number] = replacement, nil
	}

	for index := range m.channels {
		m.channels[index].pluginOff = [3]byte{}
		m.channels[index].pluginTuning = 0
	}

	return fresh.close()
}
