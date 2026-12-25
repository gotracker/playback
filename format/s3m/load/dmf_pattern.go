package load

import (
	"bytes"
	"io"
	"math/bits"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/song"
)

type dmfState struct {
	realBPM bool
	beat    int
	ticks   int
	bpm     int
	speed   int
	last    [dmfMaxTracks + 1]byte
	queued  [dmfMaxTracks + 1]byte
}

func (state *dmfState) pattern(source dmfPattern, tracks int) (song.Pattern, error) {
	state.beat = source.beat
	pattern := importedPattern(source.rows, tracks+1)
	for lane := source.tracks + 1; lane <= tracks; lane++ {
		setNote(pattern[0].(layout.Row), lane, 0xfe, 0)
	}

	buf := bytes.NewBuffer(source.events)
	var skip [dmfMaxTracks + 1]byte
	for number, target := range pattern {
		row := target.(layout.Row)
		var tempo, delay byte
		for lane := range source.tracks + 1 {
			if skip[lane] != 0 {
				skip[lane]--
				continue
			}

			flags, err := buf.ReadByte()
			if err != nil {
				return nil, err
			}

			if flags&0x80 != 0 {
				skip[lane], err = buf.ReadByte()
				if err != nil {
					return nil, err
				}
			}

			if lane == 0 {
				command := flags & 0x3f
				var value byte
				if command != 0 {
					value, err = buf.ReadByte()
					if err != nil {
						return nil, err
					}
				}

				tempo = state.timing(command, int(value), number == 0)
				if command == 4 {
					delay = value
				}

				continue
			}

			length := bits.OnesCount8(flags&0x70) + 2*bits.OnesCount8(flags&0x0e)
			event := buf.Next(length)
			if len(event) != length {
				return nil, io.ErrUnexpectedEOF
			}

			state.event(row, lane, flags, event)
		}

		if tempo != 0 {
			row = dmfGlobal(row, 'T', tempo)
			row = dmfGlobal(row, 'A', byte(state.speed))
		}

		if delay>>4 != 0 {
			row = dmfGlobal(row, 'S', 0xe0|delay>>4)
		}

		if delay&15 != 0 {
			ticks := min(15, max(1, int(delay&15)*state.speed/15))
			row = dmfGlobal(row, 'S', 0x60|byte(ticks))
		}

		pattern[number] = row
	}

	return pattern, nil
}

func dmfGlobal(row layout.Row, command, value byte) layout.Row {
	for lane := range row {
		if !row[lane].HasCommand() {
			setCommand(row, lane, command, value)
			return row
		}
	}

	row = append(row, channel.Data{})
	setCommand(row, len(row)-1, command, value)
	return row
}

func (state *dmfState) timing(command byte, value int, first bool) byte {
	changed := first && state.realBPM
	switch command {
	case 1:
		state.realBPM, state.ticks = false, max(value, 1)
		changed = true
	case 2:
		if value != 0 {
			state.realBPM, state.bpm = true, value
			changed = true
		}
	case 3:
		state.beat = value >> 4
		if state.beat == 0 {
			state.realBPM = false
		}

		changed = state.realBPM
	case 6, 7:
		if value != 0 {
			if command == 7 {
				value = -value
			}

			target := &state.ticks
			if state.realBPM {
				target = &state.bpm
			}

			*target = min(255, max(1, *target+value))
			changed = true
		}
	}

	if !changed || state.realBPM && state.beat == 0 {
		return 0
	}

	rate := (state.ticks + 1) * 30
	if state.realBPM {
		rate = state.bpm * state.beat * 2
		state.ticks = max(1, rate/30-1)
	}

	state.speed = min(255, max(1, (256*48-1)/rate))
	return byte(min(255, max(32, rate*state.speed/48)))
}

