package machine

import (
	"errors"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/output"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
)

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) DrainSpeakers(out *sampler.Sampler) (int, error) {
	if out == nil || out.OnSpeakers == nil {
		return 0, errors.New("speaker drain requires OnSpeakers")
	}

	more, err := m.DrainPremix(out)
	if err != nil || !more {
		return 0, err
	}

	return len(m.rack.inputs[0]), nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) renderRack(out *sampler.Sampler, tail int) (*output.PremixData, error) {
	rack := m.rack
	channels, rate := out.Mixer().Channels, out.SampleRate
	if out.Stereo != nil && out.Stereo.Graph != nil {
		return nil, errors.New("a stereo bus graph cannot be shared across card outputs")
	}

	if rack.matrix == nil || rack.rate != rate || rack.channels != channels || rack.headphones != out.Headphones || rack.bass != out.BassFeed {
		matrix, err := mixing.NewSpeakerMatrix(rack.widths, channels, rate, out.Headphones, out.BassFeed)
		if err != nil {
			return nil, err
		}

		rack.matrix, rack.rate, rack.channels = matrix, rate, channels
		rack.headphones, rack.bass = out.Headphones, out.BassFeed
	}

	inner := rack.internal
	inner.SampleRate = rate
	inner.RenderPeriodFrames = out.RenderPeriodFrames
	inner.Mixer().DisableBlockVoices = out.Mixer().DisableBlockVoices
	frame, err := m.prepareRenderFrame(inner, tail)
	if err != nil {
		return nil, err
	}

	frames := frame.details.Samples
	frame.renderRow.Order, frame.renderRow.Row, frame.renderRow.Tick = int(m.ticker.current.Order), int(m.ticker.current.Row), m.ticker.current.Tick
	if frame.renderRow.Tick == 0 && tail == 0 {
		frame.renderRow.RowText = m.rowStringer
	}

	frame.details.Telemetry = out.Mixer().Telemetry
	if out.Stereo != nil {
		frame.details.Telemetry = out.Stereo.Telemetry
	}
	if stats := frame.details.Telemetry; stats != nil {
		stats.Voices = mixing.VoiceCounts{}
		stats.VoiceSteals = m.voiceSteals
	}

	if m.pool.slots != nil && !frame.draining {
		m.selectVoices(frame)
	}

	var prefix []volume.Volume
	if tail == 0 && m.sampleMix != nil && !m.sampleMix.GlobalVolumeOnSamples {
		prefix = m.buffers.global.prepare(rate, frames, m.gv.ToVolume(), m.mv, m.sampleMix.LegacyGlobalRamp)
	}

	rack.pending = 0
	for number := range rack.cards {
		card := &rack.cards[number]
		if tail == 0 {
			sampleGain, global := card.audio.Gains.Split(m.gv.ToVolume(), m.sampleMix)
			frame.sampleGain = sampleGain
			card.lastGain = global * m.mv * card.master
		}

		card.audio.SetPlaybackRate(rate)
		frame.card, frame.stereo = number, &card.bus
		card.bus.DisableBlockVoices = inner.Mixer().DisableBlockVoices
		card.bus.Telemetry = frame.details.Telemetry
		if out.Stereo != nil {
			card.bus.Route, card.bus.DisableBlockVoices = out.Stereo.Route, out.Stereo.DisableBlockVoices
		} else {
			card.bus.Route = nil
		}

		effects := &m.echoes
		if number != 0 {
			effects = &card.effects
			effects.tickFrames, effects.bpm = m.echoes.tickFrames, m.echoes.bpm
			effects.timeline.external = m.echoes.timeline.external
			card.bus.Begin(frames, 1)
			card.bus.SetMixProfile(m.us.MixProfile)
			if m.sampleMix != nil {
				card.bus.BeginIntegerMix()
			}
		}

		if effects.periodFrames != out.RenderPeriodFrames {
			effects.periodFrames, effects.periodPhase = out.RenderPeriodFrames, 0
		}

		card.offset.SetRenderPeriod(effects.periodFrames, effects.periodPhase)
		if _, err := m.renderVoices(frame); err != nil {
			return nil, err
		}

		if card.audio.Filter != nil || !card.bus.ApplyMonoDAC(card.audio.DAC) {
			card.audio.Stereo(card.bus.Frames)
		}

		if tail == 0 && card.audio.FM != settings.FMOff && m.ms.OPL2Enabled {
			frame.details.Buffer = &card.buffer
			data, _, err := card.fm.RenderTick(frame.centerPan(m.us.MixProfile), frame.details)
			if err != nil {
				return nil, err
			}

			data.Volume = card.audio.Gains.SynthVolume(data.Volume, frame.sampleGain)
			if err := card.bus.AddPremix(data); err != nil {
				return nil, err
			}

			frame.details.Buffer = nil
		}

		if m.sampleMix != nil {
			card.bus.UseIntegerOutput()
		}

		card.bus.ApplyMasterRamp(card.lastGain, prefix)
		rack.inputs[number] = card.bus.Frames
	}

	samples := rack.matrix.MixSeparated(rack.inputs, frames, out.StereoSeparation)
	switch {
	case out.OnSpeakers != nil:
		out.OnSpeakers(frame.renderRow, samples)
	case out.Stereo != nil:
		bus := out.Stereo
		bus.Begin(frames, 1)
		for index := range bus.Frames {
			bus.Frames[index] = mixing.StereoFrame{samples[index*2], samples[index*2+1]}
		}

		bus.ApplyMaster(1)
		if rack.pending > 0 {
			rack.drain.SampleRate, rack.drain.StereoSeparation = rate, out.StereoSeparation
			rack.drain.RenderPeriodFrames, rack.drain.Headphones = out.RenderPeriodFrames, out.Headphones
			bus.SetVoiceTails(m, rack.pending)
		}

		if out.OnStereo != nil {
			out.OnStereo(frame.renderRow, bus)
		}

	default:
		stem := mixing.Data{SamplesLen: frames, Volume: 1, Data: make(mixing.MixBuffer, frames), PanMatrix: volume.Matrix{Channels: channels, StaticMatrix: volume.StaticMatrix{1, 1, 1, 1}}}
		for index := range stem.Data {
			stem.Data[index].Channels = channels
			copy(stem.Data[index].StaticMatrix[:channels], samples[index*channels:])
		}

		return &output.PremixData{SamplesLen: frames, MixerVolume: 1, Userdata: &frame.renderRow, Data: []mixing.ChannelData{{stem}}}, nil
	}

	return nil, nil
}
