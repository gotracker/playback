package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"slices"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
)

const (
	symMODBaseRate  = 40460
	symMODMaxFrames = 32 << 20
	symMODFineScale = 100 << 16
	symMODStereoL   = 1
	symMODStereoR   = 2
)

type symMODSample struct {
	pcm                []int16
	name               string
	rate               uint32
	downsample         int
	loopStart, loopEnd int
	cue                int
}

func (module *symMODModule) instrument(slot int) []byte {
	return module.instruments[slot*symMODInstrumentSize : (slot+1)*symMODInstrumentSize]
}

func (module *symMODModule) sampleBank() ([]symMODSample, error) {
	bank := make([]symMODSample, len(module.instruments)/symMODInstrumentSize)
	remaining := symMODMaxFrames
	var slot int
	for _, data := range module.samples {
		if slot >= len(bank) {
			return nil, errors.New("SymMOD: excess sample data")
		}

		if len(data) == 0 {
			slot++
			continue
		}

		left, right, err := symMODDecodePCM(data, remaining)
		if err != nil {
			return nil, err
		}

		remaining -= len(left) + len(right)
		bank[slot].pcm = left
		slot++
		if slot < len(bank) && (right != nil || module.instrument(slot)[132] == symMODStereoR) {
			bank[slot].pcm = right
			slot++
		}
	}

	work := symMODLimit
	active := make([]bool, len(bank))
	var prepare func(int) error
	prepare = func(slot int) error {
		if slot >= len(bank) || active[slot] {
			return errors.New("SymMOD: invalid virtual instrument dependency")
		}

		sample, fields := &bank[slot], module.instrument(slot)
		if sample.rate != 0 {
			return nil
		}

		if fields[0] == 0 || int8(fields[128]) < 0 {
			sample.pcm = nil
			return nil
		}

		sample.name = dbmName(fields[:128])
		sample.downsample = int(fields[143])
		transpose := int(int8(fields[139]))
		if string(fields[:4]) == "ViRT" && fields[4] == 0 {
			active[slot] = true
			if err := sample.render(fields, bank, prepare, module.boost, &remaining, &work); err != nil {
				return err
			}

			active[slot] = false
			if sample.name == "Transwave" {
				transpose += 12
			}
		}

		pitch := (float64(transpose)+float64(int8(fields[138]))/128)/12 - float64(sample.downsample)
		sample.rate = uint32(max(1, math.Round(symMODBaseRate*math.Exp2(pitch))))
		return sample.process(fields, &remaining, &work)
	}

	for slot := range bank {
		if err := prepare(slot); err != nil {
			return nil, err
		}
	}

	return bank, nil
}

func symMODDecodePCM(data []byte, remaining int) ([]int16, []int16, error) {
	width, channels := 1, 1
	var planar, little, unsigned bool
	switch {
	case bytes.HasPrefix(data, []byte("MAESTRO")):
		if len(data) < 24 {
			return nil, nil, io.ErrUnexpectedEOF
		}

		if binary.BigEndian.Uint32(data[12:]) == 0 {
			channels = 2
		}

		width, data = 2, data[24:]
	case bytes.HasPrefix(data, []byte("16BT")):
		width = 2
		clear(data[:4])
	case bytes.HasPrefix(data, []byte("RIFF")):
		budget := uint64(remaining * 2)
		wave, err := itpWave(data, &budget)
		if err != nil {
			return nil, nil, err
		}

		if wave.Header.Flags.Is16Bit() {
			width = 2
		}

		if wave.Header.Flags&itfile.SampleFlagStereo != 0 {
			channels = 2
		}

		planar, little, unsigned, data = true, true, width == 1, wave.Data
	case bytes.HasPrefix(data, []byte("FORM")):
		var err error
		data, width, channels, planar, err = symMODForm(data)
		if err != nil {
			return nil, nil, err
		}
	}

	if len(data) == 0 || len(data)%(width*channels) != 0 || len(data)/width > remaining {
		return nil, nil, errors.New("SymMOD: invalid PCM length")
	}

	frames := len(data) / (width * channels)
	pcm := make([]int16, frames*channels)
	for index := range pcm {
		position := index
		if channels == 2 && !planar {
			position = (index%frames)*2 + index/frames
		}

		switch {
		case width == 2 && little:
			pcm[index] = int16(binary.LittleEndian.Uint16(data[position*2:]))
		case width == 2:
			pcm[index] = int16(binary.BigEndian.Uint16(data[position*2:]))
		case unsigned:
			pcm[index] = (int16(data[position]) - 128) << 8
		default:
			pcm[index] = int16(data[position]) << 8
		}
	}

	if channels == 2 {
		return pcm[:frames:frames], pcm[frames:], nil
	}

	return pcm, nil, nil
}

