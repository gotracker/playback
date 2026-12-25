package load

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/player/feature"
)

const (
	medInstrumentSize = 6
	medSampleLimit    = 256 << 20
	medTypeMask       = 15
	medExtended       = 7
	medWide           = 0x10
	medStereo         = 0x20
	medDelta          = 0x40
	medPacked         = 0x80
	medLoop           = 1
	medDisabled       = 4
	medPingPong       = 8
)

type medInstrument struct {
	meta  []byte
	ext   []byte
	name  string
	kind  int
	count int
}

func (module *medSong) instrumentField(table, number int) ([]byte, error) {
	fields := module.expansion[table:]
	if number >= medWord(fields[4:]) || medOffset(fields) == 0 {
		return nil, nil
	}

	size := medWord(fields[6:])
	entries := medRange(module.data, medOffset(fields), (number+1)*size)
	if entries == nil {
		return nil, errors.New("MED: invalid instrument extension table")
	}

	return entries[number*size:], nil
}

func (module *medSong) instruments(file *itfile.File, features []feature.Feature) error {
	count := int(module.settings[283])
	if count == 0 {
		return nil
	}

	pointers := medRange(module.data, medOffset(module.header[24:]), count*4)
	if pointers == nil {
		return errors.New("MED: invalid instrument table")
	}

	remaining := uint64(medSampleLimit)
	for number := range count {
		ext, err := module.instrumentField(4, number)
		if err != nil {
			return err
		}

		info, err := module.instrumentField(20, number)
		if err != nil {
			return err
		}

		inst := medInstrument{
			meta: module.samples[number*medSampleSize:][:medSampleSize],
			ext:  ext,
			name: medName(info[:min(len(info), 40)]),
		}
		start := len(file.Samples)
		offset := medOffset(pointers[number*4:])
		if err := inst.load(file, module, offset); err != nil {
			return fmt.Errorf("MED instrument %d: %w",
				number+1,
				err)
		}

		for _, sample := range file.Samples[start:] {
			channels := 1
			if sample.Header.Flags.IsStereo() {
				channels = 2
			}

			cost := uint64(len(sample.Data)) + sampleConversionBytes(sample.Header, channels, features)
			if cost > remaining {
				return errors.New("MED: aggregate sample budget exceeded")
			}

			remaining -= cost
		}
	}

	file.Head.InstrumentCount = uint16(count)
	file.Head.SampleCount = uint16(len(file.Samples))
	return nil
}

func (inst *medInstrument) load(file *itfile.File, module *medSong, offset int) error {
	voice := &itfile.IMPIInstrument{GlobalVolume: 128, DefaultPan: 0x80}
	file.Instruments = append(file.Instruments, voice)
	copy(voice.Name[:], inst.name)
	if midi := inst.meta[4]; midi > 0 && midi <= 16 {
		voice.MidiChannel = midi
		voice.MidiProgram = min(inst.meta[5], 128)
		if len(inst.ext) >= 22 {
			voice.MidiBank = binary.LittleEndian.Uint16(inst.ext[20:])
		}
	}

	if len(inst.ext) >= 19 {
		voice.GlobalVolume = itfile.FineVolume(min(inst.ext[18], 127)+1) &^ 1
	}

	if len(inst.ext) >= 2 && inst.ext[0] > 0 {
		medHoldDecay(voice, inst.ext[0], inst.ext[1])
	}

	if offset == 0 {
		return nil
	}

	header := medRange(module.data, offset, medInstrumentSize)
	if header == nil {
		return errors.New("invalid instrument pointer")
	}

	length := medOffset(header)
	inst.kind = int(int16(medWord(header[4:])))
	if length < 0 || length > len(module.data) {
		return errors.New("invalid sample length")
	}

	first := len(file.Samples) + 1
	switch inst.kind {
	case medSynthetic, medHybrid:
		program, err := inst.synth(module.data, offset, length)
		if err != nil || len(program.waves) == 0 {
			return err
		}

		if module.synths == nil {
			module.synths = make(map[int]*medSynth)
		}

		module.synths[len(file.Instruments)] = program
		voice.VolumeEnvelope = itfile.Envelope{}
		voice.Fadeout = 0
		inst.count = 1
		wave := program.waves[0]
		sample := inst.sample(wave, len(wave), 0)
		if inst.kind == medSynthetic {
			sample.Header.Flags |= itfile.SampleFlagUseLoop
			sample.Header.LoopBegin = 0
			sample.Header.LoopEnd = uint32(len(wave))
		}

		file.Samples = append(file.Samples, sample)

	case -3, -4:
		if medRange(module.data, offset+medInstrumentSize, length) == nil {
			return errors.New("invalid external instrument length")
		}

		return nil

	default:
		if err := inst.pcm(file, module.data, offset+medInstrumentSize, length); err != nil {
			return err
		}
	}

	if len(file.Samples) > 255 {
		return errors.New("sample slot limit exceeded")
	}

	if inst.count != 0 {
		voice.SampleCount = byte(inst.count)
		inst.keyboard(voice, first, module)
	}

	return nil
}

func medHoldDecay(voice *itfile.IMPIInstrument, hold, decay byte) {
	env := &voice.VolumeEnvelope
	env.Flags = itfile.EnvelopeFlagEnvelopeOn
	env.Count = 1
	env.NodePoints[0].Y = 64
	if hold > 1 {
		env.NodePoints[1] = itfile.NodePoint24{Tick: uint16(hold - 1), Y: 64}
		env.Count++
	}

	end := uint16(hold)
	voice.Fadeout = 1024
	if decay > 0 {
		end += 64 / uint16(decay)
		voice.Fadeout = min(1024, uint16(decay)*16)
	}

	env.NodePoints[env.Count].Tick = end
	env.Count++
}

