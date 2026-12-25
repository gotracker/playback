package load

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/it/layout"
	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/loop"
)

func galaxyTestSample(isAM, wide bool) []byte {
	const frames = 17
	flags := uint16(0xa8)
	value := []byte{0x40}
	if wide {
		flags |= 0x14
		value = []byte{0x01, 0xc0}
	}

	var header, fields []byte
	if isAM {
		header = make([]byte, 60)
		binary.LittleEndian.PutUint32(header, 56)
		copy(header[4:], "Pulse")
		binary.LittleEndian.PutUint16(header[36:], 16384)
		binary.LittleEndian.PutUint16(header[38:], 32767)
		binary.LittleEndian.PutUint16(header[40:], flags)
		fields = header[44:]
	} else {
		header = make([]byte, 56)
		copy(header, "Pulse")
		header[28], header[29] = 32, 64
		binary.LittleEndian.PutUint16(header[30:], flags)
		fields = header[32:]
	}

	binary.LittleEndian.PutUint32(fields, frames)
	binary.LittleEndian.PutUint32(fields[4:], 1)
	binary.LittleEndian.PutUint32(fields[8:], frames)
	binary.LittleEndian.PutUint32(fields[12:], 8363)
	chunk := galaxyTestChunk("SAMP", append(header, bytes.Repeat(value, frames)...), isAM)
	if isAM {
		return galaxyTestRIFF("AS  ", chunk)
	}

	return chunk
}

func galaxyTestInstrument(isAM bool) []byte {
	first, second := galaxyTestSample(isAM, false), galaxyTestSample(isAM, true)
	if isAM {
		header := make([]byte, 326)
		binary.LittleEndian.PutUint32(header, 322)
		header[5], header[38+64] = 1, 1
		copy(header[6:], "Pulse pair")
		vol := header[180:228]
		vol[0], vol[2], vol[3] = 3, 1, 1
		binary.LittleEndian.PutUint16(vol[8:], 32767)
		binary.LittleEndian.PutUint16(vol[10:], 16<<4)
		binary.LittleEndian.PutUint16(vol[12:], 16384)
		binary.LittleEndian.PutUint16(vol[46:], 32)
		header[230], header[278] = 0xff, 0xff
		binary.LittleEndian.PutUint16(header[324:], 2)
		return galaxyTestRIFF("AI  ", galaxyTestChunk("INST", header, true), first, second)
	}

	header := make([]byte, 225)
	header[1], header[30], header[31+64] = 1, 2, 1
	copy(header[2:], "Pulse pair")
	vol := header[158:223]
	vol[0], vol[1], vol[2] = 3, 2, 1
	vol[7], vol[10] = 64, 32
	binary.LittleEndian.PutUint16(vol[8:], 16<<4)
	binary.LittleEndian.PutUint16(header[223:], 32)
	return galaxyTestChunk("INST", bytes.Join([][]byte{header, first, second}, nil), false)
}

func galaxyTestModule(isAM bool) []byte {
	form, loud, soft := "AMFF", byte(64), byte(32)
	if isAM {
		form, loud, soft = "AM  ", 127, 64
	}

	pattern := galaxyTestPattern(0, 3,
		0xe0, 2, 15, 2, 61, loud, 0,
		0x60, 2, 65, soft, 0,
		0x40, 0, 0x80, 0, 0)
	return galaxyTestRIFF(form,
		galaxyTestMain(isAM),
		galaxyTestChunk("ORDR", []byte{0, 0}, isAM),
		galaxyTestChunk("PATT", pattern, isAM),
		galaxyTestInstrument(isAM))
}

