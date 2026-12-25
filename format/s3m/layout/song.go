package layout

import (
	"slices"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/common"
	"github.com/gotracker/playback/format/s3m/channel"
	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mPeriod "github.com/gotracker/playback/format/s3m/period"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/loop"
	"github.com/gotracker/playback/voice/pcm"
)

type Song struct {
	common.BaseSong[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]

	ChannelSettings []ChannelSetting
	ChannelOrders   []index.Channel
	RestartRow      index.Row
	NumChannels     int
	FMVolume        s3mVolume.FineVolume
	ST3MasterVolume uint8
	ST3GUSVoices    uint8
	SampleMix       *song.SampleMix
	RhythmPatches   map[int]*instrument.OPL2
	MODLoops        [][]byte
	Amiga           bool
}

func (s *Song) IsAmiga() bool { return s.Amiga }

func (s *Song) GetRestartRow() index.Row { return s.RestartRow }

func (s *Song) GetSampleMix() *song.SampleMix { return s.SampleMix }

func (s Song) MODPeriodConverter() period.PeriodConverter[period.Amiga] {
	if !s.IsMOD() {
		return nil
	}

	base := s3mPeriod.MODAmigaConverter.(period.AmigaConverter)
	base.MinPeriod *= 2
	base.MaxPeriod *= 2
	return s3mPeriod.MODConverter{AmigaConverter: base}
}

func (s *Song) OPL2RhythmCopy() (song.Data, bool) {
	if len(s.RhythmPatches) == 0 {
		return s, false
	}

	player := *s
	player.Instruments = slices.Clone(s.Instruments)
	for slot, patch := range s.RhythmPatches {
		inst := *s.Instruments[slot]
		inst.Inst = patch
		player.Instruments[slot] = &inst
	}

	return &player, true
}

func (s *Song) ST3Master() uint8 { return s.ST3MasterVolume }

func (s *Song) GUSVoices() int {
	if s.ST3GUSVoices == 0 {
		return 16
	}

	return min(32, max(14, int(s.ST3GUSVoices)))
}

func (s *Song) S3MPlaybackCopy(replay settings.S3MReplay) song.Data {
	if s.IsMOD() || len(s.ChannelSettings) == 0 || s.ChannelSettings[0].Memory.Shared == nil {
		return s
	}

	player := *s
	player.ChannelSettings = slices.Clone(s.ChannelSettings)
	shared := *s.ChannelSettings[0].Memory.Shared
	shared.OffsetWithoutInstrument = replay.OffsetWithoutInstrument
	shared.OPLRealRetrig = replay.OPLRealRetrig
	shared.DeferOPLPorta = replay.DeferOPLPorta
	for idx := range player.ChannelSettings {
		player.ChannelSettings[idx].Memory.Shared = &shared
	}

	return &player
}

func (s *Song) ST3PlaybackCopy(platform settings.Platform, limits bool) song.Data {
	return s.ST3VersionCopy(settings.PlayerST321, platform, limits)
}

func (s *Song) ST3VersionCopy(version settings.Player, platform settings.Platform, limits bool) song.Data {
	return s.ST3RackCopy(version, &settings.UserSettings{Platform: platform, UseHardwareLimits: limits})
}