func symMODForm(data []byte) ([]byte, int, int, bool, error) {
	invalid := errors.New("SymMOD: unsupported or malformed IFF audio")
	long := binary.BigEndian.Uint32
	if len(data) < 12 || long(data[4:]) < 4 || long(data[4:]) > uint32(len(data)-8) {
		return nil, 0, 0, false, invalid
	}

	kind := string(data[8:12])
	var pcm []byte
	width, channels := 1, 1
	if kind == "16SV" {
		width = 2
	} else if kind == "AIFF" {
		width = 0
	} else if kind != "8SVX" {
		return nil, 0, 0, false, invalid
	}

	for chunks := data[12 : 8+long(data[4:])]; len(chunks) != 0; {
		if len(chunks) < 8 || long(chunks[4:]) > uint32(len(chunks)-8) {
			return nil, 0, 0, false, invalid
		}

		length := int(long(chunks[4:]))
		block := chunks[8 : 8+length]
		switch string(chunks[:4]) {
		case "COMM":
			if len(block) < 18 || kind != "AIFF" {
				return nil, 0, 0, false, invalid
			}

			channels = int(binary.BigEndian.Uint16(block))
			bits := binary.BigEndian.Uint16(block[6:])
			if channels < 1 || channels > 2 || bits != 8 && bits != 16 {
				return nil, 0, 0, false, invalid
			}

			width = int(bits) / 8
		case "SSND":
			if len(block) < 8 || long(block) > uint32(len(block)-8) {
				return nil, 0, 0, false, invalid
			}

			pcm = block[8+long(block):]
		case "VHDR":
			if len(block) < 16 || block[15] != 0 {
				return nil, 0, 0, false, invalid
			}
		case "CHAN":
			if len(block) >= 4 && long(block) == 6 {
				channels = 2
			}
		case "BODY":
			pcm = block
		}

		chunks = chunks[min(len(chunks), 8+length+length%2):]
	}

	if width == 0 || pcm == nil {
		return nil, 0, 0, false, invalid
	}

	return pcm, width, channels, kind != "AIFF", nil
}

func (sample *symMODSample) process(fields []byte, remaining, work *int) error {
	pcm := sample.pcm
	if len(pcm) == 0 {
		return nil
	}

	if fields[140]&1 != 0 {
		slices.Reverse(pcm)
	}

	if fields[140]&4 != 0 {
		for index := range pcm {
			pcm[index] = ^pcm[index]
		}
	}

	filter := int(int8(fields[141]))
	passes := max(filter, -filter)
	if passes > *work/len(pcm) {
		return errors.New("SymMOD: sample processing limit exceeded")
	}

	*work -= passes * len(pcm)
	for range passes {
		level := int(pcm[0])
		for index, frame := range pcm {
			if filter > 0 {
				level = (level + 2*int(frame)) / 3
			} else {
				level = (int(frame) - (level >> 1)) >> 1
			}

			pcm[index] = int16(level)
		}
	}

	if fields[170] == 2 && fields[171] <= 100 && fields[172] <= 100 {
		from, to := float64(fields[171]), float64(fields[172])
		for index, frame := range pcm {
			gain := from + (to-from)*float64(index)/float64(len(pcm))
			pcm[index] = int16(math.Round(gain * float64(frame) / 100))
		}
	}

	var peak int
	for _, frame := range pcm {
		peak = max(peak, int(frame), -int(frame))
	}

	if peak > 0 && peak < math.MaxInt16 {
		for index, frame := range pcm {
			pcm[index] = int16(int(frame) * math.MaxInt16 / peak)
		}
	}

	if fields[128] != 4 && fields[128] != 8 {
		return nil
	}

	loop := func(high byte, fine []byte) int {
		percent := int(min(high, 100))
		if fields[140]&16 == 0 {
			return (percent * 128 / 100) * (len(pcm) / 128)
		}

		return symMODFraction(len(pcm), uint32(percent)<<16|uint32(binary.BigEndian.Uint16(fine)))
	}

	start := loop(fields[129], fields[150:])
	length := min(len(pcm)-start, loop(fields[130], fields[152:]))
	if length == 0 {
		return nil
	}

	if fields[128] == 4 {
		sample.loopStart, sample.loopEnd = start, start+length
	} else if repeats := int(fields[131]); repeats != 0 {
		if repeats > *remaining/length {
			return errors.New("SymMOD: excessive sustain repetitions")
		}

		*remaining -= repeats * length
		sample.cue = start + (repeats+1)*length
		expanded := make([]int16, len(pcm)+repeats*length)
		copy(expanded, pcm[:start])
		for repeat := range repeats + 1 {
			copy(expanded[start+repeat*length:], pcm[start:start+length])
		}

		copy(expanded[sample.cue:], pcm[start+length:])
		sample.pcm = expanded
	}

	return nil
}

func symMODFraction(frames int, value uint32) int {
	return int(uint64(frames) * uint64(min(value, symMODFineScale)) / symMODFineScale)
}

func (module *symMODModule) installSamples(loaded *layout.Song[period.Hertz], features []feature.Feature, bank []symMODSample) error {
	remaining := uint64(symMODLimit)
	for slot, source := range bank[:min(len(bank), 255)] {
		number := byte(slot + 1)
		if len(source.pcm) == 0 {
			loaded.InstrumentNoteMap[number] = layout.SemitoneSamples{}
			continue
		}

		var sample itfile.FullSample
		header := &sample.Header
		header.Length, header.C5Speed = uint32(len(source.pcm)), source.rate
		header.Volume, header.GlobalVolume = 64, 64
		if gain := int(module.instrument(slot)[134]); gain > 0 && gain < 100 {
			header.GlobalVolume = itfile.Volume((gain*64 + 50) / 100)
		}

		header.Flags = itfile.SampleFlagSampleExists | itfile.SampleFlag16Bit
		header.ConvertFlags = itfile.ConvertFlagSignedSamples
		if source.loopEnd > source.loopStart {
			header.Flags |= itfile.SampleFlagUseLoop
			header.LoopBegin, header.LoopEnd = uint32(source.loopStart), uint32(source.loopEnd)
		}

		sample.Data = make([]byte, 2*len(source.pcm))
		for index, value := range source.pcm {
			binary.LittleEndian.PutUint16(sample.Data[2*index:], uint16(value))
		}

		if err := addMDLDBMSample(loaded, features, &remaining, number, number, &sample, amsPCM{}, 0, 119, source.name); err != nil {
			return err
		}
	}

	return nil
}
