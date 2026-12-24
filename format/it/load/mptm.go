package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"

	"github.com/gotracker/playback/format/common"
	itFeature "github.com/gotracker/playback/format/it/feature"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	mptmVersionOffset = 40
	mptSampleLimit    = 256 << 20
)

var ErrNotMPTM = errors.New("not an MPTM module")

func MPTMHeader(header []byte) bool {
	return bytes.HasPrefix(header, []byte("tpm.")) || len(header) >= mptmVersionOffset+2 && bytes.HasPrefix(header, []byte("IMPM"))
}

func hasLegacyMPTTunings(version uint16) bool {
	return version >= 0x888 && version < 0x88d
}

func probeMPTTail(reader io.Reader, header []byte) (io.Reader, int, error) {
	var position, end int64
	var err error
	input, ok := reader.(io.ReadSeeker)
	if ok {
		position, err = input.Seek(0, io.SeekCurrent)
		if err == nil {
			end, err = input.Seek(0, io.SeekEnd)
		}
	}

	if !ok || err != nil {
		rest, err := io.ReadAll(reader)
		if err != nil {
			return nil, -1, err
		}

		input = bytes.NewReader(rest)
		position, end = 0, int64(len(rest))
	}

	base := position - int64(len(header))
	version := binary.LittleEndian.Uint16(header[mptmVersionOffset:])
	offset := -1
	if end-base >= 0x100+5 {
		if _, err := input.Seek(end-4, io.SeekStart); err != nil {
			return nil, -1, err
		}

		var pointer uint32
		if err := binary.Read(input, binary.LittleEndian, &pointer); err != nil {
			return nil, -1, err
		}

		if pointer >= 0x100 && int64(pointer) <= end-base-5 {
			if _, err := input.Seek(base+int64(pointer), io.SeekStart); err != nil {
				return nil, -1, err
			}

			var signature [8]byte
			length := min(int64(len(signature)), end-base-int64(pointer)-4)
			if _, err := io.ReadFull(input, signature[:length]); err != nil {
				return nil, -1, err
			}

			if hasLegacyMPTTunings(version) {
				for _, marker := range []string{"HSCT", "228\x02TC"} {
					width := min(int(length), len(marker))
					if string(signature[:width]) != marker[:width] {
						continue
					}

					if width < len(marker) {
						return nil, -1, errors.New("MPTM: incomplete legacy tuning header")
					}

					return nil, -1, errors.New("MPTM: unsupported legacy tuning collection")
				}
			}

			if string(signature[:]) == "228\x04mptm" || version > 0x888 && version < 0x1000 && string(signature[:3]) == "228" {
				offset = int(pointer)
			}
		}
	}

	_, err = input.Seek(position, io.SeekStart)
	if err == nil && offset < 0 && version >= 0x88d && version <= 0x891 && binary.LittleEndian.Uint16(header[mptmVersionOffset+2:]) == 0x888 {
		return nil, -1, errors.New("MPTM: missing or incomplete serialized extension")
	}

	return input, offset, err
}

func MPTM(reader io.Reader, features []feature.Feature) (song.Data, error) {
	return common.Load(reader, readMPTM, features)
}

func readMPTM(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [mptmVersionOffset + 4]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, fmt.Errorf("MPTM header: %w", err)
	}

	if !MPTMHeader(header[:]) {
		return nil, ErrNotMPTM
	}

	version := binary.LittleEndian.Uint16(header[mptmVersionOffset:])
	reader, offset, err := probeMPTTail(reader, header[:])
	if err != nil {
		return nil, fmt.Errorf("MPTM tail: %w", err)
	}

	legacy := string(header[:4]) == "tpm."
	if !legacy && offset < 0 {
		return nil, ErrNotMPTM
	}

	module, err := io.ReadAll(io.MultiReader(bytes.NewReader(header[:]), reader))
	if err != nil {
		return nil, fmt.Errorf("MPTM data: %w", err)
	}

	if legacy && offset < 0 && (version == 0x888 || version == 0x889) {
		return readMPTBase(module, version, nil, features)
	}

	if version < 0x88d || version > 0x891 {
		return nil, fmt.Errorf("unsupported MPTM version %#x", version)
	}

	if offset < 0 || offset >= len(module)-4 {
		return nil, errors.New("MPTM: invalid extension offset or signature")
	}

	fields, err := readMPTFields(module[offset:len(module)-4], "mptm")
	if err != nil {
		return nil, err
	}

	for key := range fields {
		switch key {
		case "mptSeqC", "0", "1", "2", "UTF8Tuning", "mptPc":
		default:
			return nil, fmt.Errorf("MPTM: unsupported extension %q", key)
		}
	}

	if version == 0x88d {
		if err := normalizeMPTOrders(module[:offset], fields); err != nil {
			return nil, err
		}
	}

	return readMPTBase(module[:offset], version, fields, features)
}

