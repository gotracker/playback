package load

import (
	"errors"
	"fmt"
	"io"
	"strings"

	xmfile "github.com/gotracker/goaudiofile/music/tracked/xm"
	"github.com/heucuva/optional"

	"github.com/gotracker/playback/format/common"
	xmChannel "github.com/gotracker/playback/format/xm/channel"
	xmLayout "github.com/gotracker/playback/format/xm/layout"
	xmPanning "github.com/gotracker/playback/format/xm/panning"
	xmPeriod "github.com/gotracker/playback/format/xm/period"
	xmSettings "github.com/gotracker/playback/format/xm/settings"
	xmSystem "github.com/gotracker/playback/format/xm/system"
	xmVolume "github.com/gotracker/playback/format/xm/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/oscillator"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/autovibrato"
	"github.com/gotracker/playback/voice/envelope"
	"github.com/gotracker/playback/voice/fadeout"
	"github.com/gotracker/playback/voice/loop"
	"github.com/gotracker/playback/voice/pcm"
)

func moduleHeaderToHeader(fh *xmfile.ModuleHeader, linearSlides bool) (*xmLayout.Header, error) {
	if fh == nil {
		return nil, errors.New("file header is nil")
	}
	head := xmLayout.Header{
		Name:             fh.GetName(),
		InitialSpeed:     int(fh.DefaultSpeed),
		InitialTempo:     int(fh.DefaultTempo),
		GlobalVolume:     xmVolume.DefaultXmVolume,
		MixingVolume:     xmVolume.DefaultXmMixingVolume,
		LinearFreqSlides: linearSlides,
		InitialOrder:     0,
	}
	return &head, nil
}

func xmAutoVibratoWSToProtrackerWS(vibtype uint8) uint8 {
	switch vibtype {
	case 0:
		return uint8(oscillator.WaveTableSelectSineRetrigger)
	case 1:
		return uint8(oscillator.WaveTableSelectSquareRetrigger)
	case 2:
		return uint8(oscillator.WaveTableSelectInverseSawtoothRetrigger)
	case 3:
		return uint8(oscillator.WaveTableSelectSawtoothRetrigger)
	case 4:
		return uint8(oscillator.WaveTableSelectRandomRetrigger)
	default:
		return uint8(oscillator.WaveTableSelectSineRetrigger)
	}
}

func xmEnvelope[Value ~uint8](points []xmfile.EnvPoint, count uint8, flags xmfile.EnvelopeFlags, start, end, sustain uint8, scale int) envelope.Envelope[Value] {
	points = points[:min(int(count), len(points))]
	env := envelope.Envelope[Value]{Enabled: flags&xmfile.EnvelopeFlagEnabled != 0 && len(points) != 0}
	env.Values = make([]envelope.Point[Value], len(points))
	for idx, point := range points {
		env.Values[idx] = envelope.Point[Value]{
			Pos: int(point.X),
			Y:   Value(min(255, min(int(point.Y), 64)*scale)),
		}
	}

	env.NormalizeTicks(true)
	env.Loop = env.NodeLoop(flags&xmfile.EnvelopeFlagLoopEnabled != 0, start, end, false)
	env.Sustain = env.NodeLoop(flags&xmfile.EnvelopeFlagSustainEnabled != 0, sustain, sustain, true)
	return env
}

