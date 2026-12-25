package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"math"
	"math/bits"

	itblock "github.com/gotracker/goaudiofile/music/tracked/it/block"
	xmfile "github.com/gotracker/goaudiofile/music/tracked/xm"
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/format/common"
	"github.com/jfreymuth/oggvorbis"
)

func readXMProperties(reader io.Reader, file *xmfile.File) common.OpenMPTProperties {
	var props common.OpenMPTProperties
	instruments := len(file.Instruments)
	version, _ := openMPTVersion(string(file.Head.TrackerName[:]))
	var tag [4]byte
	for {
		if _, err := io.ReadFull(reader, tag[:]); err != nil {
			break
		}

		if string(tag[:]) == "XTPM" || string(tag[:]) == "STPM" {
			props.PluginSlots = make([]uint32, instruments)
			props.Read(io.MultiReader(bytes.NewReader(tag[:]), reader), instruments)
			break
		}

		var size uint32
		if err := binary.Read(reader, binary.LittleEndian, &size); err != nil {
			break
		}

		const maxSlotSize = 64 << 20
		const globalMacros = 9 * 32
		chunk := &io.LimitedReader{R: reader, N: int64(size)}
		if string(tag[:]) == "MIDI" && chunk.N >= int64(globalMacros+binary.Size(filter.MacroTable{})) {
			var table filter.MacroTable
			if _, err := io.CopyN(io.Discard, chunk, globalMacros); err != nil {
				break
			}

			if err := binary.Read(chunk, binary.LittleEndian, &table); err != nil {
				break
			}

			props.Macros = &table
		} else if string(tag[:]) == "CHFX" && size%4 == 0 {
			channels := make([]uint32, min(uint32(file.Head.NumChannels), size/4))
			if err := binary.Read(chunk, binary.LittleEndian, channels); err != nil {
				break
			}

			for index, slot := range channels {
				if slot > 250 {
					channels[index] = 0
				}
			}

			props.ChannelPlugins = channels
		} else if slot, ok := common.PluginSlot(tag); ok && size >= 132 && size <= maxSlotSize {
			payload, err := io.ReadAll(chunk)
			if err != nil || chunk.N != 0 {
				break
			}

			if info, valid := xmPlugin(payload, version); valid {
				if props.FilterPlugins == nil {
					props.FilterPlugins = make(map[int]filter.Info)
				}

				props.FilterPlugins[slot] = info
			}
		}

		if _, err := io.CopyN(io.Discard, reader, chunk.N); err != nil {
			break
		}
	}

	return props
}

func xmPlugin(payload []byte, version uint32) (filter.Info, bool) {
	const headerSize = 132
	length := binary.LittleEndian.Uint32(payload[128:])
	if length > uint32(len(payload)-headerSize) {
		return filter.Info{}, false
	}

	var slot itblock.FX
	copy(slot.PluginType[:], payload[:4])
	copy(slot.UniqueID[:], payload[4:8])
	slot.RoutingFlags, slot.MixMode, slot.GainFactor = payload[8], payload[9], itblock.FXGainFactor(payload[10])
	slot.OutputRouting = binary.LittleEndian.Uint32(payload[12:])
	copy(slot.Reserved10[:], payload[16:32])
	copy(slot.UserPluginName[:], payload[32:64])
	copy(slot.LibraryName[:], payload[64:128])
	slot.Data = payload[headerSize : headerSize+length]
	info := common.PluginInfo(&slot, version)
	info.Slot.DryRatio = common.SlotMixState(payload[headerSize+length:], info.Saved)
	return info, true
}

func readXMFile(reader io.Reader) (*xmfile.File, error) {
	var header [336]byte
	count, err := io.ReadFull(reader, header[:74])
	order := binary.LittleEndian
	if err != nil || string(header[:17]) != "Extended Module: " || order.Uint32(header[60:]) < 20 {
		return xmfile.Read(io.MultiReader(bytes.NewReader(header[:count]), reader))
	}

	size := int64(order.Uint32(header[60:])) + 60
	if _, err := io.ReadFull(reader, header[count:min(size, int64(len(header)))]); err != nil {
		return nil, err
	}

	if _, err := io.CopyN(io.Discard, reader, max(0, size-int64(len(header)))); err != nil {
		return nil, err
	}

	var file xmfile.File
	if _, err := binary.Decode(header[:], order, &file.Head); err != nil {
		return nil, err
	}

	head := &file.Head
	if head.NumChannels == 0 || head.NumChannels > 192 || head.SongLength > 256 {
		return nil, errors.New("invalid extended XM channel or order count")
	}

	head.NumInstruments = min(head.NumInstruments, 255)
	var legacy [][]byte
	if head.VersionNumber == 0x102 || head.VersionNumber == 0x103 {
		for range head.NumInstruments {
			raw, err := readXMInstrumentHeader(reader)
			if err != nil {
				return nil, err
			}

			legacy = append(legacy, raw)
		}
	}

	for idx := range head.NumPatterns {
		pattern, err := readXMPattern(reader, head, idx < 4000)
		if err != nil {
			return nil, err
		}

		if idx < 4000 {
			file.Patterns = append(file.Patterns, pattern)
		}
	}

	head.NumPatterns = uint16(len(file.Patterns))
	order.PutUint32(header[60:], 276)
	order.PutUint16(header[68:], 1)
	order.PutUint16(header[70:], 0)
	order.PutUint16(header[72:], 1)
	const maxSampleBank = 256 << 20
	remaining := uint32(maxSampleBank)
	for index := range head.NumInstruments {
		var raw []byte
		if legacy != nil {
			raw = legacy[index]
		} else {
			raw, err = readXMInstrumentHeader(reader)
			if err != nil {
				return nil, err
			}
		}

		instrument, err := readXMInstrument(reader, header[:], raw, &remaining)
		if err != nil {
			return nil, err
		}

		file.Instruments = append(file.Instruments, instrument)
	}

	return &file, nil
}

