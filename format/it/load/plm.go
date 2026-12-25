package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/format/it/panning"
	"github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
	"golang.org/x/text/encoding/charmap"
)

const (
	plmHeaderSize = 96
	plmSampleSize = 71
	plmFileLimit  = 128 << 20
)

func PLM(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [plmHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	channels := int(header[54])
	if string(header[:4]) != "PLM\x1a" || header[4] < plmHeaderSize || header[5] != 0x10 || channels < 1 || channels > 32 {
		return nil, errors.New("PLM: invalid header")
	}

	data, err := io.ReadAll(io.LimitReader(io.MultiReader(bytes.NewReader(header[:]), reader), plmFileLimit+1))
	if err != nil {
		return nil, err
	}

	if len(data) > plmFileLimit {
		return nil, errors.New("PLM: file too large")
	}

	start := int(header[4])
	patterns := start + 4*int(binary.LittleEndian.Uint16(header[94:]))
	samples := patterns + 4*int(header[93])
	end := samples + 4*int(header[92])
	if end > len(data) {
		return nil, io.ErrUnexpectedEOF
	}

	for offset := patterns; offset < end; offset += 4 {
		if pointer := binary.LittleEndian.Uint32(data[offset:]); pointer != 0 && pointer < uint32(end) {
			return nil, errors.New("PLM: pointer inside directory")
		}
	}

	var lengths [256]int
	for slot := range int(header[92]) {
		pointer := binary.LittleEndian.Uint32(data[samples+4*slot:])
		if pointer == 0 {
			continue
		}

		if pointer > uint32(len(data)) || len(data)-int(pointer) < plmSampleSize {
			return nil, io.ErrUnexpectedEOF
		}

		fields := data[pointer:]
		lengths[slot+1] = int(binary.LittleEndian.Uint32(fields[67:]) >> (fields[52] & 1))
	}

	timeline, err := plmTimeline(data, data[start:patterns], data[patterns:samples], channels, &lengths)
	if err != nil {
		return nil, err
	}

	var file itfile.File
	file.OrderList = make([]byte, len(timeline))
	for number := range timeline {
		file.OrderList[number] = byte(number)
	}

	file.Head.OrderCount = uint16(len(timeline))
	file.Head.Flags = itfile.IMPMFlagOldEffects
	file.Head.InitialSpeed, file.Head.InitialTempo, file.Head.GlobalVolume = max(header[59], 1), max(header[58], 4), 128
	loaded, err := newMDLDBMSong(&file, channels+1, features)
	if err != nil {
		return nil, err
	}

	loaded.Name = plmName(header[6:54])
	loaded.Patterns = timeline
	if header[57] != 0 {
		loaded.MixingVolume = volume.FineVolume(min(header[57], 128))
	}

	for lane := range channels {
		loaded.ChannelSettings[lane].InitialPanning = panning.Panning(min(header[60+lane], 15)) * 17
	}

	remaining := uint64(plmFileLimit)
	for slot := range int(header[92]) {
		pointer := binary.LittleEndian.Uint32(data[samples+4*slot:])
		if pointer == 0 {
			loaded.InstrumentNoteMap[byte(slot+1)] = layout.SemitoneSamples{}
			continue
		}

		if err := plmSample(loaded, features, &remaining, byte(slot+1), data[pointer:]); err != nil {
			return nil, err
		}
	}

	return loaded, nil
}

func plmName(raw []byte) string {
	field, _, _ := bytes.Cut(raw, []byte{0})
	name, _ := charmap.CodePage437.NewDecoder().Bytes(field)
	return strings.TrimRight(string(name), " ")
}

func plmSample(loaded *layout.Song[period.Hertz], features []feature.Feature, remaining *uint64, number byte, data []byte) error {
	if len(data) < plmSampleSize || string(data[:4]) != "PLS\x1a" || data[4] < plmSampleSize || int(data[4]) > len(data) {
		return errors.New("PLM: invalid sample header")
	}

	length := binary.LittleEndian.Uint32(data[67:])
	pcm := data[data[4]:]
	if length > uint32(len(pcm)) {
		return io.ErrUnexpectedEOF
	}

	sample := itfile.FullSample{Data: pcm[:length:length]}
	header := &sample.Header
	header.Volume, header.GlobalVolume = 64, itfile.Volume(min(data[51], 64))
	header.C5Speed = uint32(binary.LittleEndian.Uint16(data[53:]))
	header.Flags = itfile.SampleFlagSampleExists
	width := uint32(1)
	if data[52]&1 != 0 {
		width = 2
		header.Flags |= itfile.SampleFlag16Bit
	}

	if length%width != 0 || length != 0 && header.C5Speed == 0 {
		return errors.New("PLM: invalid sample dimensions")
	}

	header.Length = length / width
	start := binary.LittleEndian.Uint32(data[59:]) / width
	end := min(binary.LittleEndian.Uint32(data[63:])/width, header.Length)
	if start < end {
		header.LoopBegin, header.LoopEnd = start, end
		header.Flags |= itfile.SampleFlagUseLoop
		if data[52]&2 != 0 {
			header.Flags |= itfile.SampleFlagPingPongLoop
		}
	}

	var voice amsPCM
	if data[50] <= 15 {
		voice.Panning.Set(panning.Panning(data[50]) * 17)
	}

	return addMDLDBMSample(loaded, features, remaining, number, number, &sample, voice, 0, 119, plmName(data[6:38]))
}
