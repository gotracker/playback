package layout

import (
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/format/common"
	"github.com/gotracker/playback/format/xm/channel"
	xmPanning "github.com/gotracker/playback/format/xm/panning"
	xmVolume "github.com/gotracker/playback/format/xm/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/song"
)

// Song is the full definition of the song data of an XM file
type Song[TPeriod period.Period] struct {
	common.BaseSong[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]

	InstrumentNoteMap map[uint8]SemitoneSamples
	ChannelSettings   []ChannelSetting
	SampleMix         *song.SampleMix
	FilterPlugins     map[int]filter.Info
	ChannelPlugins    []uint32
}

func (s *Song[TPeriod]) GetFilterPlugins() (map[int]filter.Info, []uint32) {
	return s.FilterPlugins, s.ChannelPlugins
}

func (s *Song[TPeriod]) GetSampleMix() *song.SampleMix {
	return s.SampleMix
}

type SemitoneSamples [96]int // semitone -> instrument index

// GetNumChannels returns the number of channels the song has
func (s Song[TPeriod]) GetNumChannels() int {
	return len(s.ChannelSettings)
}

// GetChannelSettings returns the channel settings at index `channelNum`
func (s Song[TPeriod]) GetChannelSettings(channelNum index.Channel) song.ChannelSettings {
	return s.ChannelSettings[channelNum]
}

// GetInstrument returns the instrument interface indexed by `instNum` (0-based)
func (s Song[TPeriod]) GetInstrument(instID int, st note.Semitone) (instrument.InstrumentIntf, note.Semitone) {
	if instID == 0 {
		return nil, note.UnchangedSemitone
	}

	idx := instID - 1

	i := idx
	if inm, ok := s.InstrumentNoteMap[uint8(idx)]; ok {
		if int(st) >= len(inm) {
			return nil, st
		}

		i = inm[st]
	} else if idx >= 0 && idx < len(s.Instruments) {
		if number := s.Instruments[idx].InstrumentNumber(); number != 0 && number != instID {
			return nil, st
		}
	}

	if i < 0 || i >= len(s.Instruments) || s.Instruments[i] == nil {
		return nil, st
	}

	return s.Instruments[i], st
}

func (s Song[TPeriod]) GetRowRenderStringer(row song.Row, channels int, longFormat bool) render.RowStringer {
	return render.SnapshotRow[Row[TPeriod], channel.Data[TPeriod], xmVolume.XmVolume](row, channels, longFormat, s.ChannelSettings)
}

func (s Song[TPeriod]) ForEachChannel(enabledOnly bool, fn func(ch index.Channel) (bool, error)) error {
	for i, cs := range s.ChannelSettings {
		if enabledOnly {
			if !cs.Enabled || (cs.Muted && s.MS.Quirks.DoNotProcessEffectsOnMutedChannels) {
				continue
			}
		}
		cont, err := fn(index.Channel(i))
		if err != nil {
			return err
		}
		if !cont {
			break
		}
	}
	return nil
}