func readMPTBase(module []byte, version uint16, fields mptFields, features []feature.Feature) (song.Data, error) {
	if err := checkMPTRecords(module, mptSampleLimit); err != nil {
		return nil, err
	}

	copy(module, "IMPM")
	data, saved, err := readITBase(bytes.NewReader(module), features, true)
	if err != nil {
		return nil, fmt.Errorf("MPTM base: %w", err)
	}

	switch base := data.(type) {
	case *layout.Song[period.Hertz]:
		err = applyMPTM(base, version, saved, fields, features)
	case *layout.Song[period.Amiga]:
		err = applyMPTM(base, version, saved, fields, features)
	default:
		return nil, fmt.Errorf("MPTM: unsupported IT song %T", data)
	}

	if err != nil {
		return nil, err
	}

	return data, nil
}

func checkMPTRecords(base []byte, sampleBudget uint64) error {
	var header itfile.ModuleHeader
	if err := binary.Read(bytes.NewReader(base), binary.LittleEndian, &header); err != nil {
		return fmt.Errorf("MPTM header: %w", err)
	}

	if header.PatternCount > uint16(index.NextPattern) {
		return fmt.Errorf("MPTM: unsupported pattern count %d, maximum is %d", header.PatternCount, index.NextPattern)
	}

	start := binary.Size(header) + int(header.OrderCount) + 4*int(header.InstrumentCount)
	patterns := start + 4*int(header.SampleCount)
	tableEnd := patterns + 4*int(header.PatternCount)
	if tableEnd > len(base) {
		return errors.New("MPTM: incomplete record pointers")
	}

	for number := range int(header.PatternCount) {
		offset := int(binary.LittleEndian.Uint32(base[patterns+4*number:]))
		if offset == 0 {
			continue
		}

		if offset < tableEnd || offset > len(base)-8 {
			return fmt.Errorf("MPTM: invalid pattern header %d", number)
		}

		if rows := binary.LittleEndian.Uint16(base[offset+2:]); rows > 256 {
			return fmt.Errorf("MPTM: pattern %d has %d rows, maximum is 256", number, rows)
		}

		if int(binary.LittleEndian.Uint16(base[offset:])) > len(base)-offset-8 {
			return fmt.Errorf("MPTM: incomplete packed pattern %d", number)
		}
	}

	for sample := range int(header.SampleCount) {
		offset := int(binary.LittleEndian.Uint32(base[start+4*sample:]))
		if offset < tableEnd || offset >= len(base) {
			return fmt.Errorf("MPTM: invalid sample header %d", sample+1)
		}

		var record itfile.Sample
		size, err := binary.Decode(base[offset:], binary.LittleEndian, &record)
		if err != nil || string(record.IMPS[:]) != "IMPS" {
			return fmt.Errorf("MPTM: invalid sample header %d", sample+1)
		}

		switch record.ConvertFlags {
		case 0x80:
			return fmt.Errorf("MPTM: unsupported external sample %d", sample+1)
		case 0x40:
			return fmt.Errorf("MPTM: unsupported FM sample %d", sample+1)
		}

		if record.Length == 0 {
			continue
		}

		if !record.Flags.DoesSampleExist() {
			return fmt.Errorf("MPTM: missing sample data for sample %d", sample+1)
		}

		if record.ConvertFlags == 0xff && !record.Flags.Is16Bit() && !record.Flags.IsCompressed() {
			return fmt.Errorf("MPTM: unsupported ADPCM sample %d", sample+1)
		}

		pointer := record.SamplePointer.Offset()
		if pointer < tableEnd || pointer >= len(base) || pointer >= offset && pointer < offset+size {
			return fmt.Errorf("MPTM: invalid sample data pointer %d at %d", sample+1, pointer)
		}

		cost, err := mptSampleBytes(record, base[pointer:], sampleBudget)
		if err != nil {
			return fmt.Errorf("MPTM: sample %d: %w", sample+1, err)
		}

		sampleBudget -= cost
	}

	return nil
}

func mptSampleBytes(sample itfile.Sample, data []byte, remaining uint64) (uint64, error) {
	perChannel, channels := uint64(sample.Length), uint64(1)
	if sample.Flags.Is16Bit() {
		perChannel *= 2
	}

	if sample.Flags.IsStereo() {
		channels = 2
	}

	decoded := perChannel * channels
	if decoded > remaining {
		return 0, errors.New("aggregate sample data limit exceeded")
	}

	if !sample.Flags.IsCompressed() {
		return decoded, nil
	}

	const blockBytes = 0x8000
	blocks := (perChannel + blockBytes - 1) / blockBytes
	stored := 0
	for range blocks * channels {
		if len(data)-stored < 2 {
			return 0, io.ErrUnexpectedEOF
		}

		size := int(binary.LittleEndian.Uint16(data[stored:]))
		stored += 2
		if size == 0 || size > len(data)-stored {
			return 0, errors.New("invalid compressed sample block")
		}

		stored += size
		if uint64(stored) > remaining {
			return 0, errors.New("aggregate sample data limit exceeded")
		}
	}

	return max(decoded, uint64(stored)), nil
}

