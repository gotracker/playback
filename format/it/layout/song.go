package layout

import (
	"fmt"
	"math"
	"slices"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/format/common"
	"github.com/gotracker/playback/format/it/channel"
	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/song"
)

type SemitoneSample uint32

func (s SemitoneSample) Split() (int, note.Semitone) {
	return int(s>>8) - 1, note.Semitone(s & 0xFF)
}

func NewSemitoneSample(sampIdx int, remap note.Semitone) SemitoneSample {
	return SemitoneSample(sampIdx+1)<<8 | SemitoneSample(remap)
}

type SemitoneSamples [120]SemitoneSample // semitone -> sample + semitone remap

// Song is the full definition of the song data of an IT file
type Song[TPeriod period.Period] struct {
	common.BaseSong[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]

	InstrumentNoteMap map[uint8]SemitoneSamples
	TunedPeriods      map[uint8]*[120]TPeriod
	TuningRatios      map[uint8]*[120]float64
	ChannelSettings   []ChannelSetting
	SampleMix         *song.SampleMix
	FilterPlugins     map[int]filter.Info
	ChannelPlugins    []uint32
}

func (s *Song[TPeriod]) GetSampleMix() *song.SampleMix {
	return s.SampleMix
}

func (s *Song[TPeriod]) ITPlaybackCopy(replay settings.ITReplay) song.Data {
	player := *s
	player.ChannelSettings = slices.Clone(s.ChannelSettings)
	if len(player.ChannelSettings) != 0 && player.ChannelSettings[0].Memory.Shared != nil {
		shared := *player.ChannelSettings[0].Memory.Shared
		shared.IgnoreHighOffset = replay.IgnoreHighOffset
		shared.NoTempoSlides = replay.NoTempoSlides
		shared.BasicVolumeColumn = replay.BasicVolumeColumn
		shared.NoFilterMacros = replay.NoFilterMacros
		shared.RestartPortaSample = replay.RestartPortaSample
		shared.LegacyMultiSample = replay.LegacyMultiSample
		shared.LegacyCombinedPorta = replay.LegacyCombinedPorta
		if replay.ClassicFilters {
			shared.ExtendedFilterRange = false
		}

		for idx := range player.ChannelSettings {
			player.ChannelSettings[idx].Memory.Shared = &shared
		}
	}

	if replay.NoVolumeSwing || replay.NoInstrumentFilters {
		player.Instruments = slices.Clone(s.Instruments)
		for slot, original := range s.Instruments {
			if original == nil {
				continue
			}

			inst := *original
			if replay.NoVolumeSwing {
				inst.Static.VolumeVariation = 0
			}

			if replay.NoInstrumentFilters && inst.Static.VoiceFilter.Name == "itresonant" {
				inst.Static.VoiceFilter = filter.Info{}
			}

			player.Instruments[slot] = &inst
		}
	}

	return &player
}

func (s *Song[TPeriod]) VisitBefore(target index.Order, targetRow index.Row, visit func(index.Order, index.Row) bool) {
	var played [256]bool
	limit := min(len(s.OrderList), len(played))
	for start := 0; start <= int(target) && start < limit; start++ {
		if played[start] || s.OrderList[start] >= index.NextPattern {
			continue
		}

		order, row := start, 0
		for order < limit && s.OrderList[order] != index.InvalidPattern {
			if s.OrderList[order] == index.NextPattern {
				order++
				continue
			}

			pattern, err := s.GetPatternByOrder(index.Order(order))
			if err != nil || len(pattern) == 0 {
				break
			}

			if row >= len(pattern) {
				row = 0
			}

			if order == int(target) && row == int(targetRow) {
				return
			}

			if !visit(index.Order(order), index.Row(row)) {
				break
			}

			played[order] = true
			cells, _ := pattern[row].(Row[TPeriod])
			jump, nextRow := -1, 0
			for _, cell := range cells {
				if !cell.What.HasCommand() {
					continue
				}

				switch cell.Effect {
				case 'B' - '@':
					jump = int(cell.EffectParameter)
				case 'C' - '@':
					if jump < 0 {
						jump = order + 1
					}

					nextRow = int(cell.EffectParameter)
				}
			}

			row++
			if jump >= 0 {
				order, row = jump, nextRow
			} else if row >= len(pattern) {
				order, row = order+1, 0
			}
		}
	}
}

