package load

import (
	"errors"
	"fmt"
	"io"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/common"
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	amsMagic       = "Extreme"
	amsMaxChannels = 32
	amsMaxOrders   = 256
	amsMaxSamples  = 4096
	amsPCMLimit    = 128 << 20
)

type amsModule struct {
	title       string
	channels    int
	patterns    int
	orders      int
	speed, bpm  byte
	fraction    int
	velvet      bool
	linear      bool
	instruments []amsInstrument
}

func AMS(reader io.Reader, features []feature.Feature) (song.Data, error) {
	src, err := openAMS(reader, amsMagic)
	if err != nil {
		return nil, err
	}

	if src.u16()>>8 != 1 {
		return nil, errors.New("AMS: expected Extreme's Tracker 1.x")
	}

	module := amsModule{channels: int(src.u8()&amsChannelMask) + 1, speed: 6, bpm: 125}
	if err := module.readCounts(src); err != nil {
		return nil, err
	}

	src.u8()
	src.take(int(src.u16()))
	for index := range module.instruments {
		module.instruments[index].samples = []amsSample{readAMSSample(src, false)}
	}

	module.title = src.name()
	for index := range module.instruments {
		module.instruments[index].samples[0].name = src.name()
	}

	for range module.channels + module.patterns {
		src.name()
	}

	src.take(int(src.u16()))
	return module.load(src, features)
}

func (module *amsModule) readCounts(src *amsReader) error {
	instruments := int(src.u8())
	module.patterns, module.orders = int(src.u16()), int(src.u16())
	if src.err != nil {
		return src.err
	}

	if module.patterns == 0 || module.patterns > int(index.NextPattern) || module.orders == 0 || module.orders > amsMaxOrders {
		return errors.New("AMS: invalid or unsupported pattern/order count")
	}

	module.instruments = make([]amsInstrument, instruments)
	return nil
}

func (module *amsModule) load(src *amsReader, features []feature.Feature) (song.Data, error) {
	if src.err != nil {
		return nil, src.err
	}

	var file itfile.File
	head := &file.Head
	head.TrackerVersion = 0x0200
	head.Flags = itfile.IMPMFlagStereo | itfile.IMPMFlagOldEffects | itfile.IMPMFlagEFGLinking
	if module.velvet {
		head.Flags |= itfile.IMPMFlagUseInstruments
	}

	head.GlobalVolume, head.MixingVolume = itfile.FineVolume(itfile.DefaultFineVolume), 64
	head.InitialSpeed, head.InitialTempo = module.speed, module.bpm
	for lane := range module.channels {
		head.ChannelVol[lane] = itfile.DefaultVolume
		head.ChannelPan[lane] = [4]itfile.PanValue{16, 48, 48, 16}[lane%4]
	}

	linear := common.ResolveLinearSlides(module.linear, features)
	props := common.OpenMPTProperties{Channels: uint16(module.channels)}
	data, err := convertItFileToTypedSong[period.Hertz](&file, features, linear, nil, itExtensions{properties: props})
	if err != nil {
		return nil, err
	}

	data.Name = module.title
	data.Timing.Fraction = module.fraction
	data.OrderList = make([]index.Pattern, module.orders)
	for position := range data.OrderList {
		pattern := src.u16()
		switch pattern {
		case 0xffff, 0xff:
			data.OrderList[position] = index.InvalidPattern
		case 0xfffe, 0xfe:
			data.OrderList[position] = index.NextPattern
		default:
			if int(pattern) >= module.patterns {
				return nil, fmt.Errorf("AMS: invalid order pattern %d", pattern)
			}

			data.OrderList[position] = index.Pattern(pattern)
		}
	}

	data.Patterns = make([]song.Pattern, module.patterns)
	for number := range data.Patterns {
		block := src.take(int(src.u32()))
		if src.err != nil {
			return nil, src.err
		}

		pattern, err := readAMSPattern(block, module.channels, module.velvet)
		if err != nil {
			return nil, fmt.Errorf("AMS: pattern %d: %w",
				number,
				err)
		}

		data.Patterns[number] = pattern
	}

	if err := module.loadSamples(src, data, features); err != nil {
		return nil, err
	}

	return data, nil
}

func (module *amsModule) loadSamples(src *amsReader, data *layout.Song[period.Hertz], features []feature.Feature) error {
	remaining := uint64(amsPCMLimit)
	for _, inst := range module.instruments {
		if inst.shadow != 0 {
			continue
		}

		for slot := range inst.samples {
			if err := inst.samples[slot].readPCM(src, &remaining); err != nil {
				return err
			}
		}
	}

	for number := range module.instruments {
		inst := &module.instruments[number]
		source := inst
		for depth := 0; source.shadow != 0; depth++ {
			if depth >= len(module.instruments) || int(source.shadow) > len(module.instruments) {
				return errors.New("AMS2: invalid shadow instrument")
			}

			source = &module.instruments[source.shadow-1]
		}

		id := channel.SampleID{InstID: uint8(number + 1)}
		if !module.velvet {
			id.SampID = uint8(number)
		} else if len(inst.samples) > 0 {
			var mapping layout.SemitoneSamples
			for key, slot := range inst.keyboard {
				mapping[key] = layout.NewSemitoneSample(len(data.Instruments)+int(slot), note.Semitone(key))
			}

			data.InstrumentNoteMap[id.InstID] = mapping
		}

		if err := inst.install(data, id, source.samples, &remaining, features); err != nil {
			return err
		}
	}

	return nil
}
