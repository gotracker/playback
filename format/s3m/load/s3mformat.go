package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"

	"github.com/gotracker/playback/format/common"
	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/layout"
	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/settings"
	s3mSystem "github.com/gotracker/playback/format/s3m/system"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/fadeout"
	"github.com/gotracker/playback/voice/loop"
	"github.com/gotracker/playback/voice/pcm"
)

func moduleHeaderToHeader(fh *s3mfile.ModuleHeader) (*layout.Header, error) {
	if fh == nil {
		return nil, errors.New("file header is nil")
	}
	head := layout.Header{
		Name:         fh.GetName(),
		InitialSpeed: int(fh.InitialSpeed),
		InitialTempo: int(fh.InitialTempo),
		GlobalVolume: s3mVolume.Volume(fh.GlobalVolume),
		MixingVolume: s3mVolume.FineVolume(fh.MixingVolume &^ 0x80),
		InitialOrder: 0,
	}

	z := uint32(fh.MixingVolume & 0x7f)
	if z < 0x10 {
		z = 0x10
	}
	head.MixingVolume = s3mVolume.FineVolume(z)

	return &head, nil
}

func scrsNoneToInstrument(scrs *s3mfile.SCRSFull, si *s3mfile.SCRSNoneHeader) (*instrument.Instrument[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], error) {
	sample := instrument.Instrument[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]{
		Static: instrument.StaticValues[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]{
			Filename: scrs.Head.GetFilename(),
			Name:     si.GetSampleName(),
			Volume:   s3mVolume.Volume(si.Volume),
		},
		SampleRate: frequency.Frequency(si.C2Spd.Lo),
	}
	if sample.Static.Volume.IsInvalid() {
		sample.Static.Volume = s3mVolume.MaxVolume
	}
	return &sample, nil
}

func fullValue(value s3mfile.HiLo32) uint32 {
	return uint32(value.Hi)<<16 | uint32(value.Lo)
}

func isST3Writer(file *s3mfile.File) bool {
	head := &file.Head
	if head.TrackerVersion&0xf000 != 0x1000 || string(head.Reserved34[:]) == "SCLUB2.0" {
		return false
	}

	if head.TrackerVersion != 0x1320 || head.Special != 0 || head.UltraClickRemoval != 0 {
		return true
	}

	if head.DefaultPanValueFlag != 0xfc {
		return head.Flags != 0 && head.Flags != 8
	}

	canonical := len(file.PatternPointers) > 0 && len(file.InstrumentPointers) > 0 && file.PatternPointers[0] > file.InstrumentPointers[0]
	return !canonical || head.OrderCount&1 != 0 || head.Flags&^0x50 != 0
}

func sampleRate(value s3mfile.HiLo32, st3, adlib bool) frequency.Frequency {
	rate := fullValue(value)
	if st3 {
		if adlib {
			rate &= 0xffff
		} else {
			rate = min(rate, 65535)
		}
	}

	if rate == 0 {
		return frequency.Frequency(s3mfile.DefaultC2Spd)
	}

	return frequency.Frequency(max(rate, 1024))
}