func (s *Song) ST3RackCopy(version settings.Player, user *settings.UserSettings) song.Data {
	if s.IsMOD() || len(s.ChannelSettings) == 0 || s.ChannelSettings[0].Memory.Shared == nil {
		return nil
	}

	assignments, err := user.CardAssignments(len(s.ChannelSettings))
	if err != nil {
		return nil
	}

	player := *s
	player.SampleMix = nil
	player.ChannelSettings = slices.Clone(s.ChannelSettings)
	shared := *s.ChannelSettings[0].Memory.Shared
	early := version == settings.PlayerST300 || version == settings.PlayerST301
	legacy := early || version == settings.PlayerST303
	shared.ST3, shared.ST321Effects = true, true
	shared.ST300Portas = version == settings.PlayerST300
	shared.VolSlideEveryTick = shared.ST300Portas || shared.VolSlideEveryTick
	if legacy {
		player.ST3GUSVoices = 0
	}

	shared.DeferOPLPorta, shared.OPLPatchSwap, shared.OPLRealRetrig = !early, true, false
	shared.IgnoreOffsetRecall, shared.OffsetWithoutInstrument = early, false
	platforms := user.Cards
	if len(platforms) == 0 {
		platforms = []settings.Platform{user.Platform}
	}

	memories := make([]channel.SharedMemory, len(platforms))
	for card, platform := range platforms {
		memories[card] = shared
		memories[card].SoundBlaster = platform.UsesST3SoundBlaster()
		memories[card].GUSPanning = !legacy && platform.IsGUS()
	}

	var cardOwners [settings.MaxCards][25]int
	var remap [32]int
	duplicates := false
	var pcmChannels [settings.MaxCards]int
	for idx := range player.ChannelSettings {
		card := 0
		if assignments != nil {
			card = assignments[idx]
		}

		platform := platforms[card]
		paula := platform == settings.PlatformA500 || platform == settings.PlatformA1200
		shared, owners := &memories[card], &cardOwners[card]
		setting := &player.ChannelSettings[idx]
		setting.Memory.Shared = shared
		setting.Memory.LegacyStereoPan = 0
		setting.PanEnabled = s.ST3MasterVolume&0x80 != 0
		setting.InitialPanning = s3mPanning.DefaultPanning
		slot := setting.OutputChannelNum
		switch setting.Category {
		case s3mfile.ChannelCategoryPCMLeft:
			setting.InitialPanning = 0
			setting.Memory.LegacyStereoPan = s3mPanning.DefaultPanningLeft
		case s3mfile.ChannelCategoryPCMRight:
			slot += 8
			setting.InitialPanning = s3mPanning.MaxPanning
			setting.Memory.LegacyStereoPan = s3mPanning.DefaultPanningRight
		case s3mfile.ChannelCategoryOPL2Melody:
			slot += 16
		default:
			setting.Enabled, setting.Muted = false, true
		}

		if shared.GUSPanning && slot < 16 {
			setting.InitialPanning = s.ChannelSettings[idx].InitialPanning
		}

		if version == settings.PlayerST320 || !shared.SoundBlaster && !paula {
			setting.Memory.LegacyStereoPan = 0
		}

		if !setting.Enabled || setting.Muted || slot < 0 || slot >= len(owners) || idx >= len(remap) {
			continue
		}

		if owners[slot] == 0 {
			owners[slot] = idx + 1
			if paula && user.UseHardwareLimits && slot < 16 {
				setting.PanEnabled, setting.Memory.LegacyStereoPan = true, 0
				setting.InitialPanning = 0
				if pcmChannels[card] == 1 || pcmChannels[card] == 2 {
					setting.InitialPanning = s3mPanning.MaxPanning
				}

				pcmChannels[card]++
			}
		} else {
			remap[idx], duplicates = owners[slot], true
			setting.Enabled, setting.Muted = false, true
		}
	}

	if duplicates {
		player.Patterns = slices.Clone(s.Patterns)
		for pattern, rows := range s.Patterns {
			player.Patterns[pattern] = slices.Clone(rows)
			for row, input := range rows {
				cells, _ := input.(Row)
				var merged Row
				for idx, cell := range cells {
					if idx >= len(remap) || remap[idx] == 0 || cell.What == 0 {
						continue
					}

					if merged == nil {
						merged = slices.Clone(cells)
					}

					owner := remap[idx] - 1
					cell.What = cell.What&^31 | s3mfile.PatternFlags(owner)
					merged[owner], merged[idx] = cell, channel.Data{}
				}

				if merged != nil {
					player.Patterns[pattern][row] = merged
				}
			}
		}
	}

	return &player
}