func (s *Song[TPeriod]) GetFilterPlugins() (map[int]filter.Info, []uint32) {
	return s.FilterPlugins, s.ChannelPlugins
}

// GetNumChannels returns the number of channels the song has
func (s Song[TPeriod]) GetNumChannels() int {
	return len(s.ChannelSettings)
}

// GetChannelSettings returns the channel settings at index `channelNum`
func (s Song[TPeriod]) GetChannelSettings(channelNum index.Channel) song.ChannelSettings {
	return s.ChannelSettings[channelNum]
}

func (s Song[TPeriod]) IsUnmappedKey(instID int, key note.Semitone) bool {
	keyboard, exists := s.InstrumentNoteMap[uint8(instID)]
	return exists && (int(key) >= len(keyboard) || keyboard[key] == 0)
}

func (s *Song[TPeriod]) HasTuning(instrument int) bool {
	return instrument > 0 && instrument <= 255 && s.TuningRatios[uint8(instrument)] != nil
}

func (s *Song[TPeriod]) TunedPeriod(instrument int, key note.Semitone) (TPeriod, bool) {
	if table := s.TunedPeriods[uint8(instrument)]; table != nil && int(key) < len(table) {
		return table[key], !table[key].IsInvalid()
	}

	var empty TPeriod
	return empty, false
}

func (s *Song[TPeriod]) TunedArpeggio(instrument int, key note.Semitone, delta int8, base TPeriod) (TPeriod, bool, error) {
	ratios := s.TuningRatios[uint8(instrument)]
	if ratios == nil || s.IsUnmappedKey(instrument, key) {
		return base, false, nil
	}

	sample, mapped := s.InstrumentNoteMap[uint8(instrument)][key].Split()
	shifted := int(mapped) + int(delta)
	hz, ok := any(base).(period.Hertz)
	if !ok || sample < 0 || sample >= len(s.Instruments) || shifted < 0 || shifted >= len(ratios) {
		return base, false, fmt.Errorf("MPTM: unsupported arpeggio key %d", shifted)
	}

	rate := float64(s.Instruments[sample].SampleRate)
	if original, found := s.TunedPeriod(instrument, key); found && any(original) != any(base) {
		rate = float64(hz) / ratios[mapped]
	}

	pitch := math.Round(rate * ratios[shifted])
	if !(pitch >= 1 && pitch <= math.MaxInt32) {
		return base, false, fmt.Errorf("MPTM: unsupported arpeggio frequency for key %d", shifted)
	}

	return any(period.Hertz(pitch)).(TPeriod), true, nil
}

func (s Song[TPeriod]) GetInstrument(instID int, st note.Semitone) (instrument.InstrumentIntf, note.Semitone) {
	if instID <= 0 || instID > 255 {
		return nil, st
	}

	idx := instID - 1

	if len(s.InstrumentNoteMap) != 0 {
		keyboard, ok := s.InstrumentNoteMap[uint8(instID)]
		if !ok || int(st) >= len(keyboard) || keyboard[st] == 0 {
			return nil, st
		}

		idx, st = keyboard[st].Split()
	}

	if idx < 0 || idx >= len(s.Instruments) {
		return nil, st
	}

	return s.Instruments[idx], st
}

func (s Song[TPeriod]) GetRowRenderStringer(row song.Row, channels int, longFormat bool) render.RowStringer {
	return render.SnapshotRow[Row[TPeriod], channel.Data[TPeriod], itVolume.Volume](row, channels, longFormat, s.ChannelSettings)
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