func xmInstrumentToInstrument[TPeriod period.Period](inst *xmfile.InstrumentHeader, pc period.PeriodConverter[TPeriod], linearFrequencySlides bool, features []feature.Feature) ([]*instrument.Instrument[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning], map[int][]note.Semitone, error) {
	noteMap := make(map[int][]note.Semitone)

	var instruments []*instrument.Instrument[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]

	for _, si := range inst.Samples {
		v := min(xmVolume.XmVolume(si.Volume), 0x40)
		sample := instrument.Instrument[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]{
			Static: instrument.StaticValues[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]{
				PC:                 pc,
				Filename:           si.GetName(),
				Name:               inst.GetName(),
				Volume:             v,
				RelativeNoteNumber: si.RelativeNoteNumber,
				Finetune:           note.Finetune(si.Finetune),
				AutoVibrato: autovibrato.AutoVibratoConfig[TPeriod]{
					PC:                pc,
					Enabled:           inst.VibratoDepth != 0,
					Sweep:             int(inst.VibratoSweep),
					WaveformSelection: xmAutoVibratoWSToProtrackerWS(inst.VibratoType),
					Depth:             float32(inst.VibratoDepth),
					Rate:              int(inst.VibratoRate),
					FactoryName:       "vibrato",
				},
			},
			SampleRate: xmSystem.DefaultC4SampleRate,
		}

		instLen := int(si.Length)
		numChannels := 1
		format := pcm.SampleDataFormat8BitSigned

		ii := instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]{
			SustainLoop: &loop.Disabled{},
			FadeOut: fadeout.Settings{
				Mode:   fadeout.ModeOnlyIfVolEnvActive,
				Amount: volume.Volume(inst.VolumeFadeout) * 2 / 65536,
			},
			Panning: optional.NewValue[xmPanning.Panning](xmPanning.Panning(si.Panning)),
			VolEnv:  xmEnvelope[xmVolume.XmVolume](inst.VolEnv[:], inst.VolPoints, inst.VolFlags, inst.VolLoopStartPoint, inst.VolLoopEndPoint, inst.VolSustainPoint, 1),
			PanEnv:  xmEnvelope[xmPanning.Panning](inst.PanEnv[:], inst.PanPoints, inst.PanFlags, inst.PanLoopStartPoint, inst.PanLoopEndPoint, inst.PanSustainPoint, 4),
		}

		root := xmSystem.C4Note + int(si.RelativeNoteNumber)
		if tuned, ok := pc.(xmPeriod.FT2[TPeriod]); ok {
			if pitch := tuned.GetPeriodWithFinetune(root, sample.Static.Finetune); !pitch.IsInvalid() {
				sample.SampleRate = tuned.GetFrequency(pitch)
			}
		} else {
			sample.SampleRate = xmPeriod.CalcFinetuneC4SampleRate(xmSystem.DefaultC4SampleRate, note.Semitone(max(root, 0)), sample.Static.Finetune)
		}

		if si.Flags.IsStereo() {
			numChannels = 2
		}

		width := 1
		if si.Flags.Is16Bit() {
			format = pcm.SampleDataFormat16BitLESigned
			width = 2
		}

		stride := numChannels * width
		instLen /= stride
		bounds := loop.Settings{
			Begin: int(si.LoopStart) / stride,
			End:   int(min(uint64(si.LoopStart)+uint64(si.LoopLength), uint64(si.Length))) / stride,
		}

		ii.Loop = &loop.Disabled{}
		if bounds.Begin < bounds.End {
			ii.Loop = loop.NewLoop(xmLoopModeToLoopMode(si.Flags.LoopMode()), bounds)
		}

		samp, err := instrument.NewPlanarSample(si.SampleData, instLen, numChannels, width, format, features)
		if err != nil {
			return nil, nil, err
		}
		ii.Sample = samp

		sample.Inst = &ii
		instruments = append(instruments, &sample)
	}

	for st, sn := range inst.SampleNumber {
		i := int(sn)
		if i < len(instruments) {
			noteMap[i] = append(noteMap[i], note.Semitone(st))
		}
	}

	return instruments, noteMap, nil
}

func xmLoopModeToLoopMode(mode xmfile.SampleLoopMode) loop.Mode {
	switch mode {
	case xmfile.SampleLoopModeDisabled:
		return loop.ModeDisabled
	case xmfile.SampleLoopModeEnabled:
		return loop.ModeNormal
	case xmfile.SampleLoopModePingPong:
		return loop.ModePingPong
	default:
		return loop.ModeDisabled
	}
}

func convertXMInstrumentToInstrument[TPeriod period.Period](ih *xmfile.InstrumentHeader, pc period.PeriodConverter[TPeriod], linearFrequencySlides bool, features []feature.Feature) ([]*instrument.Instrument[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning], map[int][]note.Semitone, error) {
	if ih == nil {
		return nil, nil, errors.New("instrument is nil")
	}

	return xmInstrumentToInstrument(ih, pc, linearFrequencySlides, features)
}