func (s *Song) PlaybackCopy() song.Data {
	if len(s.MODLoops) == 0 {
		return s
	}

	player := *s
	player.Instruments = slices.Clone(s.Instruments)
	for slot, raw := range s.MODLoops {
		if len(raw) == 0 || s.Instruments[slot] == nil {
			continue
		}

		inst := *s.Instruments[slot]
		source, ok := inst.Inst.(*instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning])
		if !ok || source.SustainLoop == nil || !source.SustainLoop.Enabled() {
			continue
		}

		var bounds loop.Settings
		switch active := source.SustainLoop.(type) {
		case *loop.Normal:
			bounds = active.Settings
		case *loop.Legacy:
			bounds = active.Settings
		}

		if bounds.Begin < 0 || bounds.End > len(raw) || bounds.End <= bounds.Begin {
			continue
		}

		local := *source
		frames := slices.Clone(raw)
		local.Sample = pcm.NewSample(frames, len(frames), 1, pcm.SampleDataFormat8BitSigned)
		local.InvertLoop = frames[bounds.Begin:bounds.End]
		inst.Inst = &local
		player.Instruments[slot] = &inst
	}

	return &player
}

func (s Song) IsMOD() bool {
	return len(s.ChannelSettings) > 0 && s.ChannelSettings[0].Memory.Shared != nil && s.ChannelSettings[0].Memory.Shared.ModCompatibility
}

func (s Song) GetMachineSettings() any {
	if s.IsMOD() {
		return s.MS
	}

	settings := *s.MS
	converter := s3mPeriod.TunedConverter
	if s.SampleMix != nil {
		converter.MinPeriod = 1
	}

	settings.PeriodConverter = converter
	return &settings
}

func (s Song) SupportsSoundBlasterFilter() bool {
	if len(s.ChannelSettings) == 0 {
		return false
	}

	shared := s.ChannelSettings[0].Memory.Shared
	return shared != nil && shared.SoundBlaster && !shared.ModCompatibility
}

func (s Song) UsesSoundBlasterFilter() bool {
	return s.SupportsSoundBlasterFilter() && s.ChannelSettings[0].Memory.Shared.LowPassFilterEnable
}

func (s Song) OPL2Gain() volume.Volume {
	if s.FMVolume == 0 || s.MixingVolume == 0 {
		return 1
	}

	return s.FMVolume.ToVolume() / s.MixingVolume.ToVolume()
}

func (s Song) OPL3Preamp() int {
	return int(s.FMVolume)
}

// GetNumChannels returns the number of channels the song has
func (s Song) GetNumChannels() int {
	return s.NumChannels
}

// GetChannelSettings returns the channel settings at index `channelNum`
func (s Song) GetChannelSettings(channelNum index.Channel) song.ChannelSettings {
	return s.ChannelSettings[channelNum]
}

func (s Song) GetRowRenderStringer(row song.Row, channels int, longFormat bool) render.RowStringer {
	nch := min(s.NumChannels, channels)
	return render.SnapshotRow[Row, channel.Data, s3mVolume.Volume](row, nch, longFormat, s.ChannelSettings)
}

func (s Song) ForEachChannel(enabledOnly bool, fn func(ch index.Channel) (bool, error)) error {
	for _, ch := range s.ChannelOrders {
		cs := &s.ChannelSettings[ch]
		if enabledOnly {
			if !cs.Enabled || (cs.Muted && s.MS.Quirks.DoNotProcessEffectsOnMutedChannels) {
				continue
			}
		}
		cont, err := fn(ch)
		if err != nil {
			return err
		}
		if !cont {
			break
		}
	}
	return nil
}

func (s *Song) RequiresOPL3() bool {
	for _, setting := range s.ChannelSettings {
		if number := setting.GetOPLChannel(); number.IsValid() && number >= 9 && setting.Enabled {
			return true
		}
	}

	return false
}

func (s Song) IsOPL2Enabled() bool {
	for _, inst := range s.Instruments {
		if inst != nil {
			if _, ok := inst.Inst.(*instrument.OPL2); ok {
				return true
			}
		}
	}

	for _, cs := range s.ChannelSettings {
		if !cs.Enabled || cs.Muted {
			continue
		}

		if cs.GetOPLChannel().IsValid() {
			return true
		}
	}
	return false
}
