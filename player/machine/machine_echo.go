package machine

import (
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
)

type echoSlot struct {
	effect     filter.EchoFilter
	bus        mixing.StereoMixer
	active     bool
	separation float32
}

type echoSlots struct {
	channels []uint32
	slots    []*echoSlot
	rate     frequency.Frequency
}

func (rack *echoSlots) setup(data any) {
	provider, ok := data.(interface {
		GetFilterPlugins() (map[int]filter.Info, []uint32)
	})
	if !ok {
		return
	}

	plugins, channels := provider.GetFilterPlugins()
	rack.channels = channels
	for slot, info := range plugins {
		params, ok := info.Params.(filter.EchoFilterSettings)
		if !ok || info.Name != "echo" || slot < 0 || slot >= 250 {
			continue
		}

		if rack.slots == nil {
			rack.slots = make([]*echoSlot, 251)
		}

		rack.slots[slot+1] = &echoSlot{effect: filter.EchoFilter{EchoFilterSettings: params}}
	}
}

func (rack *echoSlots) route(channel int, instrument uint32) uint32 {
	if instrument == 0 && channel < len(rack.channels) {
		instrument = rack.channels[channel]
	}

	if instrument >= uint32(len(rack.slots)) || rack.slots[instrument] == nil {
		return 0
	}

	return instrument
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) echoSend(slot int) *echoSlot {
	if len(m.echoes.slots) == 0 {
		return nil
	}

	if slot < len(m.actualOutputs) {
		return m.echoes.slots[m.channels[slot].pluginSlot]
	}

	return m.echoes.slots[m.pastNotes[slot-len(m.actualOutputs)].pluginSlot]
}

func (slot *echoSlot) begin(samples int, rate frequency.Frequency, separation float32, output *mixing.StereoMixer) {
	if slot.active {
		return
	}

	slot.active = true
	slot.separation = separation
	slot.effect.SetPlaybackRate(rate)
	if output != nil {
		slot.bus.Route = output.Route
		slot.bus.DisableBlockVoices = output.DisableBlockVoices
		slot.bus.Telemetry = output.Telemetry
	} else {
		slot.bus.Route, slot.bus.Telemetry = nil, nil
		slot.bus.DisableBlockVoices = false
	}

	slot.bus.Begin(samples, separation)
}

func (rack *echoSlots) pending() int {
	frames := 0
	for _, slot := range rack.slots {
		if slot != nil {
			frames = max(frames, slot.effect.PendingFrames())
		}
	}

	return frames
}

func (rack *echoSlots) mix(output *mixing.StereoMixer, samples int, rate frequency.Frequency) mixing.ChannelData {
	rack.rate = rate
	var returns mixing.ChannelData
	for _, slot := range rack.slots {
		if slot == nil || !slot.active && slot.effect.PendingFrames() == 0 {
			continue
		}

		slot.begin(samples, rate, slot.separation, output)
		var buffer mixing.MixBuffer
		if output == nil {
			buffer = make(mixing.MixBuffer, samples)
		}

		for frame, pair := range slot.bus.Frames {
			wet := slot.effect.Filter(volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{pair[0], pair[1]}})
			if output == nil {
				buffer[frame] = wet
			} else {
				output.Frames[frame][0] += wet.StaticMatrix[0]
				output.Frames[frame][1] += wet.StaticMatrix[1]
			}
		}

		if output == nil {
			unity := volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, 1}}
			returns = append(returns, mixing.Data{Data: buffer, PanMatrix: unity, Volume: 1, SamplesLen: samples})
		}

		slot.active = false
	}

	return returns
}