func checkMPTSampleRanges(file *itfile.File, records []itRecord) error {
	sort.Slice(records, func(left, right int) bool { return records[left].start < records[right].start })
	for index := 1; index < len(records); index++ {
		records[index].end = max(records[index].end, records[index-1].end)
	}

	for number, sample := range file.Samples {
		if len(sample.Data) == 0 {
			continue
		}

		start := sample.Header.SamplePointer.Offset()
		end := start + len(sample.Data)
		next := sort.Search(len(records), func(index int) bool { return records[index].start >= end })
		if next > 0 && records[next-1].end > start {
			return fmt.Errorf("MPTM: sample %d overlaps an IT record", number+1)
		}
	}

	return nil
}

func checkMPTKeyboards(file *itfile.File, source io.ReaderAt) error {
	if len(file.Instruments) > 255 {
		return fmt.Errorf("MPTM: unsupported instrument count %d", len(file.Instruments))
	}

	for number, item := range file.Instruments {
		instrument, ok := item.(*itfile.IMPIInstrument)
		if !ok {
			continue
		}

		if marker := string(instrument.Reserved226[:]); marker != "XTPM" && marker != "MPTX" {
			continue
		}

		var high [len(instrument.NoteSampleKeyboard)]byte
		start := int64(file.InstrumentPointers[number].Offset()) + int64(binary.Size(instrument))
		end := start + int64(len(high))
		for _, pointers := range [][]itfile.ParaPointer32{file.InstrumentPointers, file.SamplePointers, file.PatternPointers} {
			for _, pointer := range pointers {
				if offset := int64(pointer.Offset()); offset >= start && offset < end {
					return fmt.Errorf("MPTM: incomplete sample map for instrument %d", number+1)
				}
			}
		}

		if _, err := source.ReadAt(high[:], start); err != nil {
			return fmt.Errorf("MPTM: incomplete sample map for instrument %d: %w", number+1, err)
		}

		for key, upper := range high {
			if upper != 0 {
				sample := int(upper)<<8 | int(instrument.NoteSampleKeyboard[key].Sample)
				return fmt.Errorf("MPTM: unsupported sample %d for instrument %d key %d", sample, number+1, key)
			}
		}
	}

	return nil
}

func normalizeMPTOrders(base []byte, fields mptFields) error {
	const headerSize = 192
	const vectorStart = headerSize + 6
	count := int(binary.LittleEndian.Uint32(base[headerSize+2:]))
	if binary.LittleEndian.Uint16(base[headerSize:]) != 0 || count < 1 || count > 256 {
		return errors.New("MPTM: invalid legacy order vector")
	}

	start := vectorStart + count*4
	pointers := int(binary.LittleEndian.Uint16(base[34:])) + int(binary.LittleEndian.Uint16(base[36:])) + int(binary.LittleEndian.Uint16(base[38:]))
	if start+4*pointers > len(base) {
		return errors.New("MPTM: incomplete legacy order vector or pointers")
	}

	end := len(base)
	for number := range pointers {
		if offset := int(binary.LittleEndian.Uint32(base[start+4*number:])); offset > 0 {
			end = min(end, offset)
		}
	}

	if binary.LittleEndian.Uint16(base[46:])&1 != 0 && binary.LittleEndian.Uint16(base[54:]) != 0 {
		end = min(end, int(binary.LittleEndian.Uint32(base[56:])))
	}

	if end < start+4*pointers {
		return errors.New("MPTM: legacy data overlaps pointer table")
	}

	orders := binary.LittleEndian.AppendUint16(nil, uint16(count))
	for order := range count {
		pattern := binary.LittleEndian.Uint32(base[vectorStart+4*order:])
		if pattern > 0xffff && pattern < 0xfffffffe {
			return fmt.Errorf("MPTM: unsupported legacy pattern %d", pattern)
		}

		orders = binary.LittleEndian.AppendUint16(orders, uint16(pattern))
	}

	if fields.value("2") == nil {
		fields["2"] = [][]byte{orders}
	}

	binary.LittleEndian.PutUint16(base[32:], uint16(count))
	clear(base[headerSize : headerSize+count])
	moved := copy(base[headerSize+count:], base[start:end])
	clear(base[headerSize+count+moved : end])
	return nil
}

