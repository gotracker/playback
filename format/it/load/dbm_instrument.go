package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/format/it/panning"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/voice/envelope"
	"github.com/gotracker/playback/voice/fadeout"
	"golang.org/x/text/encoding/charmap"
)

func dbmName(field []byte) string {
	name, _, _ := bytes.Cut(field, []byte{0})
	decoded, _ := charmap.ISO8859_1.NewDecoder().Bytes(name)
	return string(decoded)
}

func readDBMSamples(data []byte, count int) ([]itfile.FullSample, error) {
	bank := make([]itfile.FullSample, count)
	for slot := range bank {
		if len(data) < 8 {
			return nil, io.ErrUnexpectedEOF
		}

		flags, frames := binary.BigEndian.Uint32(data), binary.BigEndian.Uint32(data[4:])
		data = data[8:]
		sample := &bank[slot]
		header := &sample.Header
		header.Length = frames
		header.Flags = itfile.SampleFlagSampleExists
		header.ConvertFlags = itfile.ConvertFlagSignedSamples | itfile.ConvertFlagBigEndian
		header.GlobalVolume = 64
		width := 1
		switch {
		case flags&4 != 0:
			width = 4
		case flags&2 != 0:
			width = 2
		case flags&1 == 0 && frames != 0:
			return nil, errors.New("DBM: unsupported sample encoding")
		}

		if frames > uint32(len(data)/width) {
			return nil, io.ErrUnexpectedEOF
		}

		if width > 1 {
			header.Flags |= itfile.SampleFlag16Bit
		}

		size := int(frames) * width
		wave := data[:size:size]
		data = data[size:]
		if width == 4 {
			for frame := range int(frames) {
				copy(wave[frame*2:], wave[frame*4:frame*4+2])
			}

			wave = wave[: size/2 : size/2]
		}

		sample.Data = wave
	}

	return bank, nil
}

func loadDBMInstruments(data *layout.Song[period.Hertz], features []feature.Feature, chunks map[string][]byte, version byte, instruments, samples int) error {
	const instSize = 50
	if len(chunks["INST"]) < instruments*instSize {
		return errors.New("DBM: truncated instrument table")
	}

	if chunks["MPEG"] != nil && chunks["SMPL"] == nil {
		return errors.New("DBM: MPEG sample bank not supported")
	}

	bank, err := readDBMSamples(chunks["SMPL"], samples)
	if err != nil {
		return err
	}

	voices := make([]amsPCM, instruments)
	if err := readDBMEnvelopes(chunks["VENV"], voices, false, version); err != nil {
		return err
	}

	if err := readDBMEnvelopes(chunks["PENV"], voices, true, version); err != nil {
		return err
	}

	word, long := binary.BigEndian.Uint16, binary.BigEndian.Uint32
	remaining := uint64(mdlDBMSizeLimit)
	for number, voice := range voices {
		fields := chunks["INST"][number*instSize:]
		slot := int(word(fields[30:]))
		if slot == 0 {
			data.InstrumentNoteMap[byte(number+1)] = layout.SemitoneSamples{}
			continue
		}

		if slot > len(bank) {
			return errors.New("DBM: invalid sample reference")
		}

		sample := bank[slot-1]
		header := &sample.Header
		header.Volume = itfile.Volume(min(word(fields[32:]), 64))
		rate := (uint64(long(fields[34:]))*8303 + 8363/2) / 8363
		if rate > math.MaxInt32 {
			return errors.New("DBM: invalid sample rate")
		}

		header.C5Speed = uint32(rate)
		start, length, flags := long(fields[38:]), long(fields[42:]), word(fields[48:])
		if flags&3 != 0 && length != 0 && start < header.Length {
			header.LoopBegin = start
			header.LoopEnd = start + min(length, header.Length-start)
			header.Flags |= itfile.SampleFlagUseLoop
			if flags&2 != 0 {
				header.Flags |= itfile.SampleFlagPingPongLoop
			}
		}

		pan := int(int16(word(fields[46:]))) + 128
		voice.Panning.Set(panning.Panning(min(max(pan, 0), 256)))
		if !voice.VolEnv.Enabled {
			voice.FadeOut = fadeout.Settings{Mode: fadeout.ModeAlwaysActive, Amount: 1}
		}

		if err := addMDLDBMSample(data, features, &remaining, byte(number+1), byte(slot), &sample, voice, 0, 119, dbmName(fields[:30])); err != nil {
			return err
		}
	}

	return nil
}

func readDBMEnvelopes(data []byte, voices []amsPCM, pan bool, version byte) error {
	const recordSize = 136
	if data == nil {
		return nil
	}

	if len(data) < 2 || int(binary.BigEndian.Uint16(data)) > (len(data)-2)/recordSize {
		return errors.New("DBM: truncated envelope chunk")
	}

	for index := range int(binary.BigEndian.Uint16(data)) {
		record := data[2+index*recordSize:]
		number := int(binary.BigEndian.Uint16(record))
		if number == 0 || number > len(voices) {
			return errors.New("DBM: invalid envelope instrument")
		}

		voice := &voices[number-1]
		if pan {
			voice.PanEnv = dbmEnvelope(record, version > 2, func(value int8) panning.Panning {
				return convertPanEnvValue(value - 32)
			})
		} else {
			voice.VolEnv = dbmEnvelope(record, false, convertVolEnvValue)
		}
	}

	return nil
}

func dbmEnvelope[Value any](record []byte, signedPan bool, scale func(int8) Value) envelope.Envelope[Value] {
	flags, count := record[2], int(min(record[3], 31))+1
	curve := envelope.Envelope[Value]{Enabled: flags&1 != 0 && count > 1}
	curve.Values = make([]envelope.Point[Value], count)
	for index := range curve.Values {
		point := record[8+index*4:]
		value := int(binary.BigEndian.Uint16(point[2:]))
		if signedPan {
			value = (int(int16(value)) + 128) / 4
		}

		curve.Values[index] = envelope.Point[Value]{Pos: int(binary.BigEndian.Uint16(point)), Y: scale(int8(min(max(value, 0), 64)))}
	}

	sustain := record[4]
	if flags&8 != 0 && (flags&2 == 0 || record[7] < sustain) {
		sustain = record[7]
	}

	curve.NormalizeTicks(false)
	curve.Loop = curve.NodeLoop(flags&4 != 0 && count > 1, record[5], record[6], true)
	curve.Sustain = curve.NodeLoop(flags&10 != 0 && count > 1, sustain, sustain, true)
	return curve
}
