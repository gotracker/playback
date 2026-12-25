package load

import (
	"math"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/song"
)

func (module *graoumfSong) pattern(data []byte, rows, tracks, eventSize, coding int) song.Pattern {
	pattern := make(song.Pattern, rows)
	lastKey, lastInst := make([]byte, module.channels), make([]byte, module.channels)
	for rowNum := range pattern {
		row := make(layout.Row[period.Hertz], module.channels)
		var offsets *graoumfOffsetRow
		pattern[rowNum] = row
		for lane := range min(tracks, module.channels) {
			start := (rowNum*tracks + lane) * eventSize
			event := data[start : start+eventSize]
			cell := &row[lane]
			key := event[0]
			if module.version < 0 {
				if key >= 24 && key < 84 {
					key += 12
				} else {
					key = 0
				}
			}

			if key > 0 && key < 120 {
				cell.What |= itfile.ChannelDataFlagNote
				cell.Note, lastKey[lane] = itfile.Note(key), key
			}

			if event[1] != 0 {
				cell.What |= itfile.ChannelDataFlagInstrument
				cell.Instrument, lastInst[lane] = event[1], event[1]
			}

			if module.version >= 0 && event[4] != 0 {
				cell.What |= itfile.ChannelDataFlagVolPan
				if coding == 0 {
					cell.VolPan = event[4] / 4
				} else if event[4] >= 0x10 && event[4] <= 0x50 {
					cell.VolPan = event[4] - 0x10
				}
			}

			falcon := module.version <= graoumfFalconVersion
			inherited := falcon && event[2]>>4 == 9 && (!cell.HasNote() || event[1] == 0)
			if inherited || falcon && event[2] == 0xa9 || module.version >= 0 && (event[2] == 0xbe || event[2] == 0xbf) {
				if offsets == nil {
					offsets = &graoumfOffsetRow{Row: row, positions: make([]uint16, module.channels), modern: !falcon}
					pattern[rowNum] = offsets
				}

				if offsets.dynamic == nil {
					offsets.dynamic = make(map[int]graoumfCommand)
					offsets.source = module.playbackSource()
				}

				offsets.dynamic[lane] = graoumfCommand{cell: *cell, effect: event[2], param: event[3]}
			}

			if event[2]>>4 == 9 || module.version >= 0 && (event[2] == 0xba || event[2] == 0xbb) {
				offset := module.offset(event[2], event[3], lastKey[lane], lastInst[lane])
				cell.What |= itfile.ChannelDataFlagCommand
				cell.Effect, cell.EffectParameter = 'O'-'@', channel.DataEffect(offset)
				modern := module.version > graoumfFalconVersion
				if modern || !cell.HasNote() || offset > 255 || offset == 0 {
					if offsets == nil {
						offsets = &graoumfOffsetRow{Row: row, positions: make([]uint16, module.channels), modern: modern}
						pattern[rowNum] = offsets
					}

					offsets.positions[lane] = uint16(offset + 1)
				}
			} else if event[2] != 0 {
				module.effect(cell, event[2], event[3], lastKey[lane], lastInst[lane])
			}

			if module.version == -4 && event[4] != 0 {
				cell.What |= itfile.ChannelDataFlagVolPan
				cell.VolPan = byte((int(event[4]) + 1) / 4)
			}
		}
	}

	return pattern
}

func (module *graoumfSong) playbackSource() *graoumfSong {
	if module.playback == nil {
		source := &graoumfSong{version: module.version}
		source.file.Instruments = module.file.Instruments
		source.file.Samples = make([]itfile.FullSample, len(module.file.Samples))
		for slot, sample := range module.file.Samples {
			source.file.Samples[slot].Header = sample.Header
		}

		module.playback = source
	}

	return module.playback
}

func (module *graoumfSong) sample(key, number byte) *itfile.Sample {
	file := &module.file
	if len(file.Instruments) != 0 {
		if number == 0 || int(number) > len(file.Instruments) {
			return nil
		}

		inst, ok := file.Instruments[number-1].(*itfile.IMPIInstrument)
		if !ok {
			return nil
		}

		number = inst.NoteSampleKeyboard[key].Sample
	}

	if number == 0 || int(number) > len(file.Samples) {
		return nil
	}

	return &file.Samples[number-1].Header
}

