package voice

import (
	"sync"
	"testing"

	itPanning "github.com/gotracker/playback/format/it/panning"
	itPeriod "github.com/gotracker/playback/format/it/period"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
	voiceCore "github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/autovibrato"
	"github.com/gotracker/playback/voice/loop"
	"github.com/gotracker/playback/voice/pcm"
)

func makeTestInstrument() instrument.Instrument[period.Linear, itVolume.FineVolume, itVolume.Volume, itPanning.Panning] {
	sample := pcm.NewSampleNative([]volume.Matrix{{StaticMatrix: volume.StaticMatrix{1, 1}, Channels: 2}}, 1, 2)

	return instrument.Instrument[period.Linear, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{
		Static: instrument.StaticValues[period.Linear, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{
			PC:     itPeriod.LinearConverter,
			Volume: itVolume.Volume(32),
			AutoVibrato: autovibrato.AutoVibratoConfig[period.Linear]{
				PC:          itPeriod.LinearConverter,
				FactoryName: "vibrato",
			},
		},
		Inst:       &instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{Sample: sample},
		SampleRate: 8363,
	}
}

type testVoice interface {
	voiceCore.RenderSampler[period.Linear]
	Setup(*instrument.Instrument[period.Linear, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]) error
}

func makeVoice() testVoice {
	cfg := voiceCore.VoiceConfig[period.Linear, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{
		PC:            itPeriod.LinearConverter,
		InitialVolume: itVolume.Volume(32),
		InitialMixing: itVolume.FineVolume(64),
		PanEnabled:    true,
		InitialPan:    itPanning.DefaultPanning,
	}
	return New[period.Linear](cfg).(testVoice)
}

func TestVoiceSetupAndSample(t *testing.T) {
	v := makeVoice()
	inst := makeTestInstrument()

	if err := v.Setup(&inst); err != nil {
		t.Fatalf("voice setup error: %v", err)
	}
	if v.IsDone() {
		t.Fatalf("expected voice active after setup")
	}

	if err := v.Tick(); err != nil {
		t.Fatalf("tick error: %v", err)
	}

	samp := v.GetSample(sampling.Pos{})
	if samp.Channels != 2 {
		t.Fatalf("expected stereo sample, got %d channels", samp.Channels)
	}
	if fv := v.GetFinalVolume(); fv <= 0 {
		t.Fatalf("expected final volume > 0, got %v", fv)
	}
}

func TestConcurrentPastNoteReaders(t *testing.T) {
	inst := makeTestInstrument()
	asset := pcm.NewSample([]byte{10, 20, 30, 40, 50, 60, 70, 80}, 4, 2, pcm.SampleDataFormat8BitSigned)
	inst.Inst = &instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{
		Sample:      asset,
		Loop:        &loop.Normal{Settings: loop.Settings{Begin: 1, End: 4}},
		SustainLoop: &loop.Normal{Settings: loop.Settings{Begin: 0, End: 2}},
	}

	foreground := makeVoice()
	if err := foreground.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	foreground.Attack()
	initial := sampling.Pos{Pos: 1, Frac: .5}
	if err := foreground.SetPos(initial); err != nil {
		t.Fatal(err)
	}

	past := foreground.Clone(true).(testVoice)
	if pos, err := past.GetPos(); err != nil || pos != initial {
		t.Fatalf("past note initial position: %v, %v",
			pos,
			err)
	}

	foreground.Release()
	foreground.Attack()
	var workers sync.WaitGroup
	for idx, current := range []testVoice{foreground, past} {
		if err := current.Tick(); err != nil {
			t.Fatal(err)
		}

		pos := sampling.Pos{Pos: 2 + idx, Frac: .25}
		want := current.GetSample(sampling.Pos{Pos: idx, Frac: .25})
		if want.Get(0) == 0 || want.Get(0) == want.Get(1) {
			t.Fatal("expected distinct stereo data")
		}

		workers.Add(1)
		go func() {
			defer workers.Done()
			for range 1024 {
				if err := current.SetPos(pos); err != nil {
					t.Error(err)
					return
				}

				got, err := current.GetPos()
				if err != nil || got != pos || current.GetSample(got) != want {
					t.Errorf("voice %d lost its own position or sustain state",
						idx)
					return
				}
			}
		}()
	}

	workers.Wait()
	if asset.Tell() != 0 {
		t.Fatal("shared instrument cursor moved")
	}
}

func TestVoiceStopMarksDone(t *testing.T) {
	v := makeVoice()
	inst := makeTestInstrument()

	if err := v.Setup(&inst); err != nil {
		t.Fatalf("voice setup error: %v", err)
	}
	v.Stop()
	if !v.IsDone() {
		t.Fatalf("expected voice to be done after stop")
	}
	if fv := v.GetFinalVolume(); fv != 0 {
		t.Fatalf("expected final volume to be 0 after stop, got %v", fv)
	}
}