func scrsDp30ToInstrument(scrs *s3mfile.SCRSFull, si *s3mfile.SCRSDigiplayerHeader, signedSamples, st3 bool, features []feature.Feature) (*instrument.Instrument[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], error) {
	sample := instrument.Instrument[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]{
		Static: instrument.StaticValues[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]{
			Filename: scrs.Head.GetFilename(),
			Name:     si.GetSampleName(),
			Volume:   s3mVolume.Volume(si.Volume),
		},
		SampleRate: sampleRate(si.C2Spd, st3, false),
	}

	instLen := int(fullValue(si.Length))
	numChannels := 1
	width := 1
	format := pcm.SampleDataFormat8BitUnsigned

	sustainMode := loop.ModeDisabled
	sustainSettings := loop.Settings{
		Begin: int(min(fullValue(si.LoopBegin), fullValue(si.Length))),
		End:   int(min(fullValue(si.LoopEnd), fullValue(si.Length))),
	}

	idata := instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]{
		Loop: &loop.Disabled{},
		FadeOut: fadeout.Settings{
			Mode:   fadeout.ModeDisabled,
			Amount: volume.Volume(0),
		},
	}

	if signedSamples {
		format = pcm.SampleDataFormat8BitSigned
	}

	if si.Flags.IsLooped() && sustainSettings.End >= 2 && sustainSettings.Begin < sustainSettings.End {
		sustainMode = loop.ModeNormal
	}

	if si.Flags.IsStereo() {
		numChannels = 2
	}

	if si.Flags.Is16BitSample() {
		width = 2
		if signedSamples {
			format = pcm.SampleDataFormat16BitLESigned
		} else {
			format = pcm.SampleDataFormat16BitLEUnsigned
		}
	}

	idata.SustainLoop = loop.NewLoop(sustainMode, sustainSettings)

	samp, err := instrument.NewPlanarSample(scrs.Sample, instLen, numChannels, width, format, features)
	if err != nil {
		return nil, err
	}

	idata.Sample = samp

	sample.Inst = &idata
	return &sample, nil
}

func scrsOpl2ToInstrument(scrs *s3mfile.SCRSFull, si *s3mfile.SCRSAdlibHeader, st3 bool) (*instrument.Instrument[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], error) {
	inst := instrument.Instrument[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]{
		Static: instrument.StaticValues[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]{
			Filename: scrs.Head.GetFilename(),
			Name:     si.GetSampleName(),
			Volume:   min(s3mVolume.Volume(si.Volume), s3mVolume.MaxVolume),
		},
		SampleRate: sampleRate(si.C2Spd, st3, true),
	}

	if scrs.Head.Type >= 3 && scrs.Head.Type <= 7 {
		inst.Inst = &instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]{Sample: pcm.NewSample(nil, 0, 1, pcm.SampleDataFormat8BitSigned)}
		return &inst, nil
	}

	inst.Inst = adlibPatch(si)
	return &inst, nil
}

func adlibPatch(si *s3mfile.SCRSAdlibHeader) *instrument.OPL2 {
	return &instrument.OPL2{
		Modulator: instrument.OPL2OperatorData{
			KeyScaleRateSelect:  si.OPL2.ModulatorKeyScaleRateSelect(),
			Sustain:             si.OPL2.ModulatorSustain(),
			Vibrato:             si.OPL2.ModulatorVibrato(),
			Tremolo:             si.OPL2.ModulatorTremolo(),
			FrequencyMultiplier: uint8(si.OPL2.ModulatorFrequencyMultiplier()),
			KeyScaleLevel:       si.OPL2.Modulat1 >> 6,
			Volume:              uint8(si.OPL2.ModulatorVolume()),
			AttackRate:          si.OPL2.ModulatorAttackRate(),
			DecayRate:           si.OPL2.ModulatorDecayRate(),
			SustainLevel:        si.OPL2.ModulatorSustainLevel(),
			ReleaseRate:         si.OPL2.ModulatorReleaseRate(),
			WaveformSelection:   uint8(si.OPL2.ModulatorWaveformSelection()),
		},
		Carrier: instrument.OPL2OperatorData{
			KeyScaleRateSelect:  si.OPL2.CarrierKeyScaleRateSelect(),
			Sustain:             si.OPL2.CarrierSustain(),
			Vibrato:             si.OPL2.CarrierVibrato(),
			Tremolo:             si.OPL2.CarrierTremolo(),
			FrequencyMultiplier: uint8(si.OPL2.CarrierFrequencyMultiplier()),
			KeyScaleLevel:       si.OPL2.Carrier1 >> 6,
			Volume:              uint8(si.OPL2.CarrierVolume()),
			AttackRate:          si.OPL2.CarrierAttackRate(),
			DecayRate:           si.OPL2.CarrierDecayRate(),
			SustainLevel:        si.OPL2.CarrierSustainLevel(),
			ReleaseRate:         si.OPL2.CarrierReleaseRate(),
			WaveformSelection:   uint8(si.OPL2.CarrierWaveformSelection()),
		},
		ModulationFeedback: uint8(si.OPL2.ModulationFeedback()),
		AdditiveSynthesis:  si.OPL2.AdditiveSynthesis(),
	}
}

