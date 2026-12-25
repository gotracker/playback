package load

import (
	"errors"
	"io"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/format/it/panning"
	"github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/instrument"
	mixVolume "github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/voice/envelope"
)

const (
	gt2InstrumentSize = 308
	gt2ExtensionSize  = 102
	gt2EnvelopeSize   = 282
	gt2MaxPoints      = 64
)

func gt2Instrument(file *itfile.File, data []byte) error {
	if len(data) < gt2InstrumentSize {
		return io.ErrUnexpectedEOF
	}

	number, version := graoumfWord(data), graoumfWord(data[50:])
	if number < 1 || number > 255 || graoumfWord(data[30:]) != 0 || version > 2 {
		return errors.New("GT2: unsupported instrument number, type or version")
	}

	extension := data[gt2InstrumentSize:]
	if version == 1 && len(extension) < 98 || version == 2 && len(extension) < gt2ExtensionSize {
		return errors.New("GT2: incomplete instrument extension")
	}

	if version == 2 {
		count := int(extension[gt2ExtensionSize-1])
		curves := extension[gt2ExtensionSize:]
		if count > len(curves)/gt2EnvelopeSize {
			return errors.New("GT2: incomplete instrument envelopes")
		}

		for curve := range count {
			if graoumfWord(curves[curve*gt2EnvelopeSize:]) > gt2MaxPoints {
				return errors.New("GT2: invalid envelope point count")
			}
		}
	}

	for len(file.Instruments) < number {
		file.Instruments = append(file.Instruments, nil)
	}

	if file.Instruments[number-1] != nil {
		return errors.New("GT2: duplicate instrument")
	}

	inst := &itfile.IMPIInstrument{GlobalVolume: 128, DefaultPan: 0x80, Fadeout: 1024}
	copy(inst.Name[:], graoumfName(data[2:30]))
	if pan := graoumfWord(data[34:]); pan > 0 && pan <= graoumfMaxPan {
		inst.DefaultPan = itfile.PanValue(graoumfPan64(pan))
	}

	var used [256]bool
	for key := range inst.NoteSampleKeyboard {
		slot, shift := data[52+key*2], int(int8(data[53+key*2]))
		if slot == 0 || int(slot) > len(file.Samples) || !file.Samples[slot-1].Header.Flags.DoesSampleExist() {
			continue
		}

		pitch := max(0, min(key+shift, len(inst.NoteSampleKeyboard)-1))
		inst.NoteSampleKeyboard[key] = itfile.NoteSample{Note: itfile.Note(pitch), Sample: slot}
		if !used[slot] {
			used[slot] = true
			inst.SampleCount++
		}
	}

	file.Instruments[number-1] = inst
	return nil
}

func gt2ApplyInstrument(loaded *layout.Song[period.Hertz], data []byte) {
	keyboard := loaded.InstrumentNoteMap[byte(graoumfWord(data))]
	velocity := volume.Volume(min(graoumfWord(data[32:])/4, 64))
	var amp envelope.Envelope[volume.Volume]
	var pitch envelope.Envelope[int8]
	var balance envelope.Envelope[panning.Panning]
	if graoumfWord(data[50:]) == 2 {
		curves := data[gt2InstrumentSize+gt2ExtensionSize:]
		count := int(data[gt2InstrumentSize+gt2ExtensionSize-1])
		if count > 0 && graoumfWord(data[36:]) != 0 {
			amp = gt2Envelope(curves, func(value int) volume.Volume {
				return volume.Volume(min(64, max(0, (value+32)/64)))
			})
		}

		if count > 1 && graoumfWord(data[38:]) != 0 {
			pitch = gt2Envelope(curves[gt2EnvelopeSize:], func(value int) int8 {
				const limit = 9999 * 16 / 99
				return int8(min(32, max(-32, value*32/limit)))
			})
		}

		if count > 2 && graoumfWord(data[40:]) != 0 {
			balance = gt2Envelope(curves[2*gt2EnvelopeSize:], func(value int) panning.Panning {
				return panning.Panning(min(256, max(0, (value+128)*256/255)))
			})
		}
	}

	for _, mapping := range keyboard {
		slot, _ := mapping.Split()
		if slot < 0 {
			continue
		}

		inst := loaded.Instruments[slot]
		inst.Static.Volume = velocity
		pcm := inst.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		if amp.Enabled {
			pcm.VolEnv = amp
			curve := data[gt2InstrumentSize+gt2ExtensionSize:]
			pcm.FadeOut.Amount = 0
			if graoumfWord(curve[12:])&1 != 0 {
				pcm.FadeOut.Amount = mixVolume.Volume(graoumfWord(curve[10:])&0x7fff) / 32768
			}
		}

		if pitch.Enabled {
			pcm.PitchFiltEnv = pitch
		}

		if balance.Enabled {
			pcm.PanEnv = balance
		}
	}
}

func gt2Envelope[Value any](data []byte, convert func(int) Value) envelope.Envelope[Value] {
	count, flags := graoumfWord(data), graoumfWord(data[12:])
	curve := envelope.Envelope[Value]{Enabled: count != 0, Values: make([]envelope.Point[Value], count)}
	var tick int
	for node := range curve.Values {
		point := data[26+node*4:]
		curve.Values[node] = envelope.Point[Value]{Pos: tick, Y: convert(int(int16(graoumfWord(point[2:]))))}
		tick += max(1, graoumfWord(point))
	}

	curve.NormalizeTicks(false)
	start, end := graoumfWord(data[14:]), graoumfWord(data[16:])
	curve.Loop = curve.NodeLoop(flags&0x10 != 0 && start <= end && end < count, byte(start), byte(end), true)
	start, end = graoumfWord(data[20:]), graoumfWord(data[22:])
	curve.Sustain = curve.NodeLoop(flags&0x20 != 0 && start <= end && end < count, byte(start), byte(end), true)
	return curve
}