func convertXmPattern[TPeriod period.Period](pkt xmfile.Pattern) (song.Pattern, int) {
	pat := make(song.Pattern, len(pkt.Data))

	maxCh := uint8(0)
	for rowNum, drow := range pkt.Data {
		row := make(xmLayout.Row[TPeriod], len(drow))
		pat[rowNum] = row

		for channelNum, chn := range drow {
			cd := xmChannel.Data[TPeriod]{
				What:            chn.Flags,
				Note:            chn.Note,
				Instrument:      chn.Instrument,
				Volume:          xmVolume.VolEffect(chn.Volume),
				Effect:          xmChannel.Command(chn.Effect),
				EffectParameter: xmChannel.DataEffect(chn.EffectParameter),
			}
			row[channelNum] = cd
			if maxCh < uint8(channelNum) {
				maxCh = uint8(channelNum)
			}
		}
	}

	return pat, int(maxCh)
}

func conventionalArpeggio(name string) bool {
	writer, _, _ := strings.Cut(name, "\x00")
	switch strings.TrimSpace(writer) {
	case "MadTracker 2.0", "Skale Tracker", "Sk@le Tracker":
		return true
	}

	return false
}

func openMPTVersion(writer string) (uint32, bool) {
	var major, minor, patch, build uint8
	count, _ := fmt.Sscanf(writer, "OpenMPT %x.%x.%x.%x", &major, &minor, &patch, &build)
	version := uint32(major)<<24 | uint32(minor)<<16 | uint32(patch)<<8 | uint32(build)
	return version, count == 4
}

func fullFinetune(writer string) bool {
	version, ok := openMPTVersion(writer)
	return strings.HasPrefix(writer, "ModPlug Tracker") || ok && version < 0x01220719
}

func ft2Writer(writer string) bool {
	return writer == "FastTracker v2.00" || writer == "Fasttracker II clone"
}

func xmMixProfile(writer string) panning.MixProfile {
	writer = strings.TrimRight(writer, " \x00")
	version, ok := openMPTVersion(writer)
	switch {
	case ft2Writer(writer), strings.HasPrefix(writer, "MilkyTracker "), ok && version >= 0x01220719:
		return panning.CompatibleFT2
	case writer == "FastTracker v 2.00", strings.HasPrefix(writer, "ModPlug Tracker"):
		return panning.Original
	default:
		return panning.Compatible
	}
}

func convertXmFileToSong(f *xmfile.File, features []feature.Feature, extensions ...common.OpenMPTProperties) (song.Data, error) {
	linearSlides := common.ResolveLinearSlides(f.Head.Flags.IsLinearSlides(), features)
	if linearSlides {
		return convertXmFileToTypedSong[period.Linear](f, features, linearSlides, extensions...)
	}

	return convertXmFileToTypedSong[period.Amiga](f, features, linearSlides, extensions...)
}