func (module *graoumfSong) effect(cell *channel.Data[period.Hertz], effect, param, key, inst byte) {
	if module.version < 0 && effect >= 0xb0 {
		return
	}

	setVolPan := func(value byte) {
		cell.What |= itfile.ChannelDataFlagVolPan
		cell.VolPan = value
	}

	value := int(effect&15)<<8 | int(param)
	var command byte
	switch effect >> 4 {
	case 2, 3:
		if effect>>4 == 3 {
			value = graoumfLinearVolume(value)
		}

		setVolPan(byte(min(value/4, 64)))
		return

	case 4:
		command, param = 'X', byte(value/16)

	case 5:
		command, param = 'V', byte((value+1)/32)

	case 6:
		command, param = 'V', byte(min(graoumfLinearVolume(value)/32, 128))

	case 7:
		command, param = 'Q', effect&15

	case 8:
		command = 'Q'
		if module.version < 0 {
			setVolPan(byte((int(param) + 3) / 4))
			param = effect & 15
		} else if !cell.What.HasVolPan() {
			setVolPan(0x80 + byte((int(effect&15)*64+7)/15))
		}

	default:
		command, param = module.command(cell, effect, param, key, inst)
	}

	if command != 0 {
		cell.What |= itfile.ChannelDataFlagCommand
		cell.Effect, cell.EffectParameter = channel.Command(command-'@'), channel.DataEffect(param)
	}
}

func graoumfLinearVolume(value int) int {
	if value == 0 {
		return 0
	}

	mantissa := math.Round(math.Exp2(float64(value&255)/256) * 32768)
	return int(mantissa) >> (15 - (value >> 8))
}

func (module *graoumfSong) command(cell *channel.Data[period.Hertz], effect, param, key, inst byte) (byte, byte) {
	const (
		microTune = '@' + 0x1e
		keyOff    = 255
	)
	nibble, slide := min(param, 15), min(param, 14)
	switch effect {
	case 0x01, 0x02, 0x03, 0x04, 0x07, 0x0b:
		return " FEGH  R   B"[effect], param

	case 0x05, 0x06:
		if !cell.What.HasVolPan() {
			cell.What |= itfile.ChannelDataFlagVolPan
			cell.VolPan = []byte{0xcb, 0xc1}[effect-5]
		}

		return "GH"[effect-5], param

	case 0x08:
		if cell.HasNote() && param != 0 {
			return microTune, 0x80 + (param&0xf0)>>1 - (param&15)<<3
		}

	case 0x09:
		return 'S', 0xd0 | nibble

	case 0x0a:
		if cell.HasNote() && param != 0 {
			return 'S', 0xc0 | nibble
		}

		cell.What |= itfile.ChannelDataFlagNote
		cell.Note = keyOff
		if param != 0 {
			return 'S', 0xd0 | nibble
		}

	case 0x0c, 0x0e:
		if param <= 2 {
			return 'S', 0x30 + (effect-0x0c)*8 + param
		}

	case 0x0d:
		return 'C', param

	case 0x0f, 0xa8:
		if effect == 0x0f && param >= 32 {
			module.bpm = int(param)
			return 'T', param
		}

		if param != 0 {
			module.speed = int(param)
			return 'A', param
		}

	case 0x10:
		return 'J', param

	case 0x11, 0x12:
		return "FE"[effect-0x11], 0xf0 | slide

	case 0x13:
		return 'Q', param

	case 0x14, 0x15, 0x18, 0x19, 0x1c, 0x1d:
		return "DLK"[(effect-0x14)/4], graoumfSlide(slide, effect&1 == 0, false)

	case 0xa0, 0xa1, 0xa6, 0xa7:
		if param != 0 {
			return 'W', graoumfSlide(byte((int(param)+31)/32), effect&1 == 0, effect >= 0xa6)
		}

	case 0xa4, 0xa5:
		return 'D', graoumfSlide(slide, effect == 0xa4, true)

	case 0xa9:
		if module.version <= graoumfFalconVersion && module.bpm > 0 {
			const falconClock = 49170 * 2.5
			period := falconClock/float64(module.bpm) + float64(int(param)*2-256)
			if period > 0 {
				return 'T', byte(min(255, max(32, math.Round(falconClock/period))))
			}
		}

	case 0xaa:
		return 'S', 0xe0 | nibble

	case 0xac, 0xad:
		return "FE"[effect-0xac], 0xe0 | nibble

	case 0xae, 0xaf:
		return 'P', graoumfSlide(slide/2, effect == 0xae, false)

	case 0xb0:
		return 'I', param

	case 0xb1:
		return 'S', 0xb0 | nibble

	case 0xb3, 0xb4, 0xb5, 0xb6:
		if param == 0 {
			return 'S', []byte{0x77, 0x7b, 0x79, 0x7b}[effect-0xb3]
		}

		return 'S', []byte{0x78, 0x7c, 0x7a, 0x7c}[effect-0xb3]

	case 0xbe, 0xbf:
		return module.autoTiming(cell, effect, param, key, inst)

	case 0xc0:
		if direction := param >> 4; direction == 1 || direction == 2 {
			return 'S', 0x9d + direction
		}

	case 0xc2:
		return 'M', min(param, 16) * 4

	case 0xc3:
		return 'M', byte(min(graoumfLinearVolume(int(param)<<4)/64, 64))

	case 0xc4, 0xc5, 0xc6, 0xc7:
		return 'N', graoumfSlide(byte((int(param)+127)/128), effect&1 == 0, false)

	case 0xc8, 0xc9:
		return 'N', graoumfSlide(slide, effect == 0xc8, true)
	}

	return 0, 0
}

