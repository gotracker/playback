package load

import (
	"bytes"
	"encoding/binary"
	"io"

	modfile "github.com/gotracker/goaudiofile/music/tracked/mod"
	"github.com/gotracker/playback/format/s3m/load/modconv"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/instrument"
	mixVolume "github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/loop"
)

const (
	pt36MaxBytes   = 8 << 20
	pt36HeaderSize = 12
	pt36ChunkSize  = 8
	pt36InfoSize   = 64
	pt36CIAFlag    = 0x100
)

func pt36Module(payload, tail []byte) (*modfile.File, int, error) {
	if len(payload) < packedMODHeaderSize || payload[packedMODOrders] == 0 {
		return nil, 0, errInvalidModule
	}

	switch string(payload[packedMODMagic:packedMODHeaderSize]) {
	case "PATT", "M.K.", "M!K!":
	default:
		return nil, 0, errInvalidModule
	}

	source, err := modconv.ReadFixedLayout(bytes.NewReader(payload))
	if err != io.ErrUnexpectedEOF || len(tail) == 0 {
		return source, 0, err
	}

	const sampleOverflow = 1 << 16
	var missing int
	for slot := range 31 {
		if payload[20+slot*30+22]&0x80 != 0 {
			missing += sampleOverflow
		}
	}

	if missing != len(tail) {
		return nil, 0, err
	}

	source, err = modconv.ReadFixedLayout(io.MultiReader(bytes.NewReader(payload), bytes.NewReader(tail)))
	return source, missing, err
}

func pt36Chunks(reader io.Reader) (*modfile.File, []byte, error) {
	var header [pt36HeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, nil, err
	}

	size := binary.BigEndian.Uint32(header[4:])
	if string(header[:4]) != "FORM" || string(header[8:]) != "MODL" || size < 4 || size > pt36MaxBytes {
		return nil, nil, errInvalidModule
	}

	input, err := io.ReadAll(io.LimitReader(reader, pt36MaxBytes-pt36HeaderSize+1))
	if err != nil {
		return nil, nil, err
	}

	fileSize := len(input) + pt36HeaderSize
	if fileSize > pt36MaxBytes {
		return nil, nil, errInvalidModule
	}

	var source *modfile.File
	var info []byte
	var repaired int
	overhead := uint32(pt36ChunkSize + 4)
	for len(input) != 0 {
		if len(input) < pt36ChunkSize {
			return nil, nil, io.ErrUnexpectedEOF
		}

		tag := string(input[:4])
		span := binary.BigEndian.Uint32(input[4:])
		input = input[pt36ChunkSize:]
		if span < overhead || span-overhead > uint32(len(input)) {
			return nil, nil, errInvalidModule
		}

		length := int(span - overhead)
		chunk := input[:length:length]
		input = input[length:]
		overhead = pt36ChunkSize
		switch tag {
		case "INFO":
			if len(chunk) < pt36InfoSize {
				return nil, nil, errInvalidModule
			}

			info = chunk[:pt36InfoSize]

		case "PTDT":
			if source != nil {
				return nil, nil, errInvalidModule
			}

			source, repaired, err = pt36Module(chunk, input)
			if err != nil {
				return nil, nil, err
			}

			input = input[repaired:]
		}
	}

	if source == nil {
		return nil, nil, errInvalidModule
	}

	switch int(size) {
	case fileSize - 8, fileSize, fileSize - repaired - 8, fileSize - repaired:
		return source, info, nil
	default:
		return nil, nil, errInvalidModule
	}
}

func PT36(reader io.Reader, features []feature.Feature) (song.Data, error) {
	source, info, err := pt36Chunks(reader)
	if err != nil {
		return nil, err
	}

	for slot := range source.Head.Instrument {
		if sample := &source.Head.Instrument[slot]; sample.LoopEnd == 0 {
			sample.LoopEnd = packedMODWords(1)
		}
	}

	vblank := info != nil && binary.BigEndian.Uint16(info[42:])&pt36CIAFlag == 0
	data, err := convertFixedPanMOD(source, features, vblank)
	if err != nil {
		return nil, err
	}

	for _, sample := range data.Instruments {
		if sample == nil {
			continue
		}

		pcm, ok := sample.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		if !ok || pcm.Sample == nil {
			continue
		}

		if active, ok := pcm.SustainLoop.(*loop.Normal); ok && active.Begin == 0 && active.End < pcm.Sample.Length() {
			pcm.SustainLoop = &loop.Legacy{Settings: active.Settings}
		}
	}

	if info == nil {
		return data, nil
	}

	if info[0] != 0 {
		data.Name = dsmText(info[:32])
	}

	if gain := min(binary.BigEndian.Uint16(info[38:]), 64); gain != 0 {
		data.MixingVolume = volume.FineVolume(gain)
		data.SampleMix.PreAmp = mixVolume.Volume(gain) / 128
	}

	if bpm := binary.BigEndian.Uint16(info[40:]); !vblank && bpm != 0 {
		data.InitialBPM = int(bpm)
	}

	return data, nil
}