func (state *dmfState) event(row layout.Row, lane int, flags byte, event []byte) {
	var instrument, note byte
	if flags&0x40 != 0 {
		instrument, event = event[0], event[1:]
	}

	slide := instrument == 0
	if flags&0x20 != 0 {
		note, event = event[0], event[1:]
		switch {
		case note >= 1 && note <= 108:
			state.last[lane] = note
		case note >= 129 && note <= 236:
			state.queued[lane], note = note&127, 0
		case note != 255:
			note = 0
		}
	}

	if note == 0 && instrument != 0 {
		note, instrument = state.last[lane], 0
	}

	if flags&0x10 != 0 {
		setVolume(row, lane, byte((int(event[0])+2)/4))
		event = event[1:]
	}

	var command, param byte
	if flags&8 != 0 {
		effect, value := event[0], event[1]
		event = event[2:]
		switch effect {
		case 1, 2:
			note = 255
		case 3:
			note = state.last[lane]
		case 4:
			if note == 0 {
				note = state.last[lane]
			}

			if delay := state.delay(value); delay != 0 {
				command, param = 'S', 0xd0|delay
			}
		case 5:
			command, param = 'Q', max(1, state.delay(value))
		case 6, 7, 8, 9:
			if note == 0 {
				note = state.last[lane]
			}

			command, param = 'O', value
		}
	}

	if flags&4 != 0 {
		effect, value := event[0], event[1]
		event = event[2:]
		switch effect {
		case 1:
			if note > 0 && note < 255 {
				note = byte(min(108, max(1, int(note)+int(int8(value))/16)))
			}
		case 2:
			if delay := state.delay(value); delay != 0 {
				setCommand(row, lane, 'S', 0xd0|delay)
			}
		case 3:
			setCommand(row, lane, 'J', value)
		case 4, 5, 6:
			if effect == 6 && note == 0 {
				note = state.queued[lane]
			}

			if value != 0 {
				if effect != 6 && value < 16 || state.speed < 2 {
					value |= 0xf0
				} else {
					value = byte(max(1, int(value)/(state.speed-1)))
				}
			}

			setCommand(row, lane, "FEG"[effect-4], value)
		case 7:
			note = min(value, 107) + 1
			setCommand(row, lane, 'G', 255)
		case 8, 9, 10:
			setCommand(row, lane, 'H', state.vibrato(value))
		case 11:
			setCommand(row, lane, 'I', state.tremor(value))
		case 12:
			if delay := state.delay(value); delay > 0 {
				setCommand(row, lane, 'S', 0xc0|delay)
			} else {
				note = 255
			}
		}
	}

	if flags&2 != 0 {
		state.volumeEffect(row, lane, event[0], event[1])
	}

	if command != 0 {
		setCommand(row, lane, command, param)
	}

	if note == 255 {
		setNote(row, lane, s3mfile.StopNote, instrument)
	} else if note != 0 {
		setNote(row, lane, amfPitch(min(107, int(note)+11)), instrument)
		if slide && !row[lane].HasCommand() {
			setCommand(row, lane, 'G', 255)
		}
	}
}

func (state *dmfState) delay(value byte) byte {
	return byte(min(15, int(value)*state.speed/255))
}

func (state *dmfState) vibrato(value byte) byte {
	period := max(1, int(value>>4)) * state.speed
	return byte(min(15, max(1, 128/period)))<<4 | max(1, value&15)
}

func (state *dmfState) tremor(value byte) byte {
	duration := func(part byte) byte {
		return byte(min(15, max(1, int(part)*state.speed/15)))
	}

	return duration(value>>4)<<4 | duration(value&15)
}

func (state *dmfState) volumeEffect(row layout.Row, lane int, effect, value byte) {
	if effect == 7 && !row[lane].HasVolume() {
		setVolume(row, lane, 128+byte((int(value)+2)/4))
		return
	}

	if row[lane].HasCommand() {
		return
	}

	switch effect {
	case 1, 2, 8, 9:
		command := byte('D')
		if effect >= 8 {
			command = 'P'
		}

		amount := max(1, int(value)/4)
		fine := amount < 15 || state.speed < 2
		if !fine {
			amount = (amount + state.speed - 2) / (state.speed - 1)
		}

		param := byte(min(15, amount))
		if effect == 1 || effect == 8 {
			param <<= 4
			if fine {
				param |= 15
			}
		} else if fine {
			param |= 0xf0
		}

		setCommand(row, lane, command, param)
	case 3:
		setCommand(row, lane, 'I', state.tremor(value))
	case 4, 5, 6:
		setCommand(row, lane, 'R', state.vibrato(value))
	case 7:
		setCommand(row, lane, 'X', byte((int(value)+1)/2))
	case 10:
		setCommand(row, lane, 'Y', state.vibrato(value))
	}
}
