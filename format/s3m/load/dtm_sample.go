package load

import (
	"encoding/binary"
	"io"
	"math"

	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/voice/loop"
	"github.com/gotracker/playback/voice/pcm"
)

func (module *dtmModule) bank(data *layout.Song, forced uint32, features []feature.Feature) error {
	const sampleSize = 50
	input := module.instruments
	if input == nil {
		return nil
	}

	if len(input) < 2 {
		return io.ErrUnexpectedEOF
	}

	word, long := binary.BigEndian.Uint16, binary.BigEndian.Uint32
	count, indexed := int(word(input)&0x7fff), word(input)&0x8000 != 0
	input = input[2:]
	if count > len(module.samples) {
		return errInvalidModule
	}

	var headers [255][]byte
	slots := count
	for number := range count {
		slot := number
		if indexed {
			if len(input) < 2 {
				return io.ErrUnexpectedEOF
			}

			slot, input = int(word(input)), input[2:]
		}

		if slot >= len(headers) || headers[slot] != nil || len(input) < sampleSize {
			return errInvalidModule
		}

		headers[slot], input = input[:sampleSize], input[sampleSize:]
		slots = max(slots, slot+1)
	}

	data.Instruments = make([]*instrument.Instrument[period.Amiga, volume.FineVolume, volume.Volume, panning.Panning], slots)
	for slot, info := range headers[:slots] {
		if info == nil {
			continue
		}

		channels, width := 1, 1
		format := pcm.SampleDataFormat8BitSigned
		if info[40]&1 != 0 {
			channels = 2
		}

		if info[41] > 8 {
			width, format = 2, pcm.SampleDataFormat16BitBESigned
		}

		stride := uint32(channels * width)
		size := long(info[4:])
		if size > uint32(len(module.samples[slot])) || size%stride != 0 {
			return errInvalidModule
		}

		sample, err := instrument.NewSample(module.samples[slot][:size], int(size/stride), channels, format, features)
		if err != nil {
			return err
		}

		voice := &instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning]{Sample: sample, Loop: &loop.Disabled{}, SustainLoop: &loop.Disabled{}}
		start := min(long(info[10:]), size)
		end := start + min(long(info[14:]), size-start)
		if end/stride > start/stride+1 {
			voice.SustainLoop = loop.NewLoop(loop.ModeNormal, loop.Settings{Begin: int(start / stride), End: int(end / stride)})
		}

		rate := long(info[46:])
		if module.format == dtmPT && forced > 0 {
			rate = forced
		}

		if rate == 0 {
			rate = 8363
		}

		fine := int(int8(info[8]<<4) >> 4)
		if transpose := int(word(info[42:])); module.format == dtm206 && transpose > 0 {
			fine += (48 - transpose) * 8
		}

		tuned := math.Round(float64(rate) * math.Exp2(float64(fine)/96))
		if tuned < 1 || tuned > math.MaxUint32 {
			return errInvalidModule
		}

		inst := &instrument.Instrument[period.Amiga, volume.FineVolume, volume.Volume, panning.Panning]{Inst: voice, SampleRate: frequency.Frequency(tuned)}
		inst.Static.ID = channel.InstID(slot + 1)
		inst.Static.Name, inst.Static.Volume = dsmText(info[18:40]), volume.Volume(min(info[9], 64))
		data.Instruments[slot] = inst
	}

	return nil
}
