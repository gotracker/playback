package load

import (
	"math/bits"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/machine/instruction"
	"github.com/gotracker/playback/song"
)

type ftmVisits struct {
	layout.Row
	lane  int
	ticks map[index.Order][]ftmTick
}

func (visits *ftmVisits) PlaybackChannel(lane int) song.ChannelData[volume.Volume] {
	if lane == visits.lane {
		return stmEffectCell{Data: visits.Row[lane], extra: []instruction.Instruction{visits}}
	}

	return visits.Row.PlaybackChannel(lane)
}

func (visits *ftmVisits) TraceData() string { return "FTM" }

func (visits *ftmVisits) Tick(_ index.Channel, player stmMachine, tick int) error {
	if events := visits.ticks[player.GetPosition().Order]; tick < len(events) {
		return events[tick].apply(player)
	}

	return nil
}

func ftmSchedule(patterns []song.Pattern, tracks [][ftmChannels]uint16, orders []byte, effects [64][]byte, speed int, enabled byte) error {
	const maxTicks = 1 << 19
	control := bits.TrailingZeros8(enabled) % ftmChannels
	var voices [ftmChannels]ftmVoice
	for lane := range voices {
		voices[lane].level = 64
	}

	var total int
	budget := 1 << 21
	for order, measure := range orders {
		pattern := patterns[measure]
		for number, target := range pattern {
			cells := tracks[int(measure)*len(pattern)+number]
			var event ftmTick
			for lane, cell := range cells {
				voices[lane].start(lane, cell, speed, &event)
			}

			var ticks []ftmTick
			for tick := 0; tick < speed; tick++ {
				total++
				if total > maxTicks {
					return errInvalidModule
				}

				for lane := range voices {
					voices[lane].advance(lane, &event)
				}

				for lane := range voices {
					if err := voices[lane].run(&voices, &effects, &event, &budget); err != nil {
						return err
					}
				}

				if event.speed != 0 {
					speed = int(event.speed)
				}

				if event != (ftmTick{}) {
					ticks = append(ticks, make([]ftmTick, tick+1-len(ticks))...)
					ticks[tick] = event
					event = ftmTick{}
				}
			}

			if ticks == nil {
				continue
			}

			row, ok := target.(*ftmVisits)
			if !ok {
				row = &ftmVisits{Row: target.(layout.Row), lane: control, ticks: make(map[index.Order][]ftmTick)}
				pattern[number] = row
			}

			row.ticks[index.Order(order)] = ticks
		}
	}

	return nil
}
