package machine

import (
	"bytes"
	"testing"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/output"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/player/sampler"
)

type stereoTestVoice struct {
	errorRenderVoice
	samples int
	ticks   int
}

func (v *stereoTestVoice) GetSample(sampling.Pos) volume.Matrix {
	v.samples++
	return volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{0.3, -0.2}}
}

func (v *stereoTestVoice) Tick() error {
	v.ticks++
	return nil
}

func TestStereoVirtualVoiceAndHardware(t *testing.T) {
	m := machine[stubPeriod, stubGV, stubGV, stubGV, stubPan]{
		globals: globals[stubGV]{
			bpm:   6,
			tempo: 6,
			gv:    0.75,
			mv:    0.5,
		},
		ms: &settings.MachineSettings[stubPeriod, stubGV, stubGV, stubGV, stubPan]{
			PeriodConverter: stubPeriodCalc{},
		},
		songData:       stubSongData{},
		actualOutputs:  make([]render.Channel[stubPeriod], 1),
		virtualOutputs: make([]render.Channel[stubPeriod], 2),
		hardwareSynths: []hardwareSynth{&stubHardwareSynth{}},
	}

	var actual, virtual stereoTestVoice
	m.actualOutputs[0].StartVoice(&actual, nil)
	m.virtualOutputs[1].StartVoice(&virtual, nil)
	var want []byte
	s := sampler.NewSampler(8, 2, 0.75, func(d *output.PremixData) {
		want = (mixing.Mixer{Channels: 2}).Flatten(d.SamplesLen, d.Data, d.MixerVolume, sampling.Format16BitLESigned)
	})
	if err := m.Render(s); err != nil {
		t.Fatal(err)
	}

	var slots []int
	s.Stereo = &mixing.StereoMixer{
		Route: func(slot int, a mixing.StereoMatrix) mixing.StereoMatrix {
			slots = append(slots, slot)
			return a
		},
	}

	if m.Render(s) == nil {
		t.Fatal("expected error with two output modes")
	}

	s.OnGenerate = nil
	if err := m.Render(s); err != nil {
		t.Fatal(err)
	}

	if len(slots) != 2 || slots[0] != 0 || slots[1] != 2 {
		t.Fatalf("wrong slots: %v", slots)
	}

	if actual.ticks != 2 || virtual.ticks != 2 || actual.samples != 16 || virtual.samples != 16 {
		t.Fatal("incorrect software voice lifetime")
	}

	if got := s.Stereo.AppendPCM16LE(nil); !bytes.Equal(got, want) {
		t.Fatalf("hardware-adjusted PCM mismatch: got %v want %v", got, want)
	}

	s.Mixer().Channels = 4
	if m.Render(s) == nil {
		t.Fatal("expected error for non-stereo bus")
	}
}
