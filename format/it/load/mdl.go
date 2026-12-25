package load

import (
	"encoding/binary"
	"errors"
	"io"
	"strings"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/common"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/format/it/panning"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

func MDL(reader io.Reader, features []feature.Feature) (song.Data, error) {
	version, chunks, err := readMDLDBMChunks(reader, mdlMagic)
	if err != nil {
		return nil, err
	}

	const infoSize = 91
	info := chunks["IN"]
	if len(info) < infoSize {
		return nil, errors.New("MDL: missing song information")
	}

	count := int(binary.LittleEndian.Uint16(info[52:]))
	if count == 0 || count > 256 || count > len(info)-infoSize {
		return nil, errors.New("MDL: invalid order list")
	}

	setup := info[59:infoSize]
	patterns, channels, err := readMDLPatterns(version, chunks["PA"], chunks["TR"], setup)
	if err != nil {
		return nil, err
	}

	var file itfile.File
	file.OrderList = info[infoSize : infoSize+count]
	for _, number := range file.OrderList {
		if int(number) >= len(patterns) && index.Pattern(number) < index.NextPattern {
			return nil, errors.New("MDL: missing order pattern")
		}
	}

	file.Head.OrderCount = uint16(count)
	file.Head.InitialSpeed, file.Head.InitialTempo = max(info[57], 1), max(info[58], 4)
	file.Head.GlobalVolume = itfile.FineVolume((int(info[56]) + 2) / 2)
	if len(chunks["II"]) != 0 && chunks["II"][0] != 0 {
		file.Head.Flags |= itfile.IMPMFlagUseInstruments
	}

	loaded, err := newMDLDBMSong(&file, channels, features)
	if err != nil {
		return nil, err
	}

	loaded.Name = strings.TrimRight(galaxyName(info[:32]), " ")
	loaded.Patterns = patterns
	if restart := int(binary.LittleEndian.Uint16(info[54:])); restart < count {
		loaded.RestartOrder = index.Order(restart)
	}

	for lane := range loaded.ChannelSettings {
		setting := &loaded.ChannelSettings[lane]
		setting.Muted = setup[lane]&0x80 != 0
		setting.InitialPanning = panning.Panning(setup[lane]&127) * 2
		if setting.InitialPanning == 254 {
			setting.InitialPanning = 256
		}
	}

	remaining := uint64(mdlDBMSizeLimit)
	samples, err := readMDLSamples(version, chunks["IS"], chunks["SA"], &remaining)
	if err != nil {
		return nil, err
	}

	if err := loadMDLInstruments(loaded, features, &remaining, samples, chunks); err != nil {
		return nil, err
	}

	return loaded, nil
}

func newMDLDBMSong(file *itfile.File, channels int, features []feature.Feature) (*layout.Song[period.Hertz], error) {
	file.Head.Flags |= itfile.IMPMFlagStereo | itfile.IMPMFlagEFGLinking
	file.Head.TrackerVersion, file.Head.MixingVolume = 0x0214, 64
	for lane := range channels {
		file.Head.ChannelVol[lane], file.Head.ChannelPan[lane] = 64, 32
	}

	linear := common.ResolveLinearSlides(false, features)
	props := common.OpenMPTProperties{Channels: uint16(channels)}
	return convertItFileToTypedSong[period.Hertz](file, features, linear, nil, itExtensions{properties: props})
}
