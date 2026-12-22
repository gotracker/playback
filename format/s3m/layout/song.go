package layout

import (
	"slices"

	"github.com/gotracker/playback/format/common"
	"github.com/gotracker/playback/format/s3m/channel"
	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mPeriod "github.com/gotracker/playback/format/s3m/period"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/loop"
	"github.com/gotracker/playback/voice/pcm"
)

type Song struct {
	common.BaseSong[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]

	ChannelSettings []ChannelSetting
	ChannelOrders   []index.Channel
	NumChannels     int
	FMVolume        s3mVolume.FineVolume
	RhythmPatches   map[int]*instrument.OPL2
	MODLoops        [][]byte
	Amiga           bool
}

func (s *Song) IsAmiga() bool { return s.Amiga }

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

func (s Song) GetMachineSettings() any {
	if len(s.ChannelSettings) > 0 {
		if shared := s.ChannelSettings[0].Memory.Shared; shared != nil && shared.ModCompatibility {
			return s.MS
		}
	}

	settings := *s.MS
	settings.PeriodConverter = s3mPeriod.TunedConverter
	return &settings
}

func (s Song) UsesSoundBlasterFilter() bool {
	if len(s.ChannelSettings) == 0 {
		return false
	}

	shared := s.ChannelSettings[0].Memory.Shared
	return shared != nil && shared.SoundBlaster && shared.LowPassFilterEnable && !shared.ModCompatibility
}

func (s Song) OPL2Gain() volume.Volume {
	if s.FMVolume == 0 || s.MixingVolume == 0 {
		return 1
	}

	return s.FMVolume.ToVolume() / s.MixingVolume.ToVolume()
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
	vm := render.NewRowViewModel[channel.Data](nch)
	song.ForEachRowChannel(row, func(ch index.Channel, d song.ChannelData[s3mVolume.Volume]) (bool, error) {
		if int(ch) >= nch || !s.ChannelSettings[ch].Enabled || s.ChannelSettings[ch].Muted {
			return true, nil
		}

		vm.Channels[ch] = d.(channel.Data)
		return true, nil
	})
	return render.FormatRowText(vm, longFormat)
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
