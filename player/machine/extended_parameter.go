package machine

import (
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/song"
)

func ExtendedParameter(player MachineTicker, ch index.Channel, value, limit int) (int, bool) {
	reader, ok := player.(interface {
		continuation(index.Channel, int) (byte, bool)
	})
	if !ok {
		return value, false
	}

	for extra := range limit {
		param, found := reader.continuation(ch, extra+1)
		if !found {
			return value, extra != 0
		}

		value = value<<8 | int(param)
	}

	return value, limit > 0
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) continuation(ch index.Channel, distance int) (byte, bool) {
	pos := m.ticker.current
	pattern, err := m.songData.GetPatternByOrder(pos.Order)
	next := int(pos.Row) + distance
	if err != nil || next >= len(pattern) {
		return 0, false
	}

	row, ok := pattern[next].(interface {
		Len() int
		PlaybackChannel(int) song.ChannelData[TVolume]
	})
	if !ok || int(ch) >= row.Len() {
		return 0, false
	}

	cell, ok := row.PlaybackChannel(int(ch)).(interface{ ParameterContinuation() (byte, bool) })
	if !ok {
		return 0, false
	}

	return cell.ParameterContinuation()
}
