package load

import (
	"errors"
	"io"

	"github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/fadeout"
)

const (
	ams2Magic           = "AMShdr\x1a"
	ams2Linear          = 0x40
	ams2DescriptionSize = 11
	ams2FadeMask        = 0x0fff
)

func AMS2(reader io.Reader, features []feature.Feature) (song.Data, error) {
	src, err := openAMS(reader, ams2Magic)
	if err != nil {
		return nil, err
	}

	module := amsModule{title: src.name(), channels: amsMaxChannels, velvet: true}
	version := src.u16()
	if version < 0x0200 || version > 0x0202 {
		return nil, errors.New("AMS2: expected Velvet Studio 2.00 through 2.02")
	}

	if err := module.readCounts(src); err != nil {
		return nil, err
	}

	if version == 0x0202 {
		tempo := max(src.u16(), 32<<8)
		module.bpm = byte(tempo >> 8)
		module.fraction = int(tempo&255) * song.TempoPrecision / 256
		module.speed = max(src.u8(), 1)
		src.take(3)
		module.linear = src.u16()&ams2Linear != 0
	} else {
		module.bpm, module.speed = max(src.u8(), 32), max(src.u8(), 1)
		module.linear = src.u8()&ams2Linear != 0
	}

	remaining := amsMaxSamples
	for number := range module.instruments {
		inst := &module.instruments[number]
		if err := inst.readVelvet(src, version, remaining); err != nil {
			return nil, err
		}

		remaining -= len(inst.samples)
	}

	for range 1 + amsMaxChannels {
		src.name()
	}

	packed := src.u32()
	src.take(ams2DescriptionSize - 4)
	if packed != 0 {
		if packed < ams2DescriptionSize {
			return nil, errors.New("AMS2: invalid description size")
		}

		src.take(int(packed - ams2DescriptionSize))
	}

	return module.load(src, features)
}

func (inst *amsInstrument) readVelvet(src *amsReader, version uint16, remaining int) error {
	inst.name = src.name()
	count := int(src.u8())
	if count == 0 {
		return src.err
	}

	if count > remaining {
		return errors.New("AMS2: too many samples")
	}

	keys := inst.keyboard[:]
	if version == 0x0200 {
		keys = keys[12:108]
	}

	copy(keys, src.take(len(keys)))
	for _, slot := range keys {
		if int(slot) >= count {
			return errors.New("AMS2: note outside sample bank")
		}
	}

	var curves [3]amsEnvelope
	for index := range curves {
		if err := curves[index].read(src); err != nil {
			return err
		}
	}

	inst.shadow = src.u8()
	fade, flags := src.u16(), src.u16()
	depth := 1 << ((fade >> 12) & 3)
	inst.voice.FadeOut = fadeout.Settings{Mode: fadeout.ModeAlwaysActive, Amount: volume.Volume(fade&ams2FadeMask) / 32768}
	inst.voice.VolEnvFinishFadesOut = true
	inst.voice.VolEnv = amsCurve(curves[0], flags, 0, func(value byte) itVolume.Volume {
		return itVolume.Volume(min(64, (int(value)*64+64)/127))
	})
	inst.voice.PanEnv = amsCurve(curves[1], flags, 1, func(value byte) panning.Panning {
		return panning.FromPan64(byte((int(value)*64 + 128) / 255))
	})
	inst.voice.PitchFiltEnv = amsCurve(curves[2], flags, 2, func(value byte) int8 {
		return int8((int(value) - 128) * depth >> 8)
	})

	inst.samples = make([]amsSample, count)
	for slot := range inst.samples {
		inst.samples[slot] = readAMSSample(src, true)
	}

	return src.err
}