func convertSCRSFullToInstrument(scrs *s3mfile.SCRSFull, signedSamples, st3 bool, features []feature.Feature) (*instrument.Instrument[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], error) {
	if scrs == nil {
		return nil, errors.New("scrs is nil")
	}

	switch si := scrs.Ancillary.(type) {
	case nil:
		return nil, errors.New("scrs ancillary is nil")
	case *s3mfile.SCRSNoneHeader:
		return scrsNoneToInstrument(scrs, si)
	case *s3mfile.SCRSDigiplayerHeader:
		return scrsDp30ToInstrument(scrs, si, signedSamples, st3, features)
	case *s3mfile.SCRSAdlibHeader:
		return scrsOpl2ToInstrument(scrs, si, st3)
	default:
	}

	return nil, errors.New("unhandled scrs ancillary type")
}

func convertS3MPackedPattern(pkt s3mfile.PackedPattern, numRows uint8) (song.Pattern, int) {
	pat := make(song.Pattern, numRows)

	buffer := bytes.NewBuffer(pkt.Data)

	maxCh := uint8(0)
	for rowNum := uint8(0); rowNum < numRows; rowNum++ {
		row := make(layout.Row, 0)
	channelLoop:
		for {
			var what s3mfile.PatternFlags
			if err := binary.Read(buffer, binary.LittleEndian, &what); err != nil {
				panic(err)
			}

			if what == 0 {
				break channelLoop
			}

			channelNum := what.Channel()
			for len(row) <= int(channelNum) {
				row = append(row, channel.Data{})
			}
			temp := &row[channelNum]
			if maxCh < channelNum {
				maxCh = channelNum
			}

			temp.What = what
			temp.Note = 0
			temp.Instrument = 0
			temp.Volume = s3mVolume.Volume(s3mfile.EmptyVolume)
			temp.Command = 0
			temp.Info = 0

			if temp.What.HasNote() {
				if err := binary.Read(buffer, binary.LittleEndian, &temp.Note); err != nil {
					panic(err)
				}
				if err := binary.Read(buffer, binary.LittleEndian, &temp.Instrument); err != nil {
					panic(err)
				}
			}

			if temp.What.HasVolume() {
				if err := binary.Read(buffer, binary.LittleEndian, &temp.Volume); err != nil {
					panic(err)
				}
			}

			if temp.What.HasCommand() {
				if err := binary.Read(buffer, binary.LittleEndian, &temp.Command); err != nil {
					panic(err)
				}
				if err := binary.Read(buffer, binary.LittleEndian, &temp.Info); err != nil {
					panic(err)
				}
			}
		}
		pat[rowNum] = row
	}

	return pat, int(maxCh)
}

func s3mWriterVersions(file *s3mfile.File) (schism int, openMPT uint32) {
	head := &file.Head
	version := head.TrackerVersion
	extended := uint32(binary.LittleEndian.Uint16(head.Reserved34[:2]))
	switch version & 0xf000 {
	case 0x4000:
		if version != 0x4100 {
			schism = common.SchismDate(version, extended)
		}

	case 0x5000:
		if version&0xff00 != 0x5700 && version != 0x5447 && !(extended == 0 && head.UltraClickRemoval == 16 && file.ChannelSettings[1] != 1) {
			openMPT = uint32(version&0xfff) << 16
			if openMPT >= 0x01290000 {
				openMPT |= extended
			}
		}
	}

	return schism, openMPT
}

