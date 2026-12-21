package machine

import (
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
)

type echoSlot struct {
	settings filter.EchoFilterSettings
	paths    []*echoPath
}

type echoPath struct {
	route      mixing.SourceRoute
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

		rack.slots[slot+1] = &echoSlot{settings: params}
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

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) echoSend(slot int, output *mixing.StereoMixer, draining bool) *echoPath {
	if len(m.echoes.slots) == 0 {
		return nil
	}

	var send *echoSlot
	if slot < len(m.actualOutputs) {
		send = m.echoes.slots[m.channels[slot].pluginSlot]
	} else {
		send = m.echoes.slots[m.pastNotes[slot-len(m.actualOutputs)].pluginSlot]
	}

	if send == nil {
		return nil
	}

	var route mixing.SourceRoute
	if output != nil && output.Graph != nil {
		route = m.voiceChannel(slot).SourceRoute(output.Graph, slot, draining)
		if route.Muted() {
			return nil
		}
	}

	return send.path(route)
}

func (slot *echoSlot) path(route mixing.SourceRoute) *echoPath {
	var idle *echoPath
	for _, path := range slot.paths {
		if path.route.Equal(route) {
			return path
		}

		if !path.active && path.effect.PendingFrames() == 0 {
			idle = path
		}
	}

	if idle == nil {
		idle = &echoPath{effect: filter.EchoFilter{EchoFilterSettings: slot.settings}}
		slot.paths = append(slot.paths, idle)
	}

	idle.route = route
	return idle
}

func (slot *echoPath) begin(samples int, rate frequency.Frequency, separation float32, output *mixing.StereoMixer) {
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
			for _, path := range slot.paths {
				frames = max(frames, path.effect.PendingFrames())
			}
		}
	}

	return frames
}

func (rack *echoSlots) mix(output *mixing.StereoMixer, samples int, rate frequency.Frequency) mixing.ChannelData {
	rack.rate = rate
	var returns mixing.ChannelData
	for _, slot := range rack.slots {
		if slot == nil {
			continue
		}

		for _, path := range slot.paths {
			if !path.active && path.effect.PendingFrames() == 0 {
				continue
			}

			if buffer := path.mix(output, samples, rate); buffer != nil {
				unity := volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, 1}}
				returns = append(returns, mixing.Data{Data: buffer, PanMatrix: unity, Volume: 1, SamplesLen: samples})
			}
		}
	}

	return returns
}

func (path *echoPath) mix(output *mixing.StereoMixer, samples int, rate frequency.Frequency) mixing.MixBuffer {
	path.begin(samples, rate, path.separation, output)
	var buffer mixing.MixBuffer
	if output == nil {
		buffer = make(mixing.MixBuffer, samples)
	}

	for frame, pair := range path.bus.Frames {
		wet := path.effect.Filter(volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{pair[0], pair[1]}})
		if output == nil {
			buffer[frame] = wet
		} else {
			path.bus.Frames[frame] = mixing.StereoFrame{wet.StaticMatrix[0], wet.StaticMatrix[1]}
		}
	}

	if output != nil {
		path.route.AddReturn(output, path.bus.Frames)
	}

	path.active = false
	return buffer
}
