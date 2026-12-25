package machine

import (
	"errors"
	"fmt"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/plugin"
)

type echoSlot struct {
	inputLatency, outputLatency, returnDelay int
	latencyTarget                            *echoSlot
	processor                                plugin.Processor
	lastParameters                           map[int]float32
	hosted                                   bool
	plate                                    bool
	depth                                    uint8
	settings                                 filter.EchoFilterSettings
	mix                                      filter.SlotMix
	initialDryRatio                          float32
	paths                                    []*echoPath
}

type echoPath struct {
	swapOffset                        mixing.SampleOffsets
	inputDelay, outputDelay, dryDelay frameDelay
	processor                         plugin.Processor
	processed                         []mixing.StereoFrame
	context                           plugin.Context
	plate                             *mixing.SongReverb
	depth                             uint8
	rate                              frequency.Frequency
	route                             mixing.SourceRoute
	effect                            filter.EchoFilter
	bus                               mixing.StereoMixer
	st3                               *mixing.ST3Mixer
	active                            bool
	separation                        float32
}

type echoSlots struct {
	masterDelay  frameDelay
	stemDelays   []stemDelay
	timeline     timeline
	tickFrames   int
	periodFrames int
	periodPhase  int
	bpm          int
	channels     []uint32
	slots        []*echoSlot
	rate         frequency.Frequency
}

func (rack *echoSlots) setup(data any, missing func(filter.PluginID), host plugin.VST2Host, overrides plugin.SlotHost) error {
	provider, ok := data.(interface {
		GetFilterPlugins() (map[int]filter.Info, []uint32)
	})
	var plugins map[int]filter.Info
	if ok {
		plugins, rack.channels = provider.GetFilterPlugins()
	}

	if len(plugins) == 0 && overrides == nil {
		return nil
	}

	reported := make(map[filter.PluginID]bool)
	for slot := range 250 {
		info, present := plugins[slot]
		var processor plugin.Processor
		var handled bool
		if overrides != nil {
			var err error
			processor, handled, err = overrides.OpenSlot(uint32(slot+1), info.Saved, &info.Slot)
			if err != nil {
				return err
			}
		}

		if !present && !handled || handled && processor == nil {
			continue
		}

		hosted := handled
		if !handled {
			processor = plugin.NewBuiltin(info.Saved)
			if plugin.IsMIDIIO(info.Saved) {
				processor = plugin.OpenMIDI(host, info.Saved)
				hosted = processor != nil
			} else if processor == nil && host != nil {
				if instance := plugin.OpenVST2(host, info.Saved, &info.Slot); instance != nil {
					processor, hosted = instance, true
				}
			}
		}

		params, ok := info.Params.(filter.EchoFilterSettings)
		if processor == nil && (!ok || info.Name != "echo") {
			if missing != nil && info.Saved != nil && !reported[info.Saved.PluginID] {
				reported[info.Saved.PluginID] = true
				missing(info.Saved.PluginID)
			}

			continue
		}

		if len(rack.slots) < 251 {
			slots := make([]*echoSlot, 251)
			copy(slots, rack.slots)
			rack.slots = slots
		}

		rack.slots[slot+1] = &echoSlot{settings: params, mix: info.Slot, initialDryRatio: info.Slot.DryRatio, processor: processor, hosted: hosted}
	}

	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) Close() error {
	if m.echoes.timeline.closed {
		return nil
	}

	m.NotifyTransport(plugin.Stop)
	m.echoes.timeline.closed = true
	result := m.echoes.close()
	if m.rack != nil {
		for number := 1; number < len(m.rack.cards); number++ {
			result = errors.Join(result, m.rack.cards[number].effects.close())
		}
	}

	return result
}

func (rack *echoSlots) close() error {
	var result error
	for _, slot := range rack.slots {
		if slot == nil {
			continue
		}

		if hosted, ok := slot.processor.(interface{ Close() error }); ok {
			result = errors.Join(result, hosted.Close())
			slot.mix.Flags |= 2
		}
	}

	return result
}

type PluginControl interface {
	SetPluginParameter(slot uint32, parameter int, value float32) bool
}