func s3mPreamps(head *s3mfile.ModuleHeader, schism int, stereo, gus bool) (s3mVolume.FineVolume, s3mVolume.FineVolume) {
	raw := int(head.MixingVolume)
	pcm, fm := max(raw&127, 16), 36
	switch {
	case head.FileFormatInformation == 1 && raw < 8:
		pcm = min((raw+1)*16, 127)
	case raw == 2 || raw == 18:
		pcm = 32
	case raw&127 == 0:
		pcm = 48
	}

	if schism != 0 && schism < 20181112 {
		fm = 64
	}

	if !stereo {
		pcm, fm = (pcm*8+5)/11, (fm*8+5)/11
	}

	if gus {
		pcm = 48
	}

	return s3mVolume.FineVolume(pcm), s3mVolume.FineVolume(fm)
}

func convertPixPlayPanning(data *layout.Song) {
	const (
		macro   = 'Z' - '@'
		special = 'S' - '@'
		center  = 8
	)

	left, right := 0, 0
	for _, pattern := range data.Patterns {
		for _, row := range pattern {
			for _, cell := range row.(layout.Row) {
				if cell.Command != macro {
					continue
				}

				switch {
				case cell.Info > 0x0f:
					return
				case cell.Info < center:
					left++
				case cell.Info > center:
					right++
				}
			}
		}
	}

	if left == 0 || right == 0 || left+right < data.NumChannels || right-left >= data.NumChannels {
		return
	}

	for _, pattern := range data.Patterns {
		for _, row := range pattern {
			cells := row.(layout.Row)
			for number := range cells {
				if cell := &cells[number]; cell.Command == macro {
					cell.Command, cell.Info = special, 0x80|cell.Info
				}
			}
		}
	}
}

