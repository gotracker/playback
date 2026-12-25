package load

import (
	"bytes"
	"encoding/binary"
	"io"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
)

const (
	pumaHeaderSize = 80
	pumaOrderSize  = 14
	pumaTrackRows  = 32
	pumaPCMSlots   = 10
	pumaSamples    = 52
	pumaMaxOffset  = 1 << 20
	pumaMaxSize    = pumaMaxOffset + 2*0xffff
	pumaMaxEvents  = 256
)

type pumaModule struct {
	name    string
	orders  []byte
	tracks  [][pumaTrackRows][3]byte
	scripts [][2][]byte
	samples []s3mfile.SCRSFull
}

func pumaHeader(header []byte) (orders, tracks, instruments int) {
	if len(header) < pumaHeaderSize || !unicNameValid(header[:12]) {
		return 0, 0, 0
	}

	orders = int(binary.BigEndian.Uint16(header[12:])) + 1
	tracks = int(binary.BigEndian.Uint16(header[14:]))
	instruments = int(binary.BigEndian.Uint16(header[16:]))
	if orders > 256 || tracks == 0 || tracks > 128 || instruments == 0 || instruments > 32 || binary.BigEndian.Uint16(header[18:]) != 0 {
		return 0, 0, 0
	}

	minimum := pumaHeaderSize + orders*pumaOrderSize + tracks*8 + 4 + instruments*16 + 4
	for slot := range pumaPCMSlots {
		offset := binary.BigEndian.Uint32(header[20+slot*4:])
		words := binary.BigEndian.Uint16(header[60+slot*2:])
		if offset > pumaMaxOffset || offset == 0 && words != 0 || offset != 0 && offset < uint32(minimum) {
			return 0, 0, 0
		}
	}

	return orders, tracks, instruments
}

func pumaPlaylistValid(playlist []byte) bool {
	for len(playlist) >= pumaOrderSize {
		for lane := range packedMODChannels {
			transpose := int8(playlist[3*lane+2])
			if playlist[3*lane] >= 128 || transpose&1 != 0 || transpose < -48 || transpose > 48 {
				return false
			}
		}

		if playlist[12] > 15 || playlist[13] != 0 {
			return false
		}

		playlist = playlist[pumaOrderSize:]
	}

	return true
}

func LooksLikePuma(header []byte) bool {
	orders, _, _ := pumaHeader(header)
	if orders == 0 {
		return false
	}

	first := pumaHeaderSize + orders*pumaOrderSize
	limit := min(len(header), packedMODHeaderSize)
	if !pumaPlaylistValid(header[pumaHeaderSize:min(first, limit)]) {
		return false
	}

	if first+4 > limit {
		return limit == packedMODHeaderSize
	}

	return string(header[first:first+4]) == "patt"
}

func readPumaModule(reader io.Reader) (*pumaModule, error) {
	var header [pumaHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	orders, tracks, instruments := pumaHeader(header[:])
	if orders == 0 {
		return nil, errInvalidModule
	}

	body, err := io.ReadAll(io.LimitReader(reader, pumaMaxSize-pumaHeaderSize+1))
	if err != nil {
		return nil, err
	}

	if len(body) > pumaMaxSize-pumaHeaderSize || len(body) < orders*pumaOrderSize {
		return nil, errInvalidModule
	}

	stream := bytes.NewBuffer(body)
	module := &pumaModule{
		name:    dsmText(header[:12]),
		orders:  stream.Next(orders * pumaOrderSize),
		tracks:  make([][pumaTrackRows][3]byte, tracks),
		scripts: make([][2][]byte, instruments),
		samples: make([]s3mfile.SCRSFull, pumaSamples),
	}
	if !pumaPlaylistValid(module.orders) {
		return nil, errInvalidModule
	}

	for number := range module.tracks {
		if string(stream.Next(4)) != "patt" {
			return nil, errInvalidModule
		}

		for row := 0; row < pumaTrackRows; {
			event := stream.Next(4)
			if len(event) != 4 || event[0]&1 != 0 || event[3] == 0 || int(event[3]) > pumaTrackRows-row {
				return nil, errInvalidModule
			}

			copy(module.tracks[number][row][:], event[:3])
			row += int(event[3])
		}
	}

	if string(stream.Next(4)) != "patt" {
		return nil, errInvalidModule
	}

	for number := range module.scripts {
		for kind, tag := range [...]string{"inst", "insf"} {
			if string(stream.Next(4)) != tag {
				return nil, errInvalidModule
			}

			script := pumaScript(stream, kind == 0)
			if len(script) == 0 {
				return nil, errInvalidModule
			}

			module.scripts[number][kind] = script
		}
	}

	if string(stream.Next(4)) != "inst" {
		return nil, errInvalidModule
	}

	metadata := len(body) - stream.Len()
	for slot := range module.samples {
		if slot >= pumaPCMSlots {
			wave := pumaBuiltin(slot - pumaPCMSlots)
			module.samples[slot] = amfPCM(wave, nil, 8363, 64, 0, uint32(len(wave)), false)
			continue
		}

		start := int(binary.BigEndian.Uint32(header[20+slot*4:])) - pumaHeaderSize
		length := int(binary.BigEndian.Uint16(header[60+slot*2:])) * 2
		var pcm []byte
		if length != 0 {
			if start < metadata || length > len(body)-start {
				return nil, errInvalidModule
			}

			pcm = body[start : start+length : start+length]
		}

		module.samples[slot] = amfPCM(pcm, nil, 8363, 64, 0, 0, false)
	}

	return module, nil
}

func pumaScript(stream *bytes.Buffer, volume bool) []byte {
	script := stream.Bytes()
	for number := range pumaMaxEvents {
		if !volume && bytes.HasPrefix(stream.Bytes(), []byte("inst")) {
			return script[:number*4]
		}

		event := stream.Next(4)
		if len(event) < 4 || volume && number == 0 && event[0] != 0xc0 {
			return nil
		}

		switch event[0] {
		case 0xa0:
		case 0xb0:
			if event[1]&3 != 0 || int(event[1])/4 > number {
				return nil
			}

			return script[:(number+1)*4]
		case 0xc0:
			if !volume || event[1] >= pumaSamples || event[1] >= pumaPCMSlots && event[2] != 0 && int(event[1])+int(event[3]) >= pumaSamples {
				return nil
			}
		case 0xd0:
			if volume || event[1]&1 != 0 {
				return nil
			}
		case 0xe0:
			return script[:(number+1)*4]
		default:
			return nil
		}
	}

	return nil
}

func pumaBuiltin(wave int) []byte {
	if wave < 32 {
		return futureBuiltin(wave)
	}

	if wave < 36 {
		start := 32 + 2*(wave-32)
		return append(futureBuiltin(start), futureBuiltin(start+1)...)
	}

	if wave == 36 {
		return futureBuiltin(40)
	}

	bank := futureBuiltin(41)
	for number := 42; number <= 46; number++ {
		bank = append(bank, futureBuiltin(number)...)
	}

	start := (wave - 37) * 32
	return bank[start : start+32 : start+32]
}