func (inst *medInstrument) pcm(file *itfile.File, data []byte, offset, length int) error {
	if inst.kind < 0 || inst.kind&medPacked != 0 || inst.kind > 255 {
		return fmt.Errorf("unsupported sample type %d", inst.kind)
	}

	counts := [...]int{1, 5, 3, 2, 4, 6, 7, 1}
	typeID := inst.kind & medTypeMask
	if typeID >= len(counts) {
		if inst.kind != 0x18 {
			return fmt.Errorf("invalid octave type %d", typeID)
		}

		typeID = 0
	}

	width, planes := 1, 1
	if inst.kind&medWide != 0 {
		width = 2
	}

	if inst.kind&medStereo != 0 {
		planes = 2
	}

	pcm := medRange(data, offset, length*planes)
	if pcm == nil || length%width != 0 {
		return errors.New("invalid PCM extent")
	}

	if length == 0 {
		return nil
	}

	inst.count = counts[typeID]
	frames := length / width / ((1 << inst.count) - 1)
	if frames == 0 {
		return errors.New("empty octave")
	}

	for octave := range inst.count {
		size := frames * width * planes
		sample := inst.sample(pcm[:size:size], frames, octave)
		if planes == 2 {
			sample.Header.Flags |= itfile.SampleFlagStereo
		}

		if width == 2 {
			sample.Header.Flags |= itfile.SampleFlag16Bit
			sample.Header.ConvertFlags |= itfile.ConvertFlagBigEndian
		}

		if inst.kind&medDelta != 0 {
			sample.Header.ConvertFlags |= itfile.ConvertFlagSampleDelta
		}

		file.Samples = append(file.Samples, sample)
		pcm = pcm[size:]
		frames *= 2
	}

	return nil
}

func (inst *medInstrument) sample(data []byte, frames, octave int) itfile.FullSample {
	sample := itfile.FullSample{Data: data}
	header := &sample.Header
	header.Length = uint32(frames)
	header.Volume = itfile.Volume(min(inst.meta[6], 64))
	header.GlobalVolume = 64
	header.Flags = itfile.SampleFlagSampleExists
	header.ConvertFlags = itfile.ConvertFlagSignedSamples
	copy(header.Name[:], inst.name)

	var tune int
	if inst.count == 1 {
		tune = int(int8(inst.meta[7])) * 8
	}

	if len(inst.ext) >= 4 {
		tune += int(int8(inst.ext[3]<<4) >> 4)
	}

	const baseRate = 8363
	header.C5Speed = uint32(math.Round(baseRate * math.Exp2(float64(tune)/96)))
	begin := uint64(medWord(inst.meta)) * 2
	length := uint64(medWord(inst.meta[2:])) * 2
	looping := length > 2
	if len(inst.ext) >= 6 {
		flags := inst.ext[5]
		if flags&medDisabled != 0 {
			header.GlobalVolume = 0
		}

		if inst.kind >= 0 {
			looping = flags&medLoop != 0
			if flags&medPingPong != 0 {
				header.Flags |= itfile.SampleFlagPingPongLoop
			}

			if len(inst.ext) >= 18 {
				begin = uint64(binary.BigEndian.Uint32(inst.ext[10:]))
				length = uint64(binary.BigEndian.Uint32(inst.ext[14:]))
			}
		}
	}

	if looping && length != 0 && begin<<octave < uint64(frames) {
		header.Flags |= itfile.SampleFlagUseLoop
		header.LoopBegin = uint32(begin << octave)
		header.LoopEnd = uint32(min((begin+length)<<octave, uint64(frames)))
	}

	return sample
}

func (inst *medInstrument) keyboard(voice *itfile.IMPIInstrument, first int, module *medSong) {
	ceiling := 84
	if module.version >= 2 && module.settings[264]&medMixer != 0 {
		ceiling = 96
	}

	for key := range voice.NoteSampleKeyboard {
		pitch, slot := key, first
		transpose := int(int8(inst.meta[7]))
		if inst.count > 1 {
			pitch, slot = medOctave(key+transpose, first, inst.count)
			transpose = 0
		} else if inst.kind&medTypeMask == medExtended || inst.kind == medSynthetic && module.version < 3 {
			pitch -= 24
		}

		if voice.MidiChannel == 0 {
			for pitch+transpose >= ceiling {
				pitch -= 12
			}
		}

		if key == 24 && len(inst.ext) > 4 && inst.ext[4] != 0 {
			pitch = int(inst.ext[4]) + 23
		}

		voice.NoteSampleKeyboard[key] = itfile.NoteSample{Note: itfile.Note(min(max(pitch, 0), 119)), Sample: byte(slot)}
	}
}

func medOctave(pitch, first, count int) (int, int) {
	if pitch < 0 {
		pitch = -pitch % 12
	}

	band := min(max(pitch/12-4, 0), 7)
	step := band
	if count <= 4 {
		step = band / 2
		if count == 4 && band >= 4 {
			step = band - 2
		}

		pitch -= 12 * max(band/2, band-2)
	} else {
		if count == 5 && band >= 4 || count == 6 && band >= 6 {
			step--
		}

		pitch += 12 * (1 - step)
	}

	return pitch, first + max(0, count-1-step)
}
