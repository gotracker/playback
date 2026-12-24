package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	itblock "github.com/gotracker/goaudiofile/music/tracked/it/block"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/format/common"
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/format/it/layout"
	itPanning "github.com/gotracker/playback/format/it/panning"
	itPeriod "github.com/gotracker/playback/format/it/period"
	"github.com/gotracker/playback/format/it/settings"
	itSystem "github.com/gotracker/playback/format/it/system"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/note"
	waves "github.com/gotracker/playback/oscillator"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/plugin"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/oscillator"
)

func moduleHeaderToHeader(fh *itfile.ModuleHeader, linearSlides bool) (*layout.Header, error) {
	if fh == nil {
		return nil, errors.New("file header is nil")
	}
	head := layout.Header{
		Name:             fh.GetName(),
		InitialSpeed:     int(fh.InitialSpeed),
		InitialTempo:     int(fh.InitialTempo),
		GlobalVolume:     itVolume.FineVolume(fh.GlobalVolume),
		MixingVolume:     min(itVolume.FineVolume(fh.MixingVolume), itVolume.MaxItFineVolume),
		LinearFreqSlides: linearSlides,
		InitialOrder:     0,
	}

	return &head, nil
}

func convertItPattern[TPeriod period.Period](pkt itfile.PackedPattern, channels int) (song.Pattern, int, error) {
	pat := make(song.Pattern, pkt.Rows)

	channelMem := make([]itfile.ChannelData, channels)
	maxCh := uint8(0)
	pos := 0
	for rowNum := 0; rowNum < int(pkt.Rows); rowNum++ {
		row := make(layout.Row[TPeriod], channels)
		pat[rowNum] = row
	channelLoop:
		for {
			sz, chn, err := pkt.ReadChannelData(pos, channelMem)
			if err != nil {
				return nil, 0, err
			}
			pos += sz
			if chn == nil {
				break channelLoop
			}

			channelNum := int(chn.ChannelNumber)

			cd := channel.Data[TPeriod]{
				What:            chn.Flags,
				Note:            chn.Note,
				Instrument:      chn.Instrument,
				VolPan:          chn.VolPan,
				Effect:          channel.Command(chn.Command),
				EffectParameter: channel.DataEffect(chn.CommandData),
			}

			row[channelNum] = cd
			if maxCh < uint8(channelNum) {
				maxCh = uint8(channelNum)
			}
		}
	}

	return pat, int(maxCh), nil
}

func convertItFileToSong(f *itfile.File, features []feature.Feature, macros *channel.MacroTable, extensions ...common.OpenMPTProperties) (song.Data, error) {
	linearSlides := common.ResolveLinearSlides(f.Head.Flags.IsLinearSlides(), features)
	version := savedVersion(f)
	if linearSlides {
		legacy := version != 0 && version < 0x01240000
		if f.Head.TrackerVersion>>12 == 1 {
			legacy = common.SchismDate(f.Head.TrackerVersion, binary.LittleEndian.Uint32(f.Head.Reserved3C[:])) < 20150129
		}

		if legacy {
			return convertItFileToTypedSong[period.Amiga](f, features, true, macros, extensions...)
		}

		return convertItFileToTypedSong[period.Hertz](f, features, true, macros, extensions...)
	}

	legacy := version != 0 && version < 0x01300036 && version != 0x01300000
	if f.Head.TrackerVersion>>12 == 1 {
		legacy = common.SchismDate(f.Head.TrackerVersion, binary.LittleEndian.Uint32(f.Head.Reserved3C[:])) < 20210502
	}

	if legacy {
		return convertItFileToTypedSong[period.Amiga](f, features, false, macros, extensions...)
	}

	return convertItFileToTypedSong[period.Hertz](f, features, false, macros, extensions...)
}

