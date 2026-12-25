package load

import (
	"bytes"
	"encoding/binary"
	"io"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/panning"
	s3mSystem "github.com/gotracker/playback/format/s3m/system"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	gdmHeaderSize = 157
	gdmSampleSize = 62
)

func GDM(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [gdmHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	if string(header[:4]) != "GDM\xfe" || string(header[68:77]) != "\r\n\x1aGMFS\x01\x00" {
		return nil, errInvalidModule
	}

	mode := gdmSystem{ClockableSystem: s3mSystem.S3MSystem, origin: binary.LittleEndian.Uint16(header[116:])}
	panMap, _, _ := bytes.Cut(header[81:113], []byte{0xff})
	if mode.origin < gdmMOD || mode.origin > gdmPSM || len(panMap) == 0 {
		return nil, errInvalidModule
	}

	body, err := amfBody(reader)
	if err != nil {
		return nil, err
	}

	long := binary.LittleEndian.Uint32
	offsets := [...]uint32{long(header[118:]), long(header[123:]), long(header[128:]), long(header[132:])}
	var sections [4][]byte
	for number, start := range offsets {
		end := uint32(len(body) + gdmHeaderSize)
		if start < gdmHeaderSize || start > end {
			return nil, errInvalidModule
		}

		for other, next := range offsets {
			if other != number && next == start {
				return nil, errInvalidModule
			}

			if next > start && next < end {
				end = next
			}
		}

		sections[number] = body[start-gdmHeaderSize : end-gdmHeaderSize : end-gdmHeaderSize]
	}

	length, count, slots := int(header[122])+1, int(header[127])+1, int(header[136])+1
	if len(sections[0]) < length || len(sections[2]) < slots*gdmSampleSize {
		return nil, io.ErrUnexpectedEOF
	}

	orders := sections[0][:length]
	var playable bool
	for _, order := range orders {
		if order == byte(index.InvalidPattern) {
			break
		}

		if order == byte(index.NextPattern) {
			continue
		}

		if int(order) >= count {
			return nil, errInvalidModule
		}

		playable = true
	}

	if !playable {
		return nil, errInvalidModule
	}

	patterns, amiga, err := mode.patterns(sections[1], count, len(panMap))
	if err != nil {
		return nil, err
	}

	samples := make([]s3mfile.SCRSFull, slots)
	pcm := bytes.NewBuffer(sections[3])
	for slot := range samples {
		info := sections[2][slot*gdmSampleSize:][:gdmSampleSize]
		size, flags := long(info[45:]), info[57]
		wide := flags&2 != 0
		if size > uint32(pcm.Len()) || wide && size%2 != 0 || flags&0x30 != 0 {
			return nil, errInvalidModule
		}

		level := byte(64)
		if flags&4 != 0 && info[60] != 0xff {
			level = min(info[60], 64)
		}

		var start, end uint32
		if flags&1 != 0 && long(info[53:]) > 0 {
			start, end = long(info[49:]), long(info[53:])-1
			if wide && end > size/2 && end <= size && start%2 == 0 && end%2 == 0 {
				start /= 2
				end /= 2
			}
		}

		rate := mode.rate(binary.LittleEndian.Uint16(info[58:]))
		samples[slot] = amfPCM(pcm.Next(int(size)), info[:32], rate, level, start, end, wide)
		copy(samples[slot].Head.Filename[:], info[32:44])
	}

	data, err := importedSong(orders, int(header[114]), int(header[115]), len(panMap), 0, samples, false, features)
	if err != nil {
		return nil, err
	}

	data.Name, data.Patterns = dsmText(header[4:36]), patterns
	data.GlobalVolume = volume.Volume(min(header[113], 64))
	mode.configure(data, amiga)
	for lane, value := range panMap {
		data.ChannelSettings[lane].InitialPanning = gdmPan(value)
	}

	for slot, inst := range data.Instruments {
		info := sections[2][slot*gdmSampleSize:][:gdmSampleSize]
		inst.Static.Name = dsmText(info[:32])
		if info[57]&8 != 0 {
			voice := inst.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
			voice.Panning.Set(gdmPan(info[61]))
		}
	}

	return data, nil
}

func gdmPan(value byte) panning.Panning {
	switch {
	case value < 16:
		return panning.FromMOD(value*16 + 8)
	case value == 16:
		return panning.Surround
	default:
		return panning.FromMOD(128)
	}
}