func applyMPTM[TPeriod period.Period](data *layout.Song[TPeriod], version uint16, saved uint32, fields mptFields, features []feature.Feature) error {
	if fields.value("0") != nil || fields.value("1") != nil {
		if err := readMPTTunings(data, fields, saved); err != nil {
			return err
		}
	}

	if patterns := fields.value("mptPc"); patterns != nil {
		if err := readMPTPatterns(data, patterns); err != nil {
			return err
		}
	}

	sequences := fields.value("mptSeqC")
	var set mptFields
	count, selected := 1, 0
	if sequences != nil {
		var err error
		set, err = readMPTFields(sequences, "mptSeqC")
		if err != nil {
			return err
		}

		count = set.number("n", 1, -1)
		selected = set.number("c", 1, 0)
		if count < 1 || count > 99 || selected < 0 || selected >= count {
			return errors.New("MPTM: invalid saved sequence")
		}
	}

	for _, option := range features {
		if choice, ok := option.(itFeature.Sequence); ok {
			selected = choice.Index
		}
	}

	if selected < 0 || selected >= count {
		return fmt.Errorf("MPTM: sequence %d outside %d sequences", selected, count)
	}

	if set == nil {
		orders := fields.value("2")
		if orders == nil && version <= 0x88e {
			return validateMPTOrders(data)
		}

		if len(orders) < 2 {
			return errors.New("MPTM: missing sequence data")
		}

		return setMPTOrders(data, int(binary.LittleEndian.Uint16(orders)), orders[2:])
	}

	sharedRestart := int(data.RestartOrder)
	sharedSpeed := data.InitialTempo
	for number := range count {
		sequence, err := readMPTFields(set.value(string([]byte{byte(number)})), "mptSeq")
		if err != nil {
			return fmt.Errorf("MPTM sequence %d: %w", number, err)
		}

		length := sequence.number("l", 2, -1)
		orders := sequence.value("a")
		restart := sequence.number("r", 2, sharedRestart)
		speed := sequence.number("s", 4, sharedSpeed)
		tempo := sequence.number("t", 4, 0)
		if tempo != 0 && (tempo < song.TempoPrecision || tempo > song.MaxExtendedBPM*song.TempoPrecision) {
			return fmt.Errorf("MPTM: unsupported sequence tempo %d in sequence %d",
				tempo,
				number)
		}

		if length < 0 || len(orders) != 2*length || restart < 0 || restart >= max(1, length) {
			return fmt.Errorf("MPTM: invalid sequence %d", number)
		}

		candidate := *data
		candidate.RestartOrder = index.Order(restart)
		candidate.InitialTempo = speed
		if err := setMPTOrders(&candidate, length, orders); err != nil {
			return fmt.Errorf("MPTM sequence %d: %w", number, err)
		}

		if number != selected {
			continue
		}

		data.OrderList = candidate.OrderList
		data.RestartOrder = candidate.RestartOrder
		data.InitialTempo = candidate.InitialTempo
		if tempo > 0 {
			data.InitialBPM = tempo / song.TempoPrecision
			data.Timing.Fraction = tempo % song.TempoPrecision
		}
	}

	return nil
}

func setMPTOrders[TPeriod period.Period](data *layout.Song[TPeriod], count int, orders []byte) error {
	if count < 1 || count > 256 || len(orders) != count*2 {
		return fmt.Errorf("MPTM: unsupported or incomplete order list of length %d", count)
	}

	data.OrderList = make([]index.Pattern, count)
	for order := range count {
		pattern := binary.LittleEndian.Uint16(orders[order*2:])
		switch pattern {
		case 0xfffe:
			data.OrderList[order] = index.NextPattern
		case 0xffff:
			data.OrderList[order] = index.InvalidPattern
		default:
			if pattern >= uint16(index.NextPattern) {
				return fmt.Errorf("MPTM: unsupported pattern %d at order %d", pattern, order)
			}

			data.OrderList[order] = index.Pattern(pattern)
		}
	}

	return validateMPTOrders(data)
}

func validateMPTOrders[TPeriod period.Period](data *layout.Song[TPeriod]) error {
	if data.InitialTempo < 1 || data.InitialTempo > 255 {
		return fmt.Errorf("MPTM: unsupported speed %d", data.InitialTempo)
	}

	if len(data.OrderList) == 0 || len(data.OrderList) > 256 {
		return fmt.Errorf("MPTM: unsupported order count %d", len(data.OrderList))
	}

	if int(data.RestartOrder) >= len(data.OrderList) {
		return fmt.Errorf("MPTM: restart order %d outside order list", data.RestartOrder)
	}

	for order, pattern := range data.OrderList {
		if pattern == index.NextPattern || pattern == index.InvalidPattern {
			continue
		}

		if int(pattern) >= len(data.Patterns) || len(data.Patterns[pattern]) == 0 || len(data.Patterns[pattern]) > 256 {
			return fmt.Errorf("MPTM: unsupported pattern %d at order %d", pattern, order)
		}
	}

	return nil
}