func convertXmFileToTypedSong[TPeriod period.Period](f *xmfile.File, features []feature.Feature, linearFrequencySlides bool, extensions ...common.OpenMPTProperties) (*xmLayout.Song[TPeriod], error) {
	h, err := moduleHeaderToHeader(&f.Head, linearFrequencySlides)
	if err != nil {
		return nil, err
	}

	ms := *xmSettings.GetMachineSettings[TPeriod]()
	ms.PeriodConverter = xmPeriod.FT2[TPeriod]{PeriodConverter: ms.PeriodConverter, FullFinetune: fullFinetune(string(f.Head.TrackerName[:]))}

	s := xmLayout.Song[TPeriod]{
		BaseSong: common.BaseSong[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]{
			System:       xmSystem.XMSystem,
			MixProfile:   xmMixProfile(string(f.Head.TrackerName[:])),
			MS:           &ms,
			Name:         h.Name,
			InitialBPM:   h.InitialTempo,
			InitialTempo: h.InitialSpeed,
			GlobalVolume: h.GlobalVolume,
			MixingVolume: h.MixingVolume,
			InitialOrder: h.InitialOrder,
			Instruments:  make([]*instrument.Instrument[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning], len(f.Instruments)),
			Patterns:     make([]song.Pattern, len(f.Patterns)),
			OrderList:    make([]index.Pattern, f.Head.SongLength),
		},
		InstrumentNoteMap: make(map[uint8]xmLayout.SemitoneSamples),
	}

	if s.MixProfile == panning.Compatible || s.MixProfile == panning.CompatibleFT2 {
		const smoothFT2Version = 0x0104
		s.SampleMix = &song.SampleMix{
			PreAmp:           h.MixingVolume.ToVolume(),
			FT2VolumeRamping: f.Head.VersionNumber >= smoothFT2Version && ft2Writer(strings.TrimRight(string(f.Head.TrackerName[:]), " \x00")),
		}
	}

	if f.Head.RestartPosition < f.Head.SongLength {
		s.RestartOrder = index.Order(f.Head.RestartPosition)
	}

	for i := 0; i < int(f.Head.SongLength); i++ {
		s.OrderList[i] = index.Pattern(f.Head.OrderTable[i])
	}

	var props common.OpenMPTProperties
	if len(extensions) != 0 {
		props = extensions[0]
		s.Resampler = props.SongResampler
		s.FilterPlugins, s.ChannelPlugins = props.FilterPlugins, props.ChannelPlugins
		s.Timing = props.Timing
		if props.DefaultBPM != 0 {
			s.InitialBPM = props.DefaultBPM
		}
	}

	for instNum, ih := range f.Instruments {
		samples, noteMap, err := convertXMInstrumentToInstrument(&ih, ms.PeriodConverter, linearFrequencySlides, features)
		if err != nil {
			return nil, err
		}

		if len(samples) == 0 && instNum < len(props.PluginSlots) && props.PluginSlots[instNum] != 0 {
			samples = append(samples, &instrument.Instrument[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]{
				Inst:       instrument.Plugin{},
				SampleRate: xmSystem.DefaultC4SampleRate,
				Static: instrument.StaticValues[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]{
					PC:     ms.PeriodConverter,
					Name:   ih.GetName(),
					Volume: xmVolume.DefaultXmVolume,
				},
			})
		}

		var keyboard xmLayout.SemitoneSamples
		for key := range keyboard {
			keyboard[key] = instNum
		}

		for slot, sample := range samples {
			sample.Static.ID = xmChannel.SampleID{InstID: uint8(instNum + 1), SampID: uint8(slot)}
			if instNum < len(props.PluginSlots) {
				sample.Static.PluginSlot = props.PluginSlots[instNum]
			}

			if instNum < len(props.InstrumentRampUp) {
				sample.Static.VolumeRampUp = props.InstrumentRampUp[instNum]
			}

			if instNum < len(props.InstrumentResamplers) {
				sample.Static.Resampler = props.InstrumentResamplers[instNum]
			}

			if slot == 0 {
				s.Instruments[instNum] = sample
				continue
			}

			for _, key := range noteMap[slot] {
				keyboard[key] = len(s.Instruments)
			}

			s.Instruments = append(s.Instruments, sample)
		}

		if len(samples) > 1 {
			s.InstrumentNoteMap[uint8(instNum)] = keyboard
		}
	}

	lastEnabledChannel := max(0, int(f.Head.NumChannels)-1)
	for patNum, pkt := range f.Patterns {
		pat, maxCh := convertXmPattern[TPeriod](pkt)
		if pat == nil {
			continue
		}

		if lastEnabledChannel < maxCh {
			lastEnabledChannel = maxCh
		}

		s.Patterns[patNum] = pat
	}

	writer := string(f.Head.TrackerName[:])
	sharedMem := xmChannel.SharedMemory{
		Macros:                     props.Macros,
		BeRoTracker:                strings.HasPrefix(writer, "BeRoTracker"),
		ModPlugExtensions:          strings.HasPrefix(writer, "ModPlug Tracker") || strings.HasPrefix(writer, "OpenMPT"),
		RestrictXCommand:           !strings.HasPrefix(writer, "ModPlug Tracker") && !strings.HasPrefix(writer, "OpenMPT"),
		ConventionalArpeggio:       conventionalArpeggio(string(f.Head.TrackerName[:])),
		LinearFreqSlides:           linearFrequencySlides,
		ResetMemoryAtStartOfOrder0: true,
	}

	channels := make([]xmLayout.ChannelSetting, lastEnabledChannel+1)
	for chNum := range channels {
		cs := xmLayout.ChannelSetting{
			Enabled:        true,
			Muted:          false,
			InitialVolume:  xmVolume.DefaultXmVolume,
			InitialPanning: xmPanning.DefaultPanning,
			Memory: xmChannel.Memory{
				Shared: &sharedMem,
			},
		}

		channels[chNum] = cs
	}

	s.ChannelSettings = channels

	return &s, nil
}

func readXM(r io.Reader, features []feature.Feature) (song.Data, error) {
	f, err := readXMFile(r)
	if err != nil {
		return nil, err
	}

	return convertXmFileToSong(f, features, readXMProperties(r, f))
}