func checkGalaxyNotes(t *testing.T, data song.Data) {
	t.Helper()
	loaded := data.(*layout.Song[period.Hertz])
	if inst, _ := loaded.GetInstrument(1, 60); inst != nil {
		t.Fatal("instrument filled an unassigned slot")
	}

	for row, key := range []note.Semitone{60, 64} {
		cell := loaded.Patterns[0][row].(layout.Row[period.Hertz])[0]
		if !cell.HasNote() || cell.GetNote() != note.Normal(key) || !cell.HasInstrument() || cell.Instrument != 2 || !cell.HasVolume() || cell.VolPan != 64>>row {
			t.Fatalf("unexpected event %v on row %d",
				cell,
				row)
		}

		mapped, pitch := loaded.GetInstrument(2, key)
		inst, ok := mapped.(*instrument.Instrument[period.Hertz, itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
		if !ok || pitch != key || inst.SampleRate != 8363 || inst.Static.Volume != 64 || inst.Static.Name != "Pulse" {
			t.Fatalf("incorrect sample for key %d: %+v",
				key,
				mapped)
		}

		pcm := inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
		begin, end, looping := pcm.PlaybackBounds()
		_, pingPong := pcm.Loop.(*loop.PingPong)
		pan, enabled := pcm.Panning.Get()
		if begin != 1 || end != 17 || !looping || pingPong != (row == 1) || !enabled || pan != 128 {
			t.Fatalf("incorrect loop or panning for key %d", key)
		}

		env := pcm.VolEnv
		if !env.Enabled || len(env.Values) != 2 || env.Values[0].Y != 64 || env.Values[1].Pos != 16 || env.Values[1].Y != 32 || !env.Sustain.Enabled() {
			t.Fatalf("unexpected envelope: %+v", env)
		}

		want := []volume.Volume{0.5, -16383.0 / 32768}[row]
		pcm.Sample.Seek(0)
		for frame := range 17 {
			value, err := pcm.Sample.Read()
			if err != nil || value.Channels != 1 || value.Get(0) != want {
				t.Fatalf("key %d frame %d: got %g (%v), want %g",
					key,
					frame,
					value.Get(0),
					err,
					want)
			}
		}

		pcm.Sample.Seek(0)
	}
}

func renderGalaxy(t *testing.T, data song.Data) []mixing.StereoFrame {
	t.Helper()
	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	out := sampler.NewSampler(48000, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{}
	var audio []mixing.StereoFrame
	for tick := range 6 {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		frames := out.Stereo.Frames
		if len(frames) != 960 {
			t.Fatalf("unexpected frames per tick: %d", len(frames))
		}

		last := frames[len(frames)-1]
		if tick == 1 && (last[0] <= 0 || last[1] <= 0) || tick == 3 && (last[0] >= 0 || last[1] >= 0) {
			t.Fatalf("tick %d: wrong sample or silent output: %v",
				tick,
				last)
		}

		audio = append(audio, frames...)
	}

	return audio
}

func TestGalaxyPlayback(t *testing.T) {
	am, amff := galaxyTestModule(true), galaxyTestModule(false)
	var control []mixing.StereoFrame
	for _, test := range []struct {
		name   string
		module []byte
		packed bool
	}{
		{"AM", am, false},
		{"AMFF", amff, false},
		{"J2B-AM", galaxyPack(t, am, "MUSE\xde\xad\xbe\xaf"), true},
		{"J2B-AMFF", galaxyPack(t, amff, "MUSE\xde\xad\xba\xbe"), true},
	} {
		t.Run(test.name, func(t *testing.T) {
			load := Galaxy
			if test.packed {
				load = J2B
			}

			data, err := load(bytes.NewReader(test.module), nil)
			if err != nil {
				t.Fatal(err)
			}

			checkGalaxyNotes(t, data)
			audio := renderGalaxy(t, data)
			if control == nil {
				control = audio
			} else if !slices.Equal(audio, control) {
				t.Fatal("stereo output differs from uncompressed control")
			}
		})
	}
}

func TestGalaxyAMFFSampleSize(t *testing.T) {
	raw := galaxyTestModule(false)
	for _, start := range []int{bytes.Index(raw, []byte("SAMP")), bytes.LastIndex(raw, []byte("SAMP"))} {
		size := raw[start+4:]
		binary.LittleEndian.PutUint32(size, binary.LittleEndian.Uint32(size)+8)
	}

	data, err := Galaxy(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	checkGalaxyNotes(t, data)
}

func TestGalaxyInstrumentRejections(t *testing.T) {
	for _, isAM := range []bool{false, true} {
		raw := galaxyTestModule(isAM)
		inst := bytes.Index(raw, []byte("INST")) + 8
		sample := bytes.Index(raw, []byte("SAMP")) + 8
		bad := map[string]int{"SAMP": sample - 8, "SAMP size": sample - 4, "INST size": inst - 4}
		if isAM {
			bad["AS form"] = sample - 12
			bad["AS size"] = sample - 16
			bad["AM header size"] = inst
			bad["AM sample count"] = inst + 324
			bad["AM sample size"] = sample
			bad["AM frame count"] = sample + 44
		} else {
			bad["AMFF sample count"] = inst + 30
			bad["AMFF frame count"] = sample + 32
		}

		for name, offset := range bad {
			changed := bytes.Clone(raw)
			changed[offset] ^= 0xff
			if _, err := Galaxy(bytes.NewReader(changed), nil); err == nil {
				t.Errorf("accepted invalid %s", name)
			}
		}
	}
}
