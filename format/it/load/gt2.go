package load

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	gt2HeaderSize = 228
	gt2ChunkSize  = 8
	gt2MaxChunks  = 4096
	gt2CellSize   = 5
)

type gt2Chunks map[string][][]byte

func GT2(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [gt2HeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	version, year := int(header[3]), graoumfWord(header[202:])
	if string(header[:3]) != "GT2" || version > 9 || year < 1980 || year > 9999 {
		return nil, errors.New("GT2: invalid signature, version or year")
	}

	headerSize := binary.BigEndian.Uint32(header[4:])
	if headerSize < gt2HeaderSize || headerSize > graoumfMaxBytes {
		return nil, errors.New("GT2: invalid header size")
	}

	var extra [8 + 99*2]byte
	extraSize := int(headerSize) - gt2HeaderSize
	if version <= graoumfFalconVersion {
		used := min(extraSize, len(extra))
		if _, err := io.ReadFull(reader, extra[:used]); err != nil {
			return nil, err
		}

		if used < 8 || graoumfWord(extra[6:]) > (used-8)/2 || graoumfWord(extra[:]) == 0 || graoumfWord(extra[2:]) == 0 || graoumfWord(extra[4:]) > graoumfMaxPan {
			return nil, errors.New("GT2: invalid Falcon settings")
		}

		extraSize -= used
	}

	if _, err := io.CopyN(io.Discard, reader, int64(extraSize)); err != nil {
		return nil, err
	}

	chunks, err := readGT2Chunks(reader, graoumfMaxBytes-headerSize)
	if err != nil {
		return nil, err
	}

	pats, orders := chunks.first("PATS"), chunks.first("SONG")
	if len(pats) < 2 || len(orders) < 4 || len(chunks["PATD"]) == 0 {
		return nil, errors.New("GT2: missing pattern or song data")
	}

	channels := graoumfWord(pats)
	if channels < 1 || channels > channel.MaxTotalChannels {
		return nil, errors.New("GT2: unsupported channel count")
	}

	module := graoumfSong{name: graoumfName(header[8:40]), version: version, channels: channels, restart: graoumfWord(orders[2:])}
	if err := module.orders(orders[4:], graoumfWord(orders)); err != nil {
		return nil, err
	}

	timing, linear, err := chunks.settings(&module, extra[:])
	if err != nil {
		return nil, err
	}

	for _, kind := range []string{"SAM2", "SAMP"} {
		for _, data := range chunks[kind] {
			if err := gt2Sample(&module.file, data, kind == "SAM2"); err != nil {
				return nil, fmt.Errorf("GT2 %s: %w",
					kind,
					err)
			}
		}
	}

	for _, data := range chunks["INST"] {
		if err := gt2Instrument(&module.file, data); err != nil {
			return nil, err
		}
	}

	bpm := module.bpm
	for _, data := range chunks["PATD"] {
		if err := module.gt2Pattern(data); err != nil {
			return nil, err
		}
	}

	for _, number := range module.file.OrderList {
		if module.patterns[number] == nil {
			return nil, fmt.Errorf("GT2: missing pattern %d", number)
		}
	}

	loaded, err := module.convert(features, linear)
	if err != nil {
		return nil, err
	}

	loaded.InitialBPM, loaded.Timing = bpm, timing
	for _, data := range chunks["INST"] {
		gt2ApplyInstrument(loaded, data)
	}

	return loaded, nil
}

func readGT2Chunks(reader io.Reader, remaining uint32) (gt2Chunks, error) {
	chunks := make(gt2Chunks)
	var header [gt2ChunkSize]byte
	for range gt2MaxChunks {
		if _, err := io.ReadFull(reader, header[:]); err != nil {
			if err == io.EOF {
				return chunks, nil
			}

			return nil, err
		}

		kind, size := string(header[:4]), binary.BigEndian.Uint32(header[4:])
		if kind == "ENDC" && size == 0 {
			return chunks, nil
		}

		if size < gt2ChunkSize || size > remaining {
			return nil, fmt.Errorf("GT2: invalid %q chunk length", kind)
		}

		remaining -= size
		length := int64(size - gt2ChunkSize)
		switch kind {
		case "PATS", "SONG":
			if len(chunks[kind]) != 0 {
				return nil, fmt.Errorf("GT2: duplicate %s chunk", kind)
			}

		case "PATD", "INST", "SAMP", "SAM2", "TCN1", "TCN2", "TVOL", "MIXP":
		default:
			if _, err := io.CopyN(io.Discard, reader, length); err != nil {
				return nil, err
			}

			if kind == "ENDC" {
				return chunks, nil
			}

			continue
		}

		payload, err := io.ReadAll(io.LimitReader(reader, length))
		if err != nil {
			return nil, err
		}

		if int64(len(payload)) != length {
			return nil, io.ErrUnexpectedEOF
		}

		chunks[kind] = append(chunks[kind], payload)
	}

	return nil, errors.New("GT2: too many chunks")
}

func (chunks gt2Chunks) first(kind string) []byte {
	if entries := chunks[kind]; len(entries) > 0 {
		return entries[0]
	}

	return nil
}

func (chunks gt2Chunks) settings(module *graoumfSong, extra []byte) (song.Timing, bool, error) {
	var timing song.Timing
	var linear bool
	head := &module.file.Head
	module.speed, module.bpm = graoumfDefaultSpeed, graoumfDefaultBPM
	head.GlobalVolume = itfile.FineVolume(192 / (3 + module.channels))
	for lane := range module.channels {
		head.ChannelPan[lane], head.ChannelVol[lane] = 32, 64
	}

	if module.version <= graoumfFalconVersion {
		module.speed, module.bpm = min(graoumfWord(extra), 255), min(graoumfWord(extra[2:]), 999)
		head.GlobalVolume = itfile.FineVolume((graoumfWord(extra[4:])*128 + graoumfMaxPan/2) / graoumfMaxPan)
		for lane := range min(module.channels, graoumfWord(extra[6:])) {
			head.ChannelPan[lane] = itfile.PanValue(graoumfPan64(graoumfWord(extra[8+lane*2:])))
		}
	}

	if data := chunks.first("TCN2"); data != nil {
		if len(data) < 12 || graoumfWord(data) >= 1 && len(data) < 14 {
			return timing, false, errors.New("GT2: truncated TCN2 settings")
		}

		module.bpm = max(32, min(graoumfWord(data[2:]), 999))
		timing.Fraction = int((int64(graoumfWord(data[4:]))*song.TempoPrecision + 32768) / 65536)
		timing.RowsPerBeat = 16 / max(1, min(graoumfWord(data[10:]), 16))
		module.speed = max(1, min(graoumfWord(data[6:]), 255))
		linear = graoumfWord(data) >= 1 && graoumfWord(data[12:]) == 0
	}

	head.InitialSpeed, head.InitialTempo = byte(module.speed), byte(min(module.bpm, 255))
	if data := chunks.first("TVOL"); data != nil {
		if len(data) < 2 || graoumfWord(data) > (len(data)-2)/2 {
			return timing, false, errors.New("GT2: truncated channel volumes")
		}

		for lane := range min(graoumfWord(data), module.channels) {
			head.ChannelVol[lane] = itfile.Volume(min(graoumfWord(data[2+lane*2:])/64, 64))
		}
	}

	if mix := chunks.first("MIXP"); len(mix) >= 56 && graoumfWord(mix[34:]) == 4 && graoumfWord(mix[48:]) == 0x101 {
		count := graoumfWord(mix[38:])
		if count > (len(mix)-56)/8 {
			return timing, false, errors.New("GT2: truncated mix tracks")
		}

		head.GlobalVolume = itfile.FineVolume(min((graoumfWord(mix[40:])+16)/32, 128))
		for track := range count {
			data := mix[56+track*8:]
			if lane := graoumfWord(data[2:]); data[0] == 0 && lane < module.channels {
				head.ChannelVol[lane] = itfile.Volume(min((graoumfWord(data[4:])+32)/64, 64))
				head.ChannelPan[lane] = itfile.PanValue(graoumfPan64(graoumfWord(data[6:])))
			}
		}
	}

	if data := chunks.first("TCN1"); len(data) >= 2652 && data[0] == 0 {
		active := binary.BigEndian.Uint32(data[2648:])
		for lane := range min(module.channels, 32) {
			if active&(1<<lane) == 0 {
				head.ChannelPan[lane] |= 0x80
			}
		}
	}

	return timing, linear, nil
}

func (module *graoumfSong) gt2Pattern(data []byte) error {
	const headerSize = 24
	if len(data) < headerSize {
		return io.ErrUnexpectedEOF
	}

	number, coding := graoumfWord(data), graoumfWord(data[18:])
	rows, tracks := graoumfWord(data[20:]), graoumfWord(data[22:])
	if number >= int(index.NextPattern) || coding > 1 || rows < 1 || rows > graoumfMaxRows || tracks < 1 || rows*tracks > (len(data)-headerSize)/gt2CellSize {
		return errors.New("GT2: invalid pattern dimensions or coding")
	}

	if number >= len(module.patterns) {
		module.patterns = append(module.patterns, make([]song.Pattern, number+1-len(module.patterns))...)
	}

	if module.patterns[number] != nil {
		return fmt.Errorf("GT2: duplicate pattern %d", number)
	}

	module.patterns[number] = module.pattern(data[headerSize:], rows, tracks, gt2CellSize, coding)
	return nil
}
