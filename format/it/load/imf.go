package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/common"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/format/it/panning"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
	"golang.org/x/text/encoding/charmap"
)

const (
	imfMuted    = 1
	imfDisabled = 2
	imfMT2Limit = 128 << 20
)

type imfHeader struct {
	Title       [32]byte
	Orders      uint16
	Patterns    uint16
	Instruments uint16
	Flags       uint16
	_           [8]byte
	Speed       byte
	BPM         byte
	Master      byte
	Amp         byte
	_           [8]byte
	Magic       [4]byte
	Channels    [32]struct {
		_      [14]byte
		Pan    byte
		Status byte
	}
	OrderList [256]byte
}

func (header *imfHeader) read(reader io.Reader) (int, error) {
	if err := binary.Read(reader, binary.LittleEndian, header); err != nil {
		return 0, err
	}

	if string(header.Magic[:]) != "IM10" || header.Speed == 0 || header.BPM < 32 || header.Master > 64 || header.Amp < 4 || header.Amp > 127 {
		return 0, errors.New("IMF: invalid song header")
	}

	if header.Orders == 0 || header.Orders > 256 || header.Patterns == 0 || int(header.Patterns) > int(index.NextPattern) || header.Instruments > 255 {
		return 0, errors.New("IMF: invalid module dimensions")
	}

	var channels int
	for lane, setup := range header.Channels {
		switch setup.Status {
		case 0, imfMuted:
			channels = lane + 1
		case imfDisabled:
		default:
			return 0, errors.New("IMF: invalid channel status")
		}
	}

	if channels == 0 {
		return 0, errors.New("IMF: no active channels")
	}

	for position, number := range header.OrderList[:header.Orders] {
		if number == 0xff {
			header.OrderList[position] = byte(index.NextPattern)
		} else if uint16(number) >= header.Patterns {
			return 0, errors.New("IMF: missing order pattern")
		}
	}

	return channels, nil
}

func readIMFMT2Body(reader io.Reader) (*amsReader, error) {
	data, err := io.ReadAll(io.LimitReader(reader, imfMT2Limit+1))
	if err != nil {
		return nil, err
	}

	if len(data) > imfMT2Limit {
		return nil, errors.New("module size limit exceeded")
	}

	return &amsReader{data: data}, nil
}

func newIMFMT2Song(file *itfile.File, channels int, linear bool, features []feature.Feature) (*layout.Song[period.Hertz], error) {
	file.Head.Flags |= itfile.IMPMFlagStereo | itfile.IMPMFlagUseInstruments
	file.Head.TrackerVersion = 0x0214
	file.Head.OrderCount = uint16(len(file.OrderList))
	for lane := range min(channels, len(file.Head.ChannelVol)) {
		file.Head.ChannelVol[lane], file.Head.ChannelPan[lane] = 64, 32
	}

	props := common.OpenMPTProperties{Channels: uint16(channels)}
	return convertItFileToTypedSong[period.Hertz](file, features, common.ResolveLinearSlides(linear, features), nil, itExtensions{properties: props})
}

func imfName(field []byte) string {
	name, _, _ := bytes.Cut(field, []byte{0})
	decoded, _ := charmap.CodePage437.NewDecoder().Bytes(name)
	return string(decoded)
}

func IMF(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header imfHeader
	channels, err := header.read(reader)
	if err != nil {
		return nil, err
	}

	src, err := readIMFMT2Body(reader)
	if err != nil {
		return nil, err
	}

	var file itfile.File
	file.OrderList = header.OrderList[:header.Orders]
	file.Head.PitchWheelDepth = 1
	file.Head.InitialSpeed, file.Head.InitialTempo = header.Speed, header.BPM
	file.Head.GlobalVolume, file.Head.MixingVolume = itfile.FineVolume(header.Master*2), itfile.FineVolume(header.Amp)
	loaded, err := newIMFMT2Song(&file, channels, header.Flags&1 != 0, features)
	if err != nil {
		return nil, err
	}

	loaded.Name = imfName(header.Title[:])
	fixMute := channels == 16 && header.Channels[0].Status == 0
	for _, setup := range header.Channels[1:channels] {
		fixMute = fixMute && setup.Status == imfMuted
	}

	for lane := range loaded.ChannelSettings {
		setup := header.Channels[lane]
		setting := &loaded.ChannelSettings[lane]
		setting.Muted = setup.Status != 0 && !fixMute
		setting.Enabled = setup.Status != imfDisabled
		setting.InitialPanning = panning.Panning(int(setup.Pan) * 256 / 255)
	}

	budget := imfMT2MaxCells
	loaded.Patterns = make([]song.Pattern, header.Patterns)
	for number := range loaded.Patterns {
		loaded.Patterns[number], err = header.pattern(src, channels, &budget)
		if err != nil {
			return nil, fmt.Errorf("IMF pattern %d: %w",
				number,
				err)
		}
	}

	if err := loadIMFInstruments(src, loaded, int(header.Instruments), features); err != nil {
		return nil, err
	}

	return loaded, nil
}