const (
	xmSampleHeaderSize = 40
	maxXMSampleSize    = 64 << 20
)

func readXMInstrumentHeader(reader io.Reader) ([]byte, error) {
	const (
		maxHeaderSize = 65536
		maxSamples    = 256
	)

	var prefix [29]byte
	if _, err := io.ReadFull(reader, prefix[:]); err != nil {
		return nil, err
	}

	size := binary.LittleEndian.Uint32(prefix[:])
	count := binary.LittleEndian.Uint16(prefix[27:])
	if size < uint32(len(prefix)) || size > maxHeaderSize || count > maxSamples {
		return nil, errors.New("invalid XM instrument header")
	}

	raw := make([]byte, int(size)+xmSampleHeaderSize*int(count))
	copy(raw, prefix[:])
	_, err := io.ReadFull(reader, raw[len(prefix):])
	return raw, err
}

func readXMInstrument(reader io.Reader, module, raw []byte, remaining *uint32) (xmfile.InstrumentHeader, error) {
	order := binary.LittleEndian
	count := int(order.Uint16(raw[27:]))
	headers := raw[order.Uint32(raw):]
	parts := []io.Reader{bytes.NewReader(module), bytes.NewReader(raw)}
	decoded := make([][]byte, count)
	for index := range count {
		header := headers[index*xmSampleHeaderSize:]
		size := order.Uint32(header)
		if size == 0 {
			continue
		}

		if size > maxXMSampleSize || size > *remaining {
			return xmfile.InstrumentHeader{}, errors.New("XM sample exceeds size limit")
		}

		var prefix [8]byte
		start := prefix[:min(size, uint32(len(prefix)))]
		if _, err := io.ReadFull(reader, start); err != nil {
			return xmfile.InstrumentHeader{}, err
		}

		candidate := string(prefix[4:]) == "OggS"
		payload := io.MultiReader(bytes.NewReader(start), io.LimitReader(reader, int64(size)-int64(len(start))))
		if index == count-1 && !candidate {
			parts = append(parts, payload)
			*remaining -= size
			break
		}

		data, err := io.ReadAll(payload)
		if err != nil {
			return xmfile.InstrumentHeader{}, err
		}

		if uint32(len(data)) != size {
			return xmfile.InstrumentHeader{}, io.ErrUnexpectedEOF
		}

		if candidate {
			pcm, err := decodeOXM(header, data, *remaining)
			if err != nil {
				return xmfile.InstrumentHeader{}, err
			}

			if pcm != nil {
				decoded[index] = pcm
				order.PutUint32(header, 0)
				*remaining -= max(size, uint32(len(pcm)))
				continue
			}
		}

		parts = append(parts, bytes.NewReader(data))
		*remaining -= size
	}

	part, err := xmfile.Read(io.MultiReader(parts...))
	if err != nil {
		return xmfile.InstrumentHeader{}, err
	}

	instrument := part.Instruments[0]
	for index, data := range decoded {
		if data != nil {
			sample := &instrument.Samples[index]
			sample.SampleData, sample.Length = data, uint32(len(data))
		}
	}

	return instrument, nil
}

func oxmPageChecksum(page []byte) uint32 {
	var checksum uint32
	for index, value := range page {
		if index >= 22 && index < 26 {
			value = 0
		}

		lookup := bits.Reverse8(byte(checksum>>24) ^ value)
		checksum = checksum<<8 ^ bits.Reverse32(crc32.IEEETable[lookup])
	}

	return checksum
}

func oxmPageSize(data []byte) int {
	const headerSize = 27
	if len(data) < headerSize || string(data[:4]) != "OggS" || data[4] != 0 || data[26] == 0 {
		return 0
	}

	size := headerSize + int(data[26])
	if size > len(data) {
		return 0
	}

	for _, length := range data[headerSize:size] {
		size += int(length)
	}

	if size > len(data) || oxmPageChecksum(data[:size]) != binary.LittleEndian.Uint32(data[22:]) {
		return 0
	}

	return size
}