func convertItFileToTypedSong[TPeriod period.Period](f *itfile.File, features []feature.Feature, linearFrequencySlides bool, macros *channel.MacroTable, extensions ...common.OpenMPTProperties) (*layout.Song[TPeriod], error) {
	h, err := moduleHeaderToHeader(&f.Head, linearFrequencySlides)
	if err != nil {
		return nil, err
	}

	oldEffectMode := f.Head.Flags.IsOldEffects()
	efgLinkMode := !f.Head.Flags.IsEFGLinking()
	stereoMode := f.Head.Flags.IsStereo()
	vol0Enabled := f.Head.Flags.IsVol0Optimizations()

	version := savedVersion(f)
	legacyVibrato := version != 0 && version < 0x01170302
	mptInstruments := version != 0 && f.Head.Flags.IsUseInstruments()
	ms := settings.GetMachineSettings[TPeriod]()
	if legacyVibrato || mptInstruments || linearFrequencySlides {
		local := *ms
		ms = &local
	}

	if mptInstruments {
		ms.MaxMixChannels = 256
	}

	if legacyVibrato {
		ms.GetVibratoFactory = func() (oscillator.Oscillator, error) {
			return waves.NewModPlugVibrato(oldEffectMode), nil
		}
	}

	if linearFrequencySlides {
		var pitch TPeriod
		var converter any = itPeriod.LinearHertzConverter{}
		if _, legacy := any(pitch).(period.Amiga); legacy {
			converter = itPeriod.LegacyLinearConverter{ModPlug: legacyVibrato}
		}

		if typed, ok := converter.(period.PeriodConverter[TPeriod]); ok {
			ms.PeriodConverter = typed
		}
	}

	songData := &layout.Song[TPeriod]{
		BaseSong: common.BaseSong[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{
			System:       itSystem.ITSystem,
			MS:           ms,
			Name:         h.Name,
			InitialBPM:   h.InitialTempo,
			InitialTempo: h.InitialSpeed,
			GlobalVolume: h.GlobalVolume,
			MixingVolume: h.MixingVolume,
			InitialOrder: h.InitialOrder,
			Instruments:  make([]*instrument.Instrument[TPeriod, itVolume.FineVolume, itVolume.Volume, itPanning.Panning], 0, f.Head.InstrumentCount),
			Patterns:     make([]song.Pattern, len(f.Patterns)),
			OrderList:    make([]index.Pattern, int(f.Head.OrderCount)),
		},
		InstrumentNoteMap: make(map[uint8]layout.SemitoneSamples),
		FilterPlugins:     make(map[int]filter.Info),
	}

	for _, block := range f.Blocks {
		switch t := block.(type) {
		case interface{ ChannelPlugins() []uint32 }:
			songData.ChannelPlugins = t.ChannelPlugins()
		case *itblock.FX:
			if slot, ok := pluginSlot(t.Identifier); ok {
				info, err := decodeFilter(t, version)
				if err != nil {
					info.Name = "unavailable"
				}

				info.Slot = slotRouting(t)
				info.Saved = &filter.SavedPlugin{
					PluginID: filter.PluginID{
						Type:   t.PluginType,
						Unique: t.UniqueID,
					},
					Shell:   binary.LittleEndian.Uint32(t.Reserved10[:4]),
					Version: version,
					Name:    t.UserPluginName,
					Library: t.LibraryName,
					Program: -1,
					Data:    bytes.Clone(t.Data),
				}

				if name := plugin.BuiltinName(info.Saved); name != "" {
					info.Name = name
				}

				songData.FilterPlugins[slot] = info
			}
		}
	}

	for i := 0; i < int(f.Head.OrderCount); i++ {
		songData.OrderList[i] = index.Pattern(f.OrderList[i])
	}

	// TODO: move this constant to a more appropriate location, possibly in the goaudiofile package or as part of the flags definition.
	const openMPTFlagExtendedFilterRange itfile.IMPMFlags = 0x1000

	convSettings := convertITInstrumentSettings{
		linearFrequencySlides: linearFrequencySlides,
		extendedFilterRange:   (f.Head.Flags & openMPTFlagExtendedFilterRange) != 0,
		useHighPassFilter:     false,
		bypassOpenCutoff:      version != 0 && version < 0x01200035,
		legacyPingPong:        version != 0 && version < 0x01190021,
		imprecisePingPong:     version != 0 && version < 0x01300054,
		version:               version,
	}

	var props common.OpenMPTProperties
	if len(extensions) != 0 {
		props = extensions[0]
		songData.Resampler = props.SongResampler
		songData.Timing = props.Timing
		if props.DefaultBPM != 0 {
			songData.InitialBPM = props.DefaultBPM
		}
	}

	if f.Head.Flags.IsUseInstruments() {
		for instNum, inst := range f.Instruments {
			first := len(songData.Instruments)
			songData.InstrumentNoteMap[uint8(instNum+1)] = layout.SemitoneSamples{}
			switch ii := inst.(type) {
			case *itfile.IMPIInstrumentOld:
				instMap, err := convertITInstrumentOldToInstrument(ii, ms.PeriodConverter, f.Samples, convSettings, features)
				if err != nil {
					return nil, err
				}

				for slot, ci := range instMap {
					addSampleWithNoteMapToSong(songData, instNum, slot, ci.Inst, ci.NR)
				}

			case *itfile.IMPIInstrument:
				convSettings.pluginSlot.Reset()
				if instNum < len(props.PluginSlots) {
					convSettings.pluginSlot.Set(props.PluginSlots[instNum])
				}

				instMap, err := convertITInstrumentToInstrument(ii, ms.PeriodConverter, f.Samples, convSettings, songData.FilterPlugins, features)
				if err != nil {
					return nil, err
				}

				if version != 0 && version < 0x01170250 && (ii.RandomVolumeVariation != 0 || ii.RandomPanVariation != 0) {
					convSettings.foundSwing = true
				}

				for slot, ci := range instMap {
					addSampleWithNoteMapToSong(songData, instNum, slot, ci.Inst, ci.NR)
				}
			}

			if instNum < len(props.InstrumentResamplers) {
				for _, sample := range songData.Instruments[first:] {
					sample.Static.Resampler = props.InstrumentResamplers[instNum]
				}
			}
		}
	} else {
		for slot := range f.Samples {
			sample := &f.Samples[slot]
			pcm := &instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{}
			inst := &instrument.Instrument[TPeriod, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{Inst: pcm}
			inst.Static.ID = channel.SampleID{InstID: uint8(slot + 1), SampID: uint8(slot)}
			inst.Static.PC, inst.Static.NewNoteAction = ms.PeriodConverter, note.ActionCut
			if err := addSampleInfoToConvertedInstrument(inst, pcm, sample, 1, convSettings, features); err != nil {
				return nil, err
			}

			songData.Instruments = append(songData.Instruments, inst)
		}
	}

	lastEnabledChannel := 0
	for patNum, pkt := range f.Patterns {
		p, maxCh, err := convertItPattern[TPeriod](pkt, len(f.Head.ChannelVol))
		if err != nil {
			return nil, err
		}
		if p == nil {
			continue
		}
		if lastEnabledChannel < maxCh {
			lastEnabledChannel = maxCh
		}
		songData.Patterns[patNum] = p
	}

	sharedMem := channel.SharedMemory{
		Macros:                     macros,
		ExtendedFilterRange:        convSettings.extendedFilterRange,
		CompatibleGxx:              f.Head.Flags.IsEFGLinking(),
		RestartPortaSample:         version != 0 && version < 0x01210125,
		LegacyMultiSample:          version != 0 && version < 0x01270027,
		LegacyCombinedPorta:        version != 0 && version < 0x01320027,
		OldEffectMode:              oldEffectMode,
		IgnoreHighOffset:           f.Head.TrackerVersion < 0x0200,
		EFGLinkMode:                efgLinkMode,
		ResetMemoryAtStartOfOrder0: true,
	}

	if f.Head.TrackerVersion>>12 == 1 {
		date := common.SchismDate(f.Head.TrackerVersion, binary.LittleEndian.Uint32(f.Head.Reserved3C[:]))
		sharedMem.RestartPortaSample = date < 20220430
		sharedMem.LegacyMultiSample = date < 20231022
		sharedMem.LegacyCombinedPorta = date < 20241013
	}

	declaredChannels := max(int(props.Channels), len(songData.ChannelPlugins))
	channels := make([]layout.ChannelSetting, max(lastEnabledChannel+1, min(declaredChannels, len(f.Head.ChannelPan))))
	for chNum := range channels {
		panByte := f.Head.ChannelPan[chNum]
		disabled := (panByte & 0x80) != 0
		pan := itPanning.DefaultPanning
		if value := uint8(panByte & 0x7f); value <= 64 {
			pan = itPanning.FromPan64(value)
		}

		cs := layout.ChannelSetting{
			OutputChannelNum: chNum,
			Enabled:          true,
			Muted:            disabled,
			InitialVolume:    itVolume.Volume(itVolume.DefaultItVolume),
			ChannelVolume:    min(itVolume.FineVolume(f.Head.ChannelVol[chNum]*2), itVolume.MaxItFineVolume),
			PanEnabled:       stereoMode,
			InitialPanning:   pan,
			Surround:         panByte&0x7f == 100,
			Memory: channel.Memory{
				Shared: &sharedMem,
			},
			Vol0OptEnabled: vol0Enabled,
		}

		channels[chNum] = cs
	}

	songData.ChannelSettings = channels
	songData.MixProfile, songData.SampleMix = itMixLevels(&f.Head, props, len(channels), h.MixingVolume)
	return songData, nil
}

func pluginSlot(id itblock.BlockIdent) (int, bool) {
	if reader, ok := any(id).(interface{ PluginSlot() (int, bool) }); ok {
		return reader.PluginSlot()
	}

	if id[0] != 'F' || id[1] != 'X' || id[2] < '0' || id[2] > '9' || id[3] < '0' || id[3] > '9' {
		return 0, false
	}

	return int(id[2]-'0')*10 + int(id[3]-'0'), true
}

func savedVersion(f *itfile.File) uint32 {
	if saved, ok := any(f).(interface{ LastSavedVersion() uint32 }); ok && saved.LastSavedVersion() != 0 {
		return saved.LastSavedVersion()
	}

	return openMPTVersion(f.Head)
}

func openMPTVersion(head itfile.ModuleHeader) uint32 {
	if head.TrackerVersion == 0x0217 && head.TrackerCompatVersion == 0x0200 && head.Reserved3C == [4]byte{} {
		for _, pan := range head.ChannelPan {
			if pan == 0xff {
				return 0x01160000
			}
		}

		return 0x01170000
	}

	if head.TrackerVersion&0xf000 != 0x5000 {
		return 0
	}

	version := uint32(head.TrackerVersion&0xfff) << 16
	if version >= 0x01290000 && string(head.Reserved3C[:]) != "OMPT" {
		version |= uint32(binary.LittleEndian.Uint16(head.Reserved3C[:]))
	}

	return version
}

func slotRouting(slot *itblock.FX) filter.SlotMix {
	return filter.SlotMix{
		Flags:  slot.RoutingFlags,
		Mode:   slot.MixMode,
		Gain:   uint8(slot.GainFactor),
		Output: slot.OutputRouting,
	}
}

func decodeFilter(slot *itblock.FX, version uint32) (filter.Info, error) {
	if slot.PluginType != itblock.PluginTypeDMO || binary.LittleEndian.Uint32(slot.UniqueID[:]) != 0xef3e932c {
		return filter.Info{}, fmt.Errorf("unsupported effect %x:%x",
			slot.PluginType,
			slot.UniqueID)
	}

	var echo filter.EchoFilterFactory
	if len(slot.Data) != binary.Size(echo) || binary.LittleEndian.Uint32(slot.Data) != 0 {
		return filter.Info{}, errors.New("invalid DMO Echo state")
	}

	if err := binary.Read(bytes.NewReader(slot.Data), binary.LittleEndian, &echo); err != nil {
		return filter.Info{}, err
	}

	if version >= 0x01270000 && version < 0x01300600 {
		echo.LeftDelay = min(max((echo.LeftDelay*2000-1)/1999, 0), 1)
		echo.RightDelay = min(max((echo.RightDelay*2000-1)/1999, 0), 1)
	}

	return filter.Info{Name: "echo", Params: echo.EchoFilterSettings, Slot: slotRouting(slot)}, nil
}

type noteRemap struct {
	Orig  note.Semitone
	Remap note.Semitone
}

func addSampleWithNoteMapToSong[TPeriod period.Period](song *layout.Song[TPeriod], instNum, slot int, sample *instrument.Instrument[TPeriod, itVolume.FineVolume, itVolume.Volume, itPanning.Panning], sts []noteRemap) {
	if sample == nil {
		return
	}

	idx := len(song.Instruments)
	song.Instruments = append(song.Instruments, sample)

	id := channel.SampleID{
		InstID: uint8(instNum + 1),
		SampID: uint8(slot),
	}
	sample.Static.ID = id

	inm := song.InstrumentNoteMap[id.InstID]
	for _, st := range sts {
		inm[st.Orig] = layout.NewSemitoneSample(idx, st.Remap)
	}

	song.InstrumentNoteMap[id.InstID] = inm
}

func readIT(r io.Reader, features []feature.Feature) (song.Data, error) {
	var source io.ReaderAt
	if input, ok := r.(interface {
		io.ReaderAt
		io.Seeker
	}); ok {
		if base, err := input.Seek(0, io.SeekCurrent); err == nil && base >= 0 {
			source = io.NewSectionReader(input, base, math.MaxInt64-base)
		}
	}

	var prefix bytes.Buffer
	head, err := itfile.ReadModuleHeader(io.TeeReader(r, &prefix))
	if err != nil {
		return nil, err
	}

	var metadata bytes.Buffer
	start := prefix.Len() + int(head.OrderCount) + 4*(int(head.InstrumentCount)+int(head.SampleCount)+int(head.PatternCount))
	pointerStart := prefix.Len() + int(head.OrderCount)
	if _, err := io.CopyN(&prefix, r, int64(start-prefix.Len())); err != nil {
		return nil, err
	}

	end := start + 8<<20
	for offset := pointerStart; offset < start; offset += 4 {
		if ptr := int(binary.LittleEndian.Uint32(prefix.Bytes()[offset:])); ptr >= start {
			end = min(end, ptr)
		}
	}

	if head.SpecialFlags.IsMessageAttached() && head.MessageLength != 0 && head.MessageOffset.Offset() >= start {
		end = min(end, head.MessageOffset.Offset())
	}

	r = io.MultiReader(io.TeeReader(io.LimitReader(r, int64(end-start)), &metadata), r)

	stream := io.MultiReader(&prefix, r)
	var raw bytes.Buffer
	if source == nil {
		stream = io.TeeReader(stream, &raw)
	}

	file, err := itfile.Read(stream)
	if err != nil {
		return nil, err
	}

	if source == nil {
		source = bytes.NewReader(raw.Bytes())
	}

	var macros *channel.MacroTable
	if head.Flags.IsReqEmbedMidi() || head.SpecialFlags.IsEmbedMidi() {
		macros = embeddedMacros(file, start, metadata.Bytes())
	}

	props := itProperties(file, source, start, metadata.Bytes(), macros != nil)
	data, err := convertItFileToSong(file, features, macros, props)
	if err != nil {
		return nil, err
	}

	if provider, ok := data.(interface {
		GetFilterPlugins() (map[int]filter.Info, []uint32)
	}); ok {
		plugins, _ := provider.GetFilterPlugins()
		if len(plugins) != 0 {
			readSlotMix(file, metadata.Bytes(), macros != nil, plugins)
		}
	}

	return data, nil
}

func readSlotMix(file *itfile.File, data []byte, midi bool, plugins map[int]filter.Info) {
	if file.Head.SpecialFlags.IsHistoryIncluded() && len(data) >= 2 {
		if size := 2 + int(binary.LittleEndian.Uint16(data))*8; size <= len(data) {
			data = data[size:]
		}
	}

	if midi {
		data = data[(9+16+128)*32:]
	}

	for _, entry := range file.Blocks {
		size := entry.Length()
		if size < 8 || size > len(data) {
			break
		}

		payload := data[8:size]
		data = data[size:]
		fx, ok := entry.(*itblock.FX)
		if !ok || len(payload) < 136+len(fx.Data) {
			continue
		}

		slot, valid := pluginSlot(fx.Identifier)
		info, found := plugins[slot]
		if valid && found {
			info.Slot.DryRatio = slotMixState(payload[132+len(fx.Data):], info.Saved)
			plugins[slot] = info
		}
	}
}

func slotDryRatio(data []byte) float32 {
	return slotMixState(data, nil)
}

func slotMixState(data []byte, saved *filter.SavedPlugin) float32 {
	var dry float32
	if len(data) < 4 || uint64(binary.LittleEndian.Uint32(data)) > uint64(len(data)-4) {
		return 0
	}

	data = data[4 : 4+int(binary.LittleEndian.Uint32(data))]
	for len(data) >= 8 {
		switch string(data[:4]) {
		case "DWRT":
			value := math.Float32frombits(binary.LittleEndian.Uint32(data[4:]))
			if value > 0 {
				dry = min(value, 1)
			}

			data = data[8:]
		case "PROG":
			if saved != nil {
				saved.Program = int32(binary.LittleEndian.Uint32(data[4:]))
			}

			data = data[8:]
		default:
			size := binary.LittleEndian.Uint32(data[4:])
			if uint64(size) > uint64(len(data)-8) {
				return 0
			}

			data = data[8+int(size):]
		}
	}

	return dry
}

func embeddedMacros(file *itfile.File, start int, data []byte) *channel.MacroTable {
	const globalSize = 9 * 32
	const tableSize = globalSize + (16+128)*32
	if len(data) < tableSize {
		return nil
	}

	end := start + len(data)
	if file.Head.SpecialFlags.IsMessageAttached() && file.Head.MessageLength != 0 && file.Head.MessageOffset.Offset() >= start {
		end = min(end, file.Head.MessageOffset.Offset())
	}

	for _, pointers := range [][]itfile.ParaPointer32{file.InstrumentPointers, file.SamplePointers, file.PatternPointers} {
		for _, ptr := range pointers {
			if ptr != 0 {
				end = min(end, ptr.Offset())
			}
		}
	}

	if end-start < tableSize {
		return nil
	}

	data = data[:end-start]
	if file.Head.SpecialFlags.IsHistoryIncluded() {
		history := 2 + 8*int(binary.LittleEndian.Uint16(data))
		if history <= len(data) {
			data = data[history:]
		}
	}

	var table channel.MacroTable
	if len(data) < tableSize || binary.Read(bytes.NewReader(data[globalSize:]), binary.LittleEndian, &table) != nil {
		return nil
	}

	return &table
}
