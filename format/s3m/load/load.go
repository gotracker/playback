package load

import (
	"io"

	modfile "github.com/gotracker/goaudiofile/music/tracked/mod"
	"github.com/gotracker/playback/format/common"
	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/load/modconv"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/loop"
)

func readMOD(r io.Reader, features []feature.Feature) (song.Data, error) {
	source, err := modconv.ReadSource(r)
	if err != nil {
		return nil, err
	}

	return convertMOD(source, features)
}

func Soundtracker(reader io.Reader, features []feature.Feature) (song.Data, error) {
	source, bpm, err := modconv.ReadSoundtracker(reader)
	if err != nil {
		return nil, err
	}

	data, err := convertMOD(source, features)
	if err != nil {
		return nil, err
	}

	data.InitialBPM = bpm
	data.Amiga = true
	data.Instruments = data.Instruments[:15]
	return data, nil
}

func FixedLayoutMOD(reader io.Reader, features []feature.Feature) (*layout.Song, error) {
	source, err := modconv.ReadFixedLayout(reader)
	if err != nil {
		return nil, err
	}

	return convertMOD(source, features)
}

func convertMOD(source *modfile.File, features []feature.Feature) (*layout.Song, error) {
	f, restart, options, err := modconv.Convert(source)
	if err != nil {
		return nil, err
	}

	data, err := convertS3MFileToSong(f, func(patNum int) uint8 {
		return 64
	}, features, true)
	if err != nil {
		return nil, err
	}

	count := len(source.Patterns[0][0])
	if options.WidePatterns != nil {
		data.Patterns = options.WidePatterns
	}

	for ch := len(data.ChannelSettings); ch < count; ch++ {
		data.ChannelSettings = append(data.ChannelSettings, data.ChannelSettings[ch%8])
	}

	data.NumChannels = count
	data.ChannelSettings = data.ChannelSettings[:count]
	data.ChannelOrders = make([]index.Channel, count)
	for ch := range data.ChannelOrders {
		data.ChannelOrders[ch] = index.Channel(ch)
	}

	for pat := range source.Patterns {
		for rowNum, cells := range source.Patterns[pat] {
			row := data.Patterns[pat][rowNum].(layout.Row)
			for ch, cell := range cells[:min(len(cells), data.NumChannels)] {
				if raw := cell.Period(); raw != 0 && raw != 0xfff && ch < len(row) {
					row[ch].MODPeriod = uint16(raw)
				}

				effect := uint16(cell.Effect())<<8 | uint16(cell.EffectParameter())
				if effect == 0 {
					continue
				}

				for len(row) <= ch {
					row = append(row, channel.Data{})
				}

				row[ch].MODEffect = effect
			}

			data.Patterns[pat][rowNum] = row
		}
	}

	data.RestartOrder = index.Order(restart)
	data.Amiga = options.Amiga
	if options.InvertLoop {
		data.MODLoops = make([][]byte, len(f.Instruments))
		for slot, sample := range f.Instruments {
			data.MODLoops[slot] = sample.Sample
		}
	}

	for idx := range data.ChannelSettings {
		data.ChannelSettings[idx].Memory.Shared.ProTracker = options.ProTracker
	}

	if options.OneShot {
		for _, inst := range data.Instruments {
			if inst == nil {
				continue
			}

			pcm, ok := inst.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
			if !ok || pcm.Sample == nil {
				continue
			}

			if active, ok := pcm.SustainLoop.(*loop.Normal); ok && active.Begin == 0 && active.End < pcm.Sample.Length() {
				pcm.SustainLoop = &loop.Legacy{Settings: active.Settings}
			}
		}
	}

	return data, nil
}

// MOD loads a MOD file and upgrades it into an S3M file internally
func MOD(r io.Reader, features []feature.Feature) (song.Data, error) {
	return common.Load(r, readMOD, features)
}

// S3M loads an S3M file into a new Playback object
func S3M(r io.Reader, features []feature.Feature) (song.Data, error) {
	return common.Load(r, readS3M, features)
}