func checkOXMStream(stream []byte) (bool, error) {
	const (
		beginStream = 2
		endStream   = 4
	)

	order := binary.LittleEndian
	singleStream := true
	for page := stream; len(page) != 0; {
		size := oxmPageSize(page)
		if size == 0 {
			return false, nil
		}

		first, last := len(page) == len(stream), size == len(page)
		if first != (page[5]&beginStream != 0) || last != (page[5]&endStream != 0) || order.Uint32(page[14:]) != order.Uint32(stream[14:]) {
			singleStream = false
		}

		page = page[size:]
	}

	if !singleStream {
		return false, errors.New("invalid or chained OXM stream")
	}

	return len(stream) != 0, nil
}

var errOXMHeaders = errors.New("invalid OXM Vorbis headers")

func decodeOXM(header, data []byte, remaining uint32) (pcm []byte, err error) {
	stream := data[4:]
	if valid, err := checkOXMStream(stream); err != nil || !valid {
		return nil, err
	}

	order := binary.LittleEndian
	flags := xmfile.SampleFlags(header[14])
	width, channels := 1, 1
	if flags.Is16Bit() {
		width = 2
	}

	if flags.IsStereo() {
		channels = 2
	}

	size := order.Uint32(data)
	stride := uint32(width * channels)
	if size == 0 || size > maxXMSampleSize || size > remaining || size%stride != 0 {
		return nil, errors.New("invalid OXM decoded sample size")
	}

	if !common.ValidVorbisHeaders(bytes.NewReader(stream), channels, true) {
		return nil, errOXMHeaders
	}

	defer func() {
		if recover() != nil {
			pcm, err = nil, errors.New("malformed OXM Vorbis data")
		}
	}()

	decoder, err := oggvorbis.NewReader(bytes.NewReader(stream))
	if err != nil {
		return nil, err
	}

	frames := int(size / stride)
	if decoder.Channels() == 1 && channels == 2 {
		channels = 1
		header[14] &^= byte(xmfile.SampleFlagStereo)
		order.PutUint32(header[4:], order.Uint32(header[4:])/2)
		order.PutUint32(header[8:], order.Uint32(header[8:])/2)
	}

	if decoder.Channels() != channels || decoder.SampleRate() <= 0 || decoder.Length() < int64(frames) {
		return nil, errors.New("inconsistent OXM Vorbis sample")
	}

	const blockSize = 2048
	pcm = make([]byte, frames*channels*width)
	var block [blockSize]float32
	for offset := 0; offset < frames; {
		count, err := decoder.Read(block[:min(len(block), (frames-offset)*channels)])
		if err != nil && err != io.EOF {
			return nil, err
		}

		if count == 0 {
			return nil, io.ErrUnexpectedEOF
		}

		for index, value := range block[:count] {
			pos := (index%channels)*frames + offset + index/channels
			if width == 2 {
				sample := int(math.Round(float64(value) * 32768))
				order.PutUint16(pcm[pos*2:], uint16(max(-32768, min(32767, sample))))
			} else {
				sample := int(math.Round(float64(value) * 128))
				pcm[pos] = byte(max(-128, min(127, sample)))
			}
		}

		offset += count / channels
	}

	return pcm, nil
}

func readXMPattern(reader io.Reader, head *xmfile.ModuleHeader, keep bool) (xmfile.Pattern, error) {
	var pattern xmfile.Pattern
	var raw [9]byte
	size := len(raw)
	if head.VersionNumber == 0x102 {
		size--
	}

	if _, err := io.ReadFull(reader, raw[:size]); err != nil {
		return pattern, err
	}

	order := binary.LittleEndian
	length := order.Uint32(raw[:])
	rows := order.Uint16(raw[5:])
	if size == 8 {
		rows = uint16(raw[5]) + 1
	}

	packed := order.Uint16(raw[size-2:])
	if length < uint32(size) || raw[4] != 0 || rows == 0 || rows > 256 {
		return pattern, errors.New("invalid extended XM pattern header")
	}

	skip := int64(length) - int64(size)
	if !keep {
		skip += int64(packed)
	}

	if _, err := io.CopyN(io.Discard, reader, skip); err != nil || !keep {
		return pattern, err
	}

	pattern.Header = xmfile.PatternHeader{PatternHeaderLength: length, NumRows: rows, PackedPatternDataSize: packed}
	pattern.Data = make([]xmfile.PatternRow, rows)
	if packed == 0 {
		return pattern, nil
	}

	data := make([]byte, packed)
	if _, err := io.ReadFull(reader, data); err != nil {
		return pattern, err
	}

	for idx := range pattern.Data {
		row := make(xmfile.PatternRow, head.NumChannels)
		pattern.Data[idx] = row
		for ch := range row {
			if len(data) == 0 {
				return pattern, io.ErrUnexpectedEOF
			}

			cell := &row[ch]
			cell.Flags = xmfile.ChannelFlagsAll
			if data[0]&0x80 != 0 {
				cell.Flags = xmfile.ChannelFlags(data[0])
				data = data[1:]
			}

			for bit, dest := range [...]*byte{&cell.Note, &cell.Instrument, &cell.Volume, &cell.Effect, &cell.EffectParameter} {
				if cell.Flags&(1<<bit) != 0 {
					if len(data) == 0 {
						return pattern, io.ErrUnexpectedEOF
					}

					*dest, data = data[0], data[1:]
				}
			}
		}
	}

	return pattern, nil
}