func convertS3MFileToSong(f *s3mfile.File, getPatternLen func(patNum int) uint8, features []feature.Feature, wasModFile bool) (*layout.Song, error) {
	h, err := moduleHeaderToHeader(&f.Head)
	if err != nil {
		return nil, err
	}

	amigaLimits := (f.Head.Flags&0x0010) != 0 || wasModFile

	s := layout.Song{
		BaseSong: common.BaseSong[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]{
			System:       s3mSystem.S3MSystem,
			MixProfile:   panning.Compatible,
			MS:           settings.GetMachineSettings(amigaLimits),
			Name:         h.Name,
			InitialBPM:   h.InitialTempo,
			InitialTempo: h.InitialSpeed,
			GlobalVolume: h.GlobalVolume,
			MixingVolume: h.MixingVolume,
			InitialOrder: h.InitialOrder,
			Instruments:  make([]*instrument.Instrument[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], len(f.InstrumentPointers)),
			Patterns:     nil,
			OrderList:    make([]index.Pattern, len(f.OrderList)),
		},
	}

	f.Head.GlobalVolume = min(f.Head.GlobalVolume, s3mfile.Volume(s3mVolume.MaxVolume))
	if f.Head.GlobalVolume == 0 && f.Head.TrackerVersion < 0x1320 {
		s.GlobalVolume = s3mVolume.MaxVolume
	}

	st3 := !wasModFile && isST3Writer(f)
	var gusAddresses uint16
	if st3 {
		var hasSamples bool
		for number := range f.Instruments {
			if header, ok := f.Instruments[number].Ancillary.(*s3mfile.SCRSDigiplayerHeader); ok {
				gusAddresses |= binary.LittleEndian.Uint16(header.Reserved28[:])
				hasSamples = hasSamples || fullValue(header.Length) != 0
			}
		}

		st3 = !hasSamples || gusAddresses != 0 || f.Head.TrackerVersion == 0x1300
	}

	if f.Head.InitialSpeed == 0 || st3 && f.Head.InitialSpeed == 255 {
		s.InitialTempo = 6
	}

	if f.Head.InitialTempo < 33 {
		s.InitialBPM = 32
		if st3 {
			s.InitialBPM = 125
		}
	}

	signedSamples := f.Head.FileFormatInformation == 1
	stereoMode := (f.Head.MixingVolume&0x80) != 0 || wasModFile
	st2Vibrato := (f.Head.Flags & 0x0001) != 0
	st2Tempo := (f.Head.Flags & 0x0002) != 0
	amigaSlides := !wasModFile && f.Head.Flags&0x0004 != 0
	zeroVolOpt := (f.Head.Flags&0x0008) != 0 && !wasModFile
	sbFilterEnable := !wasModFile && f.Head.Flags&0x0020 != 0
	st300volSlides := !wasModFile && (f.Head.Flags&0x0040 != 0 || f.Head.TrackerVersion == 0x1300)
	st300portas := st3 && f.Head.TrackerVersion == 0x1300
	//ptrSpecialIsValid := (f.Head.Flags & 0x0080) != 0

	for i, o := range f.OrderList {
		s.OrderList[i] = index.Pattern(o)
	}

	s.Instruments = make([]*instrument.Instrument[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], len(f.Instruments))
	for instNum, scrs := range f.Instruments {
		sample, err := convertSCRSFullToInstrument(&scrs, signedSamples, st3, features)
		if err != nil {
			return nil, err
		}

		if sample == nil {
			continue
		}

		sample.Static.ID = channel.InstID(uint8(instNum + 1))
		s.Instruments[instNum] = sample
		if header, ok := scrs.Ancillary.(*s3mfile.SCRSAdlibHeader); ok && scrs.Head.Type >= 3 && scrs.Head.Type <= 7 {
			if s.RhythmPatches == nil {
				s.RhythmPatches = make(map[int]*instrument.OPL2)
			}

			patch := adlibPatch(header)
			patch.RhythmBit = 0x10 >> (scrs.Head.Type - 3)
			s.RhythmPatches[instNum] = patch
		}
	}

	maxPatternChannel := 3
	s.Patterns = make([]song.Pattern, len(f.Patterns))
	for patNum, pkt := range f.Patterns {
		pattern, maxCh := convertS3MPackedPattern(pkt, getPatternLen(patNum))
		if pattern == nil {
			continue
		}

		if maxPatternChannel < maxCh {
			maxPatternChannel = maxCh
		}

		s.Patterns[patNum] = pattern
	}

	schism, openMPT := s3mWriterVersions(f)
	if !wasModFile {
		s.ST3MasterVolume = uint8(f.Head.MixingVolume)
		if st3 && f.Head.TrackerVersion >= 0x1310 {
			s.ST3GUSVoices = f.Head.UltraClickRemoval
		}

		switch {
		case f.Head.FileFormatInformation == 1 && s.ST3MasterVolume < 8:
			s.ST3MasterVolume = min(127, (s.ST3MasterVolume+1)*16)
		case s.ST3MasterVolume == 2:
			s.ST3MasterVolume = 32
		case s.ST3MasterVolume == 18:
			s.ST3MasterVolume = 128 + 32
		}

		s.MixingVolume, s.FMVolume = s3mPreamps(&f.Head, schism, stereoMode || openMPT != 0, st3 && gusAddresses > 1)
	}

	sharedMem := channel.SharedMemory{
		ST3:                        st3,
		SoundBlaster:               st3 && gusAddresses <= 1,
		DeferOPLPorta:              !wasModFile && f.Head.TrackerVersion > 0x1301 && schism == 0 && (openMPT == 0 || openMPT >= 0x01310013),
		OPLRealRetrig:              openMPT != 0 && openMPT < 0x01290000,
		OPLPatchSwap:               !wasModFile && (st3 && gusAddresses <= 1 || f.Head.TrackerVersion&0xf000 == 0x3000),
		IgnoreOffsetRecall:         st3 && f.Head.TrackerVersion <= 0x1301,
		OffsetWithoutInstrument:    openMPT >= 0x01280000,
		VolSlideEveryTick:          st300volSlides,
		ST300Portas:                st300portas,
		LowPassFilterEnable:        sbFilterEnable,
		ResetMemoryAtStartOfOrder0: true,
		ST2Vibrato:                 st2Vibrato,
		ST2Tempo:                   st2Tempo,
		AmigaSlides:                amigaSlides,
		ZeroVolOptimization:        zeroVolOpt,
		AmigaLimits:                amigaLimits,
		ModCompatibility:           wasModFile,
	}

	channels := make([]layout.ChannelSetting, 0, maxPatternChannel+1)
	lastEnabledChannel := 3
	for chNum, ch := range f.ChannelSettings {
		chn := ch.GetChannel()
		cs := layout.ChannelSetting{
			Enabled:          ch.IsEnabled(),
			Muted:            !ch.IsEnabled(),
			Category:         chn.GetChannelCategory(),
			OutputChannelNum: int(ch.GetChannel() & 0x07),
			InitialVolume:    s3mVolume.Volume(s3mfile.DefaultVolume),
			PanEnabled:       stereoMode,
			InitialPanning:   s3mPanning.DefaultPanning,
			Memory: channel.Memory{
				Shared: &sharedMem,
			},
		}

		if chn >= 16 && chn <= 24 {
			cs.Category = s3mfile.ChannelCategoryOPL2Melody
			cs.OutputChannelNum = int(chn - 16)
		}

		pcmChannel := chn < 16
		switch cs.Category {
		case s3mfile.ChannelCategoryPCMLeft:
			cs.InitialPanning = s3mPanning.DefaultPanningLeft
		case s3mfile.ChannelCategoryPCMRight:
			cs.InitialPanning = s3mPanning.DefaultPanningRight
		}

		if st3 && f.Head.TrackerVersion < 0x1320 && gusAddresses <= 1 && pcmChannel {
			cs.Memory.LegacyStereoPan = cs.InitialPanning
		}

		if pf := f.Panning[chNum]; pf.IsValid() && (!st3 || pcmChannel) {
			cs.InitialPanning = s3mPanning.Panning(pf.Value())
		}

		channels = append(channels, cs)
		if cs.Enabled && lastEnabledChannel < chNum {
			lastEnabledChannel = chNum
		}
	}

	s.NumChannels = max(lastEnabledChannel, maxPatternChannel) + 1
	s.ChannelSettings = channels[:s.NumChannels]
	if writer := f.Head.TrackerVersion; !wasModFile && st3 && writer >= 0x1300 && writer < 0x1320 {
		convertPixPlayPanning(&s)
	}

	if wasModFile {
		s.SampleMix = &song.SampleMix{PreAmp: 0.5}
	} else if !s.IsOPL2Enabled() {
		s.SampleMix = &song.SampleMix{PreAmp: volume.Volume(s.MixingVolume) / 128}
		if !stereoMode {
			for idx := range s.ChannelSettings {
				cs := &s.ChannelSettings[idx]
				cs.PanEnabled = true
				cs.InitialPanning = s3mPanning.DefaultPanning
			}
		}
	}

	var channelOrders [4][]index.Channel
	for i, cs := range s.ChannelSettings {
		switch cs.Category {
		case s3mfile.ChannelCategoryPCMLeft:
			channelOrders[0] = append(channelOrders[0], index.Channel(i))
		case s3mfile.ChannelCategoryPCMRight:
			channelOrders[1] = append(channelOrders[1], index.Channel(i))
		case s3mfile.ChannelCategoryOPL2Melody:
			channelOrders[2] = append(channelOrders[2], index.Channel(i))
		case s3mfile.ChannelCategoryOPL2Drums:
			channelOrders[3] = append(channelOrders[3], index.Channel(i))
		}
	}

	for _, co := range channelOrders {
		s.ChannelOrders = append(s.ChannelOrders, co...)
	}

	return &s, nil
}

func readS3M(r io.Reader, features []feature.Feature) (song.Data, error) {
	f, err := s3mfile.Read(r)
	if err != nil {
		return nil, err
	}

	return convertS3MFileToSong(f, func(patNum int) uint8 {
		return 64
	}, features, false)
}
