package load

import (
	"encoding/binary"
	"errors"
	"io"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/common"
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	symMODMaxOrders = 256
	symMODMaxRows   = 256
	symMODMaxCells  = 1 << 20
)

func SymMOD(reader io.Reader, features []feature.Feature) (song.Data, error) {
	module, err := readSymMOD(reader)
	if err != nil {
		return nil, err
	}

	bank, err := module.sampleBank()
	if err != nil {
		return nil, err
	}

	channels := min(module.channels, channel.MaxTotalChannels)
	var file itfile.File
	file.Head.Flags = itfile.IMPMFlagStereo | itfile.IMPMFlagUseInstruments | itfile.IMPMFlagEFGLinking
	file.Head.TrackerVersion = 0x0214
	file.Head.InitialSpeed, file.Head.InitialTempo, file.Head.GlobalVolume = 4, 125, 128
	file.Head.MixingVolume = itfile.FineVolume(min(max(512/channels, 16), 128))
	for lane := range channels {
		file.Head.ChannelVol[lane], file.Head.ChannelPan[lane] = 64, itfile.PanValue(lane%2)*64
	}

	props := common.OpenMPTProperties{Channels: uint16(channels)}
	linear := common.ResolveLinearSlides(true, features)
	loaded, err := convertItFileToTypedSong[period.Hertz](&file, features, linear, nil, itExtensions{properties: props})
	if err != nil {
		return nil, err
	}

	loaded.InitialBPM = module.bpm
	if err := module.sequence(loaded, bank); err != nil {
		return nil, err
	}

	if err := module.installSamples(loaded, features, bank); err != nil {
		return nil, err
	}

	return loaded, nil
}

func (module *symMODModule) sequence(loaded *layout.Song[period.Hertz], bank []symMODSample) error {
	word := binary.BigEndian.Uint16
	states := make([]symMODChannel, len(loaded.ChannelSettings))
	for lane := range states {
		states[lane].level, states[lane].gain = 64, 100
	}

	remaining := symMODMaxCells
	positionCount := len(module.positions) / symMODPositionSize
	for sequences := module.orders; len(sequences) != 0; sequences = sequences[symMODSequenceSize:] {
		info := int16(word(sequences[6:]))
		if info == -1 {
			break
		}

		if info == 1 {
			continue
		}

		first, count := int(word(sequences)), int(word(sequences[2:]))
		if count == 0 {
			continue
		}

		if first+count > positionCount {
			return errors.New("SymMOD: sequence outside position list")
		}

		if len(loaded.OrderList) != 0 {
			loaded.OrderList = append(loaded.OrderList, index.NextPattern)
		}

		for number := range count {
			pos := module.positions[(first+number)*symMODPositionSize:]
			repeats := max(1, int(word(pos[4:])))
			pattern, start, length := int(word(pos[8:])), int(word(pos[10:])), int(word(pos[12:]))
			speed := word(pos[14:])
			transpose := int(int16(word(sequences[8:]))) + int(int16(word(pos[16:])))
			row := pattern*module.trackRows + start
			stride := module.channels * symMODEventSize
			if start >= module.trackRows || length == 0 || row+length > len(module.events)/stride || speed > 255 {
				return errors.New("SymMOD: invalid position")
			}

			parts := (length + symMODMaxRows - 1) / symMODMaxRows
			if len(loaded.Patterns)+parts > int(index.NextPattern) || len(loaded.OrderList)+parts*repeats > symMODMaxOrders || length*len(states) > remaining {
				return errors.New("SymMOD: position expansion limit exceeded")
			}

			remaining -= length * len(states)
			if speed == 0 {
				speed = 4
			}

			if len(loaded.OrderList) == 0 {
				loaded.InitialTempo = int(speed)
			}

			position, err := module.position(module.events[row*stride:(row+length)*stride], states, bank, byte(speed), transpose)
			if err != nil {
				return err
			}

			base := len(loaded.Patterns)
			for len(position) > 0 {
				size := min(len(position), symMODMaxRows)
				loaded.Patterns = append(loaded.Patterns, position[:size:size])
				position = position[size:]
			}

			for range repeats {
				for part := range parts {
					loaded.OrderList = append(loaded.OrderList, index.Pattern(base+part))
				}
			}
		}
	}

	if len(loaded.Patterns) == 0 {
		return errors.New("SymMOD: no playable positions")
	}

	return nil
}

func (module *symMODModule) position(events []byte, states []symMODChannel, bank []symMODSample, speed byte, transpose int) (song.Pattern, error) {
	stride := module.channels * symMODEventSize
	pattern := make(song.Pattern, len(events)/stride)
	for line := range pattern {
		row := make(layout.Row[period.Hertz], len(states))
		var starts map[int]int
		var sync, stereo, setSpeed bool
		for lane := range row {
			event := events[line*stride+lane*symMODEventSize:]
			global := event[0] == 9 || event[0] == 0 && (event[2] == 249 || event[2] == 250)
			empty := event[0] == 0 && event[1] == 255 && event[2] == 0 && event[3] == 0
			if sync || stereo && empty {
				row[lane] = row[lane-1]
				states[lane] = states[lane-1]
				if stereo {
					if row[lane].HasInstrument() {
						row[lane].Instrument++
					}

					states[lane].instrument++
				}

				if offset, ok := starts[lane-1]; ok {
					starts[lane] = offset
				}

				sync, stereo = false, false
				if !global {
					continue
				}
			}

			sync, stereo = false, false
			cell, offset, err := states[lane].convert(module, event, bank, transpose, &speed)
			if err != nil {
				return nil, err
			}

			if global {
				setSpeed = true
				mdlEffect{'A', speed}.write(&row[lane])
			} else {
				row[lane] = cell
			}

			if offset >= 0 {
				if starts == nil {
					starts = make(map[int]int)
				}

				starts[lane] = offset
			}

			if number := states[lane].instrument; lane%2 == 0 && number != 0 {
				fields := module.instrument(int(number) - 1)
				sync = fields[142]&4 != 0
				stereo = fields[132] == symMODStereoL && int(number) < min(len(bank), 255) && (sync || event[0] == 0 && cell.HasNote())
			}
		}

		var extraSpeed byte
		if line == 0 && !setSpeed {
			extraSpeed = speed
			for lane := range row {
				if !row[lane].What.HasCommand() {
					mdlEffect{'A', speed}.write(&row[lane])
					extraSpeed = 0
					break
				}
			}
		}

		if starts != nil || extraSpeed != 0 {
			pattern[line] = &sampleStartRow{Row: row, starts: starts, speed: extraSpeed}
		} else {
			pattern[line] = row
		}
	}

	return pattern, nil
}