func (processor *echoSlot) SendEvent(event plugin.MIDIEvent) {
	if processor.mix.Flags&2 != 0 {
		return
	}

	if receiver, ok := processor.processor.(plugin.EventTarget); ok {
		receiver.SendEvent(event)
	} else if event.SysEx != nil {
		processor.SendSysEx(event.SysEx)
	} else {
		processor.SendMIDI(event.Short)
	}
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetPluginParameter(slot uint32, parameter int, value float32) bool {
	if slot == 0 || slot >= uint32(len(m.echoes.slots)) {
		return false
	}

	processor := m.echoes.slots[slot]
	if processor == nil || !processor.SetParameter(parameter, value) {
		return false
	}

	if m.rack != nil {
		for number := 1; number < len(m.rack.cards); number++ {
			slots := m.rack.cards[number].effects.slots
			if int(slot) < len(slots) && slots[slot] != nil {
				slots[slot].SetParameter(parameter, value)
			}
		}
	}

	return true
}

func (processor *echoSlot) SendMIDI(message [3]byte) {
	if processor.mix.Flags&2 != 0 {
		return
	}

	if receiver, ok := processor.processor.(interface{ SendMIDI([3]byte) }); ok {
		receiver.SendMIDI(message)
	}
}

func (processor *echoSlot) SendSysEx(message []byte) {
	if receiver, ok := processor.processor.(plugin.SysExTarget); ok && processor.mix.Flags&2 == 0 {
		receiver.SendSysEx(message)
	}
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) macroSlot(ch index.Channel) *echoSlot {
	if int(ch) < 0 || int(ch) >= len(m.channels) {
		return nil
	}

	number := m.us.InstrumentRoutes[m.channels[ch].prev.InstrumentNumber]
	if number == 0 && int(ch) < len(m.echoes.channels) {
		number = m.echoes.channels[ch]
	}

	if number == 0 || number > 250 {
		if inst := m.channels[ch].target.Inst; inst != nil {
			number = inst.Static.PluginSlot
		}
	}

	if number == 0 || number >= uint32(len(m.echoes.slots)) {
		return nil
	}

	if m.rack != nil && m.rack.assignment[ch] != 0 {
		slots := m.rack.cards[m.rack.assignment[ch]].effects.slots
		if int(number) < len(slots) && slots[number] != nil {
			return slots[number]
		}
	}

	return m.echoes.slots[number]
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SendChannelMIDI(ch index.Channel, message []byte) error {
	slot := m.macroSlot(ch)
	if slot == nil || len(message) == 0 {
		return nil
	}

	if message[0] == 0xf0 {
		slot.SendSysEx(message)
	} else if len(message) <= 3 {
		var short [3]byte
		copy(short[:], message)
		slot.SendMIDI(short)
	}

	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelPluginDryRatio(ch index.Channel, ratio float32) {
	if slot := m.macroSlot(ch); slot != nil {
		slot.mix.DryRatio = ratio
	}
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelPluginParameter(ch index.Channel, parameter int, value float32) error {
	if slot := m.macroSlot(ch); slot != nil {
		if device, ok := slot.processor.(interface {
			SetMIDIParameter(int, float32, func(byte) byte) bool
		}); ok {
			if slot.mix.Flags&2 == 0 {
				device.SetMIDIParameter(parameter, value, func(token byte) byte {
					return m.MIDIMacroValue(ch, token)
				})
			}

			return nil
		}

		slot.SetParameter(parameter, value)
	}

	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) ApplyParameterControl(ch index.Channel, slot uint32, parameter int, target float32, smooth bool) error {
	if slot == 0 || slot >= uint32(len(m.echoes.slots)) || m.echoes.slots[slot] == nil {
		return nil
	}

	if smooth {
		left := m.TicksLeftOnRow() + m.repeats*(m.tempo+m.extraTicks)
		if left > 1 {
			if _, isolated := m.echoes.slots[slot].processor.(seekProcessor); isolated {
				return nil
			}

			current, err := m.getChannel(ch)
			if err != nil {
				return err
			}

			tick := m.ticker.current.Tick
			if tick == 0 {
				value, ok := m.echoes.slots[slot].parameter(parameter)
				if !ok {
					return fmt.Errorf("MPTM: cannot read slot %d parameter %d for PCS", slot, parameter)
				}

				current.target.ParameterStart = value
			}

			start := current.target.ParameterStart
			target = start + (target-start)*float32(tick+1)/float32(tick+left)
		}
	}

	if !m.SetPluginParameter(slot, parameter, target) {
		return fmt.Errorf("MPTM: cannot write slot %d parameter %d", slot, parameter)
	}

	return nil
}

func (processor *echoSlot) parameter(parameter int) (float32, bool) {
	if processor.processor == nil {
		return processor.settings.GetParameter(parameter)
	}

	if source, ok := processor.processor.(interface{ GetParameter(int) (float32, bool) }); ok {
		if value, available := source.GetParameter(parameter); available {
			return value, true
		}
	}

	value, ok := processor.lastParameters[parameter]
	return value, ok
}

func (processor *echoSlot) SetParameter(parameter int, value float32) bool {
	if adapter, ok := processor.processor.(*plugin.VST2); ok {
		return adapter.SetParameter(parameter, value)
	}

	if processor.processor != nil {
		if !processor.processor.SetParameter(parameter, value) {
			return false
		}

		if processor.lastParameters == nil {
			processor.lastParameters = make(map[int]float32)
		}

		processor.lastParameters[parameter] = value
		return true
	}

	if !processor.settings.SetParameter(parameter, value) {
		return false
	}

	for _, path := range processor.paths {
		path.effect.ApplySettings(processor.settings)
	}

	return true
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

func (rack *echoSlots) enablePlate(depth uint8) {
	if rack.slots == nil {
		rack.slots = make([]*echoSlot, 1)
	}

	if rack.slots[0] == nil {
		rack.slots[0] = &echoSlot{plate: true, depth: depth}
	}
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelReverb(ch index.Channel, enabled bool) error {
	return withChannel(m, ch, func(channel *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if m.us.SongReverbOverride.IsSet() {
			return nil
		}

		if enabled {
			m.echoes.enablePlate(m.us.SongReverbDepth)
		}

		channel.reverb = enabled
		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) echoSend(slot int, output *mixing.StereoMixer, draining bool) *echoPath {
	if len(m.echoes.slots) == 0 {
		return nil
	}
	var plugin uint32
	var reverb bool
	if slot < len(m.actualOutputs) {
		plugin, reverb = m.channels[slot].pluginSlot, m.channels[slot].reverb
	} else {
		entry := &m.pastNotes[slot-len(m.actualOutputs)]
		plugin, reverb = entry.pluginSlot, entry.reverb
	}

	if plugin == 0 && !reverb {
		return nil
	}

	send := m.echoes.slots[plugin]
	if m.rack != nil {
		if number := m.rack.assignment[slot]; number != 0 {
			effects := &m.rack.cards[number].effects
			if plugin == 0 {
				effects.enablePlate(m.us.SongReverbDepth)
			}

			if int(plugin) >= len(effects.slots) || effects.slots[plugin] == nil {
				return nil
			}

			send = effects.slots[plugin]
		}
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
	if slot.processor != nil {
		route = mixing.SourceRoute{}
	}

	var idle *echoPath
	for _, path := range slot.paths {
		if path.route.Equal(route) {
			return path
		}

		if !path.active && path.pending() == 0 && !path.swapOffset.Active() {
			idle = path
		}
	}

	if idle == nil {
		idle = &echoPath{processor: slot.processor, effect: filter.EchoFilter{EchoFilterSettings: slot.settings}}
		if slot.plate {
			idle.depth = slot.depth
			if idle.depth == 0 {
				idle.depth = 8
			}
		}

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
	if slot.processor != nil {
		slot.context.Rate = int(rate)
	} else if slot.depth == 0 {
		slot.effect.SetPlaybackRate(rate)
	} else if slot.rate != rate {
		slot.plate = mixing.NewSongReverb(int(rate), slot.depth)
		slot.rate = rate
	}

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

func (path *echoPath) pending() int {
	return max(path.inputDelay.pending, path.outputDelay.pending, path.processorPending(), path.swapOffset.Pending())
}

func (path *echoPath) processorPending() int {
	if path.processor != nil {
		return max(path.processor.PendingFrames(), path.dryDelay.pending)
	}

	if path.plate != nil {
		return path.plate.PendingFrames()
	}

	return path.effect.PendingFrames()
}

func (rack *echoSlots) pending() int {
	frames := rack.masterDelay.pending
	for index := range rack.stemDelays {
		frames = max(frames, rack.stemDelays[index].pending)
	}

	for _, slot := range rack.slots {
		if slot != nil && slot.mix.Flags&2 == 0 {
			for _, path := range slot.paths {
				frames = max(frames, path.pending())
			}
		}
	}

	return frames
}

func flattenEchoInput(samples int, stems mixing.ChannelData) mixing.MixBuffer {
	for idx := range stems {
		if flush := stems[idx].Flush; flush != nil {
			flush()
			stems[idx].Flush = nil
		}
	}

	var prior mixing.MixBuffer
	prior.Flatten(samples, []mixing.ChannelData{stems})
	return prior
}

func (path *echoPath) takeMaster(output *mixing.StereoMixer, stems mixing.ChannelData, previous *echoPath) mixing.ChannelData {
	if previous == nil && output == nil {
		for idx, sample := range flattenEchoInput(len(path.bus.Frames), stems) {
			pair := sample.AsStereo().StaticMatrix
			path.bus.Frames[idx][0] += pair[0]
			path.bus.Frames[idx][1] += pair[1]
		}

		return nil
	}

	if previous != nil {
		output = &previous.bus
	}

	for idx, pair := range output.Frames {
		path.bus.Frames[idx][0] += pair[0]
		path.bus.Frames[idx][1] += pair[1]
	}

	clear(output.Frames)
	return stems
}

func (rack *echoSlots) mix(output *mixing.StereoMixer, samples int, rate frequency.Frequency, stems mixing.ChannelData) mixing.ChannelData {
	rack.rate = rate
	for _, slot := range rack.slots {
		if slot == nil {
			continue
		}

		for _, path := range slot.paths {
			if path.swapOffset.Active() {
				path.begin(samples, rate, path.separation, output)
			}

			if path.active {
				if path.st3 != nil {
					path.st3.Render(path.bus.Frames)
				}

				path.swapOffset.SetRenderPeriod(rack.periodFrames, rack.periodPhase)
				path.bus.FinishIntegerMix(&path.swapOffset)
			}
		}
	}

	if rack.periodFrames > 0 {
		rack.periodPhase = (rack.periodPhase + samples) % rack.periodFrames
	}

	if len(rack.slots) > 0 {
		latency := rack.alignInputs(output, samples, int(rate))
		if output != nil {
			rack.stemDelays = nil
			rack.masterDelay.apply(output.Frames, latency)
		} else {
			rack.masterDelay = frameDelay{}
			stems = rack.alignStems(stems, samples, latency)
		}
	}

	var master *echoPath
	for number, slot := range rack.slots {
		if slot == nil {
			continue
		}

		var next *echoSlot
		if dest := slot.mix.Output - 0x80 + 1; slot.mix.Output >= 0x80 && dest > uint32(number) && dest < uint32(len(rack.slots)) {
			next = rack.slots[dest]
		}

		var masterInput *echoPath
		if slot.processor != nil && slot.mix.Flags&2 == 0 {
			path := slot.path(mixing.SourceRoute{})
			path.begin(samples, rate, 1, output)
			path.context.Target = nil
			if next != nil {
				path.context.Target = next
			}
		}

		if slot.mix.Flags&1 != 0 {
			masterInput = slot.path(mixing.SourceRoute{})
			masterInput.begin(samples, rate, 1, output)
			if masterInput != master {
				stems = masterInput.takeMaster(output, stems, master)
			}
		}

		for _, path := range slot.paths {
			if !path.active && path.pending() == 0 {
				continue
			}

			if path == master {
				master = nil
			}

			var destination *echoPath
			if next != nil {
				destination = next.path(path.route)
				destination.begin(samples, rate, path.separation, output)
			} else if path.route.Equal(mixing.SourceRoute{}) {
				destination = master
			}

			if path == masterInput {
				master = destination
			}

			path.context.BPM = rack.bpm
			path.context.ExternalBPM = rack.timeline.external
			path.context.TickFrames = rack.tickFrames
			path.outputDelay.resize(slot.returnDelay)
			if buffer, subtractMiddle := path.mix(output, samples, rate, slot.mix, destination); buffer != nil {
				if subtractMiddle {
					for frame, sample := range flattenEchoInput(samples, stems) {
						pair := sample.AsStereo().StaticMatrix
						middle := pair[0] + pair[1]
						buffer[frame].StaticMatrix[0] -= middle
						buffer[frame].StaticMatrix[1] -= middle
					}
				}

				unity := volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, 1}}
				stems = append(stems, mixing.Data{Data: buffer, PanMatrix: unity, Volume: 1, SamplesLen: samples})
			}
		}
	}

	return stems
}

func (path *echoPath) alignDry(rate int) {
	source, ok := path.processor.(interface{ LatencyFrames() int })
	if !ok {
		return
	}

	path.dryDelay.apply(path.bus.Frames, min(max(source.LatencyFrames(), 0), rate*10))
}

func (path *echoPath) mix(output *mixing.StereoMixer, samples int, rate frequency.Frequency, slot filter.SlotMix, destination *echoPath) (mixing.MixBuffer, bool) {
	sending := path.active
	path.begin(samples, rate, path.separation, output)
	mixAudio := path.plate == nil && slot.Flags&2 == 0
	if path.plate != nil {
		path.plate.ProcessSend(path.bus.Frames, sending)
	} else if path.processor != nil && mixAudio {
		if cap(path.processed) < samples {
			path.processed = make([]mixing.StereoFrame, samples)
		}

		path.processed = path.processed[:samples]
		path.processor.Process(path.bus.Frames, path.processed, path.context)
		path.alignDry(int(rate))
		if hosted, ok := path.processor.(interface {
			Bypassed() bool
			HasOutput() bool
		}); ok {
			mixAudio = !hosted.Bypassed() && hosted.HasOutput()
		}
	}

	var buffer mixing.MixBuffer
	if output == nil && destination == nil {
		buffer = make(mixing.MixBuffer, samples)
	}

	mix := prepareSlotMix(slot)
	subtractMiddle := mixAudio && slot.Mode == 4
	for frame, pair := range path.bus.Frames {
		result := pair
		if mixAudio {
			if path.processor != nil {
				result = mix.frame(pair, path.processed[frame])
			} else {
				result = mix.frame(pair, path.effect.FilterStereo(pair))
			}

			if subtractMiddle {
				var prior mixing.StereoFrame
				if destination != nil {
					prior = destination.bus.Frames[frame]
				} else if output != nil && path.route.Equal(mixing.SourceRoute{}) {
					prior = output.Frames[frame]
				}

				middle := prior[0] + prior[1]
				result[0] -= middle
				result[1] -= middle
			}
		}

		result = path.outputDelay.shift(result)
		if destination != nil {
			destination.bus.Frames[frame][0] += result[0]
			destination.bus.Frames[frame][1] += result[1]
		} else if output == nil {
			buffer[frame] = volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{result[0], result[1]}}
		} else {
			path.bus.Frames[frame] = result
		}
	}

	if output != nil && destination == nil {
		path.route.AddReturn(output, path.bus.Frames)
	}

	path.active = false
	return buffer, subtractMiddle
}

type slotMix struct {
	wet, dry volume.Volume
	mode     uint8
	addDry   bool
}

func prepareSlotMix(slot filter.SlotMix) slotMix {
	gain := volume.Volume(slot.Gain) * 0.1
	if gain == 0 {
		gain = 1
	}

	dry := volume.Volume(slot.DryRatio)
	wet := 1 - dry
	if slot.Mode == 6 {
		dry = 1
	}

	if slot.Flags&8 != 0 {
		wet = 2*wet - 1
		dry = -wet
		if slot.Mode == 5 {
			gain /= 2
		}
	}

	return slotMix{wet: wet * gain, dry: dry * gain, mode: slot.Mode, addDry: slot.Flags&4 != 0 && slot.Mode != 6}
}

func (mix slotMix) frame(input, effect mixing.StereoFrame) mixing.StereoFrame {
	wet, dry := mix.wet, mix.dry
	var result mixing.StereoFrame
	for side := range result {
		switch mix.mode {
		case 1:
			result[side] = input[side] - effect[side]*wet
		case 2:
			result[side] = effect[side] - input[side]*dry
		case 3:
			result[side] = input[side]*wet - effect[side]
		case 4:
			result[side] = effect[side]*wet - input[1-side]
		case 5:
			result[side] = (effect[side]-input[side])*wet + (input[1-side]-effect[1-side])*dry
			if side == 1 {
				result[side] = -result[side]
			}

		default:
			result[side] = effect[side]*wet + input[side]*dry
		}

		if mix.addDry {
			result[side] += input[side]
		}
	}
	return result
}