func graoumfSlide(amount byte, up, fine bool) byte {
	var other byte
	if fine {
		other = 15
	}

	if up {
		return amount<<4 | other
	}

	return other<<4 | amount
}

func (module *graoumfSong) autoTiming(cell *channel.Data[period.Hertz], effect, rows, key, inst byte) (byte, byte) {
	sample := module.sample(key, inst)
	if rows == 0 || key == 0 || sample == nil || sample.C5Speed == 0 || module.bpm <= 0 || module.speed <= 0 {
		return 0, 0
	}

	length := sample.Length
	if sample.Flags.IsLoopEnabled() {
		length = sample.LoopEnd
		if module.version <= graoumfFalconVersion {
			length -= sample.LoopBegin
		} else if sample.Flags.IsLoopPingPong() {
			length *= 2
		}
	}

	if length == 0 || module.version <= graoumfFalconVersion && length < 1024 {
		return 0, 0
	}

	rate := float64(sample.C5Speed)
	if len(module.file.Instruments) > 0 {
		keyboard := module.file.Instruments[inst-1].(*itfile.IMPIInstrument).NoteSampleKeyboard
		rate *= math.Exp2(float64(int(keyboard[key].Note)-int(key)) / 12)
	}

	duration := 2.5 * float64(module.speed) * float64(rows)
	if effect == 0xbe {
		module.bpm = int(min(255, max(32, math.Round(duration*rate*0.5/float64(length)))))
		return 'T', byte(module.bpm)
	}

	ratio := float64(length) * float64(module.bpm) / (rate * duration)
	pitch := max(0, min(119, 60+12*math.Log2(ratio)))
	if !cell.HasNote() && !cell.What.HasVolPan() {
		cell.What |= itfile.ChannelDataFlagVolPan
		cell.VolPan = 0xca
	}

	cell.What |= itfile.ChannelDataFlagNote
	cell.Note = itfile.Note(pitch)
	if fraction := byte((pitch - math.Floor(pitch)) * 64); fraction != 0 {
		return '@' + 0x1e, 0x80 + fraction
	}

	return 0, 0
}
