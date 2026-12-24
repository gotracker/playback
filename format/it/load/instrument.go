package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/heucuva/optional"

	"github.com/gotracker/playback/filter"
	itNote "github.com/gotracker/playback/format/it/note"
	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/note"
	oscillatorImpl "github.com/gotracker/playback/oscillator"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/voice/autovibrato"
	"github.com/gotracker/playback/voice/envelope"
	"github.com/gotracker/playback/voice/fadeout"
	"github.com/gotracker/playback/voice/loop"
	"github.com/gotracker/playback/voice/pcm"
	"github.com/gotracker/playback/voice/pitchpan"
	"github.com/gotracker/playback/voice/types"
)

type convInst[TPeriod period.Period] struct {
	Inst *instrument.Instrument[TPeriod, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]
	NR   []noteRemap
}

type convertITInstrumentSettings struct {
	pluginSlot            optional.Value[uint32]
	sampleBudget          *uint64
	linearFrequencySlides bool
	extendedFilterRange   bool
	useHighPassFilter     bool
	bypassOpenCutoff      bool
	legacyPingPong        bool
	imprecisePingPong     bool
	version               uint32
	foundSwing            bool
}

func convertITInstrumentOldToInstrument[TPeriod period.Period](inst *itfile.IMPIInstrumentOld, pc period.PeriodConverter[TPeriod], sampData []itfile.FullSample, convSettings convertITInstrumentSettings, features []feature.Feature) (map[int]*convInst[TPeriod], error) {
	outInsts := make(map[int]*convInst[TPeriod])

	if err := buildNoteSampleKeyboard(outInsts, inst.NoteSampleKeyboard[:], len(sampData)); err != nil {
		return nil, err
	}

	env := envelope.Envelope[itVolume.Volume]{Enabled: inst.Flags&itfile.IMPIOldFlagUseVolumeEnvelope != 0}
	for _, node := range inst.NodePoints {
		if node.Tick == 0xff {
			break
		}

		env.Values = append(env.Values, envelope.Point[itVolume.Volume]{
			Pos: int(node.Tick),
			Y:   itVolume.Volume(min(node.Magnitude, 64)),
		})
	}

	env.NormalizeTicks(false)
	env.Loop = env.NodeLoop(inst.Flags&itfile.IMPIOldFlagUseVolumeLoop != 0, inst.VolumeLoopStart, inst.VolumeLoopEnd, true)
	env.Sustain = env.NodeLoop(inst.Flags&itfile.IMPIOldFlagUseSustainVolumeLoop != 0, inst.SustainLoopStart, inst.SustainLoopEnd, true)

	for i, ci := range outInsts {
		id := instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{
			FadeOut: fadeout.Settings{
				Mode:   fadeout.ModeAlwaysActive,
				Amount: volume.Volume(inst.Fadeout) / 512,
			},
			VolEnv:               env,
			VolEnvFinishFadesOut: true,
		}

		ii := instrument.Instrument[TPeriod, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{
			Inst: &id,
			Static: instrument.StaticValues[TPeriod, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{
				PC: pc,
			},
		}

		if inst.DuplicateNoteCheck == itfile.DuplicateNoteCheckOn {
			ii.Static.DuplicateCheck = instrument.DuplicateNote
			ii.Static.DuplicateAction = note.ActionCut
		}

		switch inst.NewNoteAction {
		case itfile.NewNoteActionCut:
			ii.Static.NewNoteAction = note.ActionCut
		case itfile.NewNoteActionContinue:
			ii.Static.NewNoteAction = note.ActionContinue
		case itfile.NewNoteActionOff:
			ii.Static.NewNoteAction = note.ActionRelease
		case itfile.NewNoteActionFade:
			ii.Static.NewNoteAction = note.ActionFadeout
		default:
			ii.Static.NewNoteAction = note.ActionCut
		}

		ci.Inst = &ii
		if err := addSampleInfoToConvertedInstrument(ci.Inst, &id, &sampData[i], volume.Volume(1), convSettings, features); err != nil {
			return nil, err
		}

	}

	return outInsts, nil
}

func convertITInstrumentToInstrument[TPeriod period.Period](inst *itfile.IMPIInstrument, pc period.PeriodConverter[TPeriod], sampData []itfile.FullSample, convSettings convertITInstrumentSettings, pluginFilters map[int]filter.Info, features []feature.Feature) (map[int]*convInst[TPeriod], error) {
	outInsts := make(map[int]*convInst[TPeriod])

	if err := buildNoteSampleKeyboard(outInsts, inst.NoteSampleKeyboard[:], len(sampData)); err != nil {
		return nil, err
	}

	var voiceFilter filter.Info
	var pluginSlot uint32
	if (inst.InitialFilterCutoff|inst.InitialFilterResonance)&0x80 != 0 || inst.PitchEnvelope.Flags&0x80 != 0 {
		voiceFilter.Name = "itresonant"
		voiceFilter.Params = filter.ITResonantFilterParams{
			Cutoff:              inst.InitialFilterCutoff,
			Resonance:           inst.InitialFilterResonance,
			ExtendedFilterRange: convSettings.extendedFilterRange,
			Highpass:            convSettings.useHighPassFilter,
			BypassOpenCutoff:    convSettings.bypassOpenCutoff,
		}
	}

	if override, set := convSettings.pluginSlot.Get(); set {
		pluginSlot = override
	} else if inst.MidiChannel >= 0x80 {
		pluginSlot = uint32(inst.MidiChannel) - 0x80
	}

	if pluginSlot != 0 && len(outInsts) == 0 {
		channel := inst.MidiChannel
		if channel >= 128 {
			channel = 0
		}

		plugin := &convInst[TPeriod]{Inst: &instrument.Instrument[TPeriod, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{
			Inst: instrument.Plugin{MIDIChannel: channel}, SampleRate: 8363,
			Static: instrument.StaticValues[TPeriod, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{
				PC:          pc,
				PluginSlot:  pluginSlot,
				MIDIChannel: channel,
				MIDIProgram: inst.MidiProgram,
				MIDIBank:    inst.MidiBank,
				Volume:      64,
				Name:        inst.GetName(),
			},
		}}
		for key, mapping := range inst.NoteSampleKeyboard {
			if mapping.Note < 120 {
				plugin.NR = append(plugin.NR, noteRemap{
					Orig:  note.Semitone(key),
					Remap: note.Semitone(mapping.Note),
				})
			}
		}

		outInsts[0] = plugin
		return outInsts, nil
	}

	separation := int(inst.PitchPanSeparation)
	version := convSettings.version
	upgrade := version != 0 && version < 0x01200000 && !convSettings.foundSwing
	if upgrade && version < 0x01180000 {
		separation = halvePitchPan(separation)
	}

	if version != 0 && version < 0x01260000 {
		separation = halvePitchPan(separation)
	}

	for i, ci := range outInsts {
		id := instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{
			FadeOut: fadeout.Settings{
				Mode:   fadeout.ModeAlwaysActive,
				Amount: volume.Volume(inst.Fadeout) / 1024,
			},
			PitchPan: pitchpan.PitchPan{
				Enabled:    inst.PitchPanSeparation != 0,
				Center:     note.Semitone(inst.PitchPanCenter),
				Separation: float32(separation) / 2,
			},
		}

		ii := instrument.Instrument[TPeriod, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{
			Static: instrument.StaticValues[TPeriod, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{
				PC:                  pc,
				VoiceFilter:         voiceFilter,
				PluginSlot:          pluginSlot,
				MIDIChannel:         inst.MidiChannel,
				MIDIProgram:         inst.MidiProgram,
				MIDIBank:            inst.MidiBank,
				VolumeVariation:     min(uint8(inst.RandomVolumeVariation), 100),
				PanVariation:        min(uint8(inst.RandomPanVariation), 64),
				LegacyPitchPan:      version != 0 && version < 0x01300053,
				ResetCarryOnRelease: version != 0 && version < 0x01320040,
			},
			Inst: &id,
		}

		ii.Static.DuplicateCheck = instrument.DuplicateCheck(inst.DuplicateCheckType)
		switch inst.DuplicateCheckAction {
		case itfile.DuplicateCheckActionOff:
			ii.Static.DuplicateAction = note.ActionRelease
		case itfile.DuplicateCheckActionFade:
			ii.Static.DuplicateAction = note.ActionFadeout
		default:
			ii.Static.DuplicateAction = note.ActionCut
		}

		switch inst.NewNoteAction {
		case itfile.NewNoteActionCut:
			ii.Static.NewNoteAction = note.ActionCut
		case itfile.NewNoteActionContinue:
			ii.Static.NewNoteAction = note.ActionContinue
		case itfile.NewNoteActionOff:
			ii.Static.NewNoteAction = note.ActionRelease
		case itfile.NewNoteActionFade:
			ii.Static.NewNoteAction = note.ActionFadeout
		default:
			ii.Static.NewNoteAction = note.ActionCut
		}

		mixVol := volume.Volume(min(inst.GlobalVolume, 128).Value())
		if !inst.DefaultPan.IsDisabled() {
			pan := uint8(inst.DefaultPan)
			if pan > 64 {
				pan = 32
			}

			ii.Static.Panning.Set(itPanning.FromPan64(pan))
		}

		ci.Inst = &ii
		if err := addSampleInfoToConvertedInstrument(ci.Inst, &id, &sampData[i], mixVol, convSettings, features); err != nil {
			return nil, err
		}

		if err := convertEnvelope(&id.VolEnv, &inst.VolumeEnvelope, convertVolEnvValue); err != nil {
			return nil, err
		}
		id.VolEnvFinishFadesOut = true

		if err := convertEnvelope(&id.PanEnv, &inst.PanningEnvelope, convertPanEnvValue); err != nil {
			return nil, err
		}

		if upgrade {
			ii.Static.VolumeVariation = uint8(min(int(ii.Static.VolumeVariation)*100/64, 100))
		}

		if version != 0 && version < 0x01170250 {
			ii.Static.LegacySwing = true
			ii.Static.PanVariation = (ii.Static.PanVariation + 3) / 4
			if id.PanEnv.Enabled {
				ii.Static.PanVariation = 0
			}
		}

		id.PitchFiltMode = (inst.PitchEnvelope.Flags & 0x80) != 0 // special flag (IT format changes pitch to resonant filter cutoff envelope)
		if err := convertEnvelope(&id.PitchFiltEnv, &inst.PitchEnvelope, convertPitchEnvValue); err != nil {
			return nil, err
		}
	}

	return outInsts, nil
}

func convertVolEnvValue(v int8) itVolume.Volume {
	return itVolume.Volume(min(max(v, 0), 64))
}

func convertPanEnvValue(v int8) itPanning.Panning {
	// IT pan envelope nodes are stored as -32..+32 with 0 at center (ITTECH.TXT)
	// Map to playback panning range 0..MaxPanning with center at DefaultPanning.
	p := (int(v) + 32) * 4
	if p < 0 {
		p = 0
	}

	if p > int(itPanning.MaxPanning) {
		p = int(itPanning.MaxPanning)
	}

	return itPanning.Panning(p)
}

func convertPitchEnvValue(v int8) types.PitchFiltValue {
	return types.PitchFiltValue(min(max(v, -32), 32))
}

func convertEnvelope[T any](outEnv *envelope.Envelope[T], inEnv *itfile.Envelope, convert func(int8) T) error {
	outEnv.Enabled = (inEnv.Flags & itfile.EnvelopeFlagEnvelopeOn) != 0
	outEnv.Carry = inEnv.Flags&0x08 != 0

	outEnv.Values = make([]envelope.Point[T], min(int(inEnv.Count), len(inEnv.NodePoints)))
	for i := range outEnv.Values {
		node := inEnv.NodePoints[i]
		outEnv.Values[i] = envelope.Point[T]{Pos: int(node.Tick), Y: convert(node.Y)}
	}

	outEnv.NormalizeTicks(true)

	outEnv.Loop = outEnv.NodeLoop(inEnv.Flags&itfile.EnvelopeFlagLoopOn != 0, inEnv.LoopBegin, inEnv.LoopEnd, true)
	outEnv.Sustain = outEnv.NodeLoop(inEnv.Flags&itfile.EnvelopeFlagSustainLoopOn != 0, inEnv.SustainLoopBegin, inEnv.SustainLoopEnd, true)

	return nil
}

func buildNoteSampleKeyboard[TPeriod period.Period](noteKeyboard map[int]*convInst[TPeriod], nsk []itfile.NoteSample, samples int) error {
	for o, ns := range nsk {
		si := int(ns.Sample) - 1
		if si < 0 || si >= samples {
			continue
		}

		n := itNote.FromItNote(ns.Note)
		if nn, ok := n.(note.Normal); ok {
			st := note.Semitone(nn)
			ci, ok := noteKeyboard[si]
			if !ok {
				ci = &convInst[TPeriod]{}
				noteKeyboard[si] = ci
			}

			ci.NR = append(ci.NR, noteRemap{
				Orig:  note.Semitone(o),
				Remap: st,
			})
		}
	}

	return nil
}

func getSampleFormat(is16Bit bool, isSigned bool, isBigEndian bool) pcm.SampleDataFormat {
	if is16Bit {
		if isSigned {
			if isBigEndian {
				return pcm.SampleDataFormat16BitBESigned
			}

			return pcm.SampleDataFormat16BitLESigned
		} else if isBigEndian {
			return pcm.SampleDataFormat16BitBEUnsigned
		}

		return pcm.SampleDataFormat16BitLEUnsigned
	} else if isSigned {
		return pcm.SampleDataFormat8BitSigned
	}

	return pcm.SampleDataFormat8BitUnsigned
}

func halvePitchPan(separation int) int {
	if separation < 0 {
		return (separation - 1) / 2
	}

	return (separation + 1) / 2
}

func itAutoVibratoWSToProtrackerWS(vibtype uint8) uint8 {
	switch vibtype & 7 {
	case 0:
		return uint8(oscillatorImpl.WaveTableSelectSineRetrigger)
	case 1:
		return uint8(oscillatorImpl.WaveTableSelectSawtoothRetrigger)
	case 2:
		return uint8(oscillatorImpl.WaveTableSelectSquareRetrigger)
	case 3:
		return uint8(oscillatorImpl.WaveTableSelectRandomRetrigger)
	case 4:
		return uint8(oscillatorImpl.WaveTableSelectInverseSawtoothRetrigger)
	default:
		return uint8(oscillatorImpl.WaveTableSelectSineRetrigger)
	}
}

func addSampleInfoToConvertedInstrument[TPeriod period.Period](ii *instrument.Instrument[TPeriod, itVolume.FineVolume, itVolume.Volume, itPanning.Panning], id *instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning], si *itfile.FullSample, instVol volume.Volume, convSettings convertITInstrumentSettings, features []feature.Feature) error {
	instLen := int(si.Header.Length)
	numChannels := 1

	id.MixingVolume.Set(itVolume.ToItFineVolume(volume.Volume(min(si.Header.GlobalVolume, 64).Value()) * instVol))
	loopMode := loop.ModeDisabled
	loopSettings := loop.Settings{
		Begin: int(min(si.Header.LoopBegin, si.Header.Length)),
		End:   int(min(si.Header.LoopEnd, si.Header.Length)),
	}

	sustainMode := loop.ModeDisabled
	sustainSettings := loop.Settings{
		Begin: int(min(si.Header.SustainLoopBegin, si.Header.Length)),
		End:   int(min(si.Header.SustainLoopEnd, si.Header.Length)),
	}

	bounce := loop.ModeITPingPong
	if convSettings.legacyPingPong {
		bounce = loop.ModePingPong
	}

	if si.Header.Flags.IsLoopEnabled() && loopSettings.Begin < loopSettings.End {
		if si.Header.Flags.IsLoopPingPong() {
			loopMode = bounce
		} else {
			loopMode = loop.ModeNormal
		}
	}

	if si.Header.Flags.IsSustainLoopEnabled() && sustainSettings.Begin < sustainSettings.End {
		if si.Header.Flags.IsSustainLoopPingPong() {
			sustainMode = bounce
		} else {
			sustainMode = loop.ModeNormal
		}
	}

	id.Loop = loop.NewLoop(loopMode, loopSettings)
	id.SustainLoop = loop.NewLoop(sustainMode, sustainSettings)
	if convSettings.imprecisePingPong {
		for _, candidate := range []loop.Loop{id.Loop, id.SustainLoop} {
			if pingPong, ok := candidate.(*loop.PingPong); ok {
				pingPong.Imprecise = true
			}
		}
	}

	if si.Header.Flags.IsStereo() {
		numChannels = 2
	}

	if remaining := convSettings.sampleBudget; remaining != nil {
		cost := sampleConversionBytes(si.Header, numChannels, features)
		if cost > *remaining {
			return errors.New("MPTM: aggregate sample conversion limit exceeded")
		}

		*remaining -= cost
	}

	data, format, err := decodeSample(si, numChannels)
	if err != nil {
		return err
	}

	samp, err := instrument.NewSample(data, instLen, numChannels, format, features)
	if err != nil {
		return err
	}

	id.Sample = samp

	ii.Static.Filename = si.Header.GetFilename()
	ii.Static.Name = si.Header.GetName()
	ii.SampleRate = frequency.Frequency(si.Header.C5Speed)
	ii.Static.AutoVibrato = autovibrato.AutoVibratoConfig[TPeriod]{
		PC:                ii.Static.PC,
		Enabled:           si.Header.VibratoDepth&127 != 0 && si.Header.VibratoSpeed != 0,
		Sweep:             int(si.Header.VibratoSweep),
		WaveformSelection: itAutoVibratoWSToProtrackerWS(si.Header.VibratoType),
		Depth:             float32(si.Header.VibratoDepth & 127),
		Rate:              int(si.Header.VibratoSpeed),
		FactoryName:       "autovibrato",
	}

	ii.Static.Volume = itVolume.Volume(si.Header.Volume)

	if ii.SampleRate == 0 {
		ii.SampleRate = 8363.0
	}

	if pan := si.Header.DefaultPan; !pan.IsDisabled() {
		id.Panning.Set(itPanning.FromPan64(uint8(pan & 0x7f)))
	}

	return nil
}

func sampleConversionBytes(sample itfile.Sample, channels int, features []feature.Feature) uint64 {
	wide := sample.Flags.Is16Bit()
	width := uint64(0)
	if channels > 1 || sample.Flags.IsCompressed() || sample.ConvertFlags.IsSampleDelta() || wide && sample.ConvertFlags.IsByteDelta() {
		width = 1
		if wide {
			width = 2
		}
	}

	source := getSampleFormat(wide, sample.ConvertFlags.IsSignedSamples(), sample.ConvertFlags.IsBigEndian())
	if target := instrument.SampleFormat(source, features); target != source {
		switch target {
		case pcm.SampleDataFormatNative, pcm.SampleDataFormat32BitLEFloat, pcm.SampleDataFormat32BitBEFloat:
			width = max(width, 4)
		case pcm.SampleDataFormat64BitLEFloat, pcm.SampleDataFormat64BitBEFloat:
			width = max(width, 8)
		case pcm.SampleDataFormat16BitLEUnsigned, pcm.SampleDataFormat16BitLESigned, pcm.SampleDataFormat16BitBEUnsigned, pcm.SampleDataFormat16BitBESigned:
			width = max(width, 2)
		default:
			width = max(width, 1)
		}
	}

	return uint64(sample.Length) * uint64(channels) * width
}

func decodeSample(sample *itfile.FullSample, channels int) ([]byte, pcm.SampleDataFormat, error) {
	flags := sample.Header.ConvertFlags
	wide := sample.Header.Flags.Is16Bit()
	width := 1
	if wide {
		width = 2
	}

	frames := int(sample.Header.Length)
	if frames < 0 || frames > math.MaxInt/(channels*width) {
		return nil, 0, fmt.Errorf("IT sample length %d exceeds addressable size", sample.Header.Length)
	}

	if sample.Header.Flags.IsCompressed() {
		data, err := unpackSample(sample.Data, frames, width, channels, flags.IsSampleDelta())
		return data, getSampleFormat(wide, true, false), err
	}

	byteDelta := wide && flags.IsByteDelta()
	delta := flags.IsSampleDelta() || byteDelta
	bigEndian := flags.IsBigEndian() && !byteDelta
	format := getSampleFormat(wide, flags.IsSignedSamples() || delta, bigEndian)
	planeSize := frames * width
	data := sample.Data
	if len(data) < planeSize*channels {
		if sample.Header.Flags.DoesSampleExist() {
			return nil, format, io.ErrUnexpectedEOF
		}

		return nil, format, nil
	}

	if !delta && channels == 1 {
		return data, format, nil
	}

	out := make([]byte, planeSize*channels)
	var order binary.ByteOrder = binary.LittleEndian
	if bigEndian {
		order = binary.BigEndian
	}

	for lane := range channels {
		plane := data[lane*planeSize : (lane+1)*planeSize]
		var predictor uint16
		for frame := range frames {
			src, dst := frame*width, (frame*channels+lane)*width
			switch {
			case !delta:
				copy(out[dst:dst+width], plane[src:src+width])
			case !wide || byteDelta:
				for offset := range width {
					predictor += uint16(plane[src+offset])
					out[dst+offset] = byte(predictor)
				}
			default:
				predictor += order.Uint16(plane[src:])
				order.PutUint16(out[dst:], predictor)
			}
		}
	}

	return out, format, nil
}

func itReadbits(n int8, r io.ByteReader, bitnum *uint32, bitbuf *uint32) (uint32, error) {
	var value uint32 = 0
	var i uint32 = uint32(n)

	// this could be better
	for i > 0 {
		i--
		if *bitnum == 0 {
			b, err := r.ReadByte()
			if err != nil {
				return value >> (32 - n), err
			}
			*bitbuf = uint32(b)
			*bitnum = 8
		}
		value >>= 1
		value |= (*bitbuf) << 31
		(*bitbuf) >>= 1
		(*bitnum)--
	}

	return value >> (32 - n), nil
}

func unpackSample(data []byte, frames, width, channels int, doubleDelta bool) ([]byte, error) {
	if uint64(frames)*uint64(channels) > uint64(len(data))*8 {
		return nil, io.ErrUnexpectedEOF
	}

	out := make([]byte, frames*width*channels)
	for lane := range channels {
		for start := 0; start < frames; {
			if len(data) < 2 {
				return nil, io.ErrUnexpectedEOF
			}

			size := int(binary.LittleEndian.Uint16(data))
			data = data[2:]
			if size > len(data) {
				return nil, io.ErrUnexpectedEOF
			}

			count := min(frames-start, 0x8000/width)
			dst := out[(start*channels+lane)*width:]
			if err := unpackBlock(data[:size], dst, count, width, channels, doubleDelta); err != nil {
				return nil, fmt.Errorf("IT channel %d at frame %d: %w",
					lane,
					start,
					err)
			}

			data = data[size:]
			start += count
		}
	}

	return out, nil
}

func unpackBlock(data, dst []byte, count, width, channels int, doubleDelta bool) error {
	input := bytes.NewReader(data)
	var bits, buffer uint32
	var first, second uint16
	depth := uint32(8 * width)
	bitWidth := depth + 1
	for frame := 0; frame < count; {
		if bitWidth > depth+1 {
			return fmt.Errorf("invalid IT bit width %d",
				bitWidth)
		}

		value, err := itReadbits(int8(bitWidth), input, &bits, &buffer)
		if err != nil {
			return err
		}

		sign := uint32(1) << (bitWidth - 1)
		var change uint32
		switch {
		case bitWidth == depth+1 && value&sign != 0:
			bitWidth = (value &^ sign) + 1
			continue
		case bitWidth <= 6 && value == sign:
			code, err := itReadbits(int8(2+width), input, &bits, &buffer)
			if err != nil {
				return err
			}

			change = code + 1
		case bitWidth > 6 && bitWidth <= depth && value >= sign-depth/2 && value < sign+depth/2:
			change = value - (sign - depth/2) + 1
		}

		if change != 0 {
			if change >= bitWidth {
				change++
			}

			bitWidth = change
			continue
		}

		first += uint16((value ^ sign) - sign)
		second += first
		result := first
		if doubleDelta {
			result = second
		}

		offset := frame * channels * width
		if width == 1 {
			dst[offset] = byte(result)
		} else {
			binary.LittleEndian.PutUint16(dst[offset:], result)
		}

		frame++
	}

	return nil
}
