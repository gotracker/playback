package voice

import (
	"context"
	"errors"
	"testing"

	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mPeriod "github.com/gotracker/playback/format/s3m/period"
	s3mSystem "github.com/gotracker/playback/format/s3m/system"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/render"
	voiceCore "github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/loop"
	"github.com/gotracker/playback/voice/pcm"
)

func makeS3MInstrument() instrument.Instrument[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning] {
	sample := pcm.NewSampleNative([]volume.Matrix{{StaticMatrix: volume.StaticMatrix{1, 1}, Channels: 2}}, 1, 2)

	return instrument.Instrument[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]{
		Static: instrument.StaticValues[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]{
			PC:     s3mPeriod.S3MAmigaConverter,
			Volume: s3mVolume.Volume(32),
		},
		Inst:       &instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]{Sample: sample},
		SampleRate: s3mSystem.DefaultC4SampleRate,
	}
}

type s3mTestVoice interface {
	voiceCore.RenderSampler[period.Amiga]
	Setup(*instrument.Instrument[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]) error
}

func makeS3MVoice() s3mTestVoice {
	cfg := voiceCore.VoiceConfig[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]{
		PC:            s3mPeriod.S3MAmigaConverter,
		InitialVolume: s3mVolume.Volume(32),
		InitialMixing: s3mVolume.FineVolume(64),
		PanEnabled:    true,
		InitialPan:    s3mPanning.DefaultPanning,
	}
	return New(cfg).(s3mTestVoice)
}

func TestMODSwapCrossing(t *testing.T) {
	for _, ratio := range []float64{0, 0.25, 44100.0 / 48000, 1, 1.75, 1 << 28} {
		for _, frames := range []int{0, 1, 13, 39} {
			start := sampling.Pos{Pos: 2}
			start.SetPhase(0xabcdef01)
			step := sampling.NewIncrement(ratio)
			current := s3mVoice{swap: &modSampleSwap{boundary: 15}}
			var want sampling.Pos
			cursor := start
			for range frames {
				cursor.Advance(step)
				if cursor.Pos >= current.swap.boundary {
					want = cursor
					break
				}
			}

			current.PrepareSampleSwap(start, step, frames)
			if current.swap.crossing != want {
				t.Fatalf("ratio %g frames %d: got %+v, want %+v",
					ratio,
					frames,
					current.swap.crossing,
					want)
			}
		}
	}
}

func TestS3MBackgroundReuse(t *testing.T) {
	source := makeS3MVoice().(*s3mVoice)
	inst := makeS3MInstrument()
	if err := source.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	previous := source.Clone(true).(*s3mVoice)
	reader := previous.voicer
	if source.CloneBackground(previous) == previous || source.CloneBackground(source) == source {
		t.Fatal("overwrote a live voice")
	}

	previous.Stop()
	source.StartCut()
	clone := source.CloneBackground(previous).(*s3mVoice)
	if clone != previous || clone.voicer != reader || clone.voicer == source.voicer || !clone.Cutting() {
		t.Fatal("expected an independent cut on the recycled sampler")
	}

	clone.Attack()
	if clone.Cutting() || !source.Cutting() {
		t.Fatal("attack callback did not target the background voice")
	}
}

func TestMODSwapClone(t *testing.T) {
	current := makeS3MVoice().(*s3mVoice)
	first, second := makeS3MInstrument(), makeS3MInstrument()
	if err := current.Setup(&first); err != nil {
		t.Fatal(err)
	}

	current.QueueMODSample(&second)
	current.PrepareSampleSwap(sampling.Pos{}, sampling.NewIncrement(1.25), 1)
	clone := current.Clone(true).(*s3mVoice)
	if clone.swap == nil || clone.swap == current.swap || clone.swap.crossing != current.swap.crossing {
		t.Fatal("queued crossing not independently cloned")
	}

	if err := clone.SetPos(clone.swap.crossing); err != nil || clone.inst != &second || clone.swap != nil || current.inst != &first || current.swap == nil {
		t.Fatalf("clone did not commit independently: %v",
			err)
	}
}

func modStreamInstrument(t *testing.T, failure error) modInstrument {
	t.Helper()
	stream, err := pcm.NewStream(4, 2, pcm.StreamConfig{}, func(ctx context.Context, first int, dst []volume.Matrix) error {
		if failure != nil {
			return failure
		}
		<-ctx.Done()
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { stream.Close() })
	if failure != nil && !errors.Is(stream.Prime(t.Context(), 0), failure) {
		t.Fatal("decoder failure was not published")
	}

	inst := makeS3MInstrument()
	data := inst.Inst.(*modPCM)
	data.Sample = stream
	data.Loop = &loop.Normal{Settings: loop.Settings{End: 4}}
	return inst
}

func TestMODSwapStream(t *testing.T) {
	current := makeS3MVoice().(*s3mVoice)
	first, second := makeS3MInstrument(), modStreamInstrument(t, nil)
	if err := current.Setup(&first); err != nil {
		t.Fatal(err)
	}

	var output render.Channel[period.Amiga]
	output.StartVoice(current, nil)
	current.QueueMODSample(&second)
	if output.CanVirtualize(false) || output.CanVirtualize(true) || current.CanRenderParallel() {
		t.Fatal("pending stream must keep reading on the render owner")
	}

	clone := current.Clone(true).(*s3mVoice)
	clone.GetSample(sampling.Pos{Pos: 1})
	if err := clone.SetPos(sampling.Pos{Pos: 2}); err != nil {
		t.Fatal(err)
	}

	if clone.Underruns() != 1 || current.Underruns() != 0 || current.swap.sampler.GetPos().Pos != 0 {
		t.Fatal("clone shared pending reader state")
	}

	third := modStreamInstrument(t, nil)
	clone.QueueMODSample(&third)
	clone.GetSample(sampling.Pos{Pos: 1})
	clone.GetSample(sampling.Pos{Pos: 2})
	before := clone.Underruns()
	clone.GetSample(sampling.Pos{Pos: 3})
	clone.GetSample(sampling.Pos{Pos: 4})
	if before != 3 || clone.Underruns()-before != 2 {
		t.Fatalf("before %d, during swap %d",
			before,
			clone.Underruns())
	}

	if err := clone.SetPos(sampling.Pos{Pos: 5}); err != nil || clone.inst != &third || clone.Underruns()-before != 2 {
		t.Fatalf("after swap: %v, misses %d",
			err,
			clone.Underruns())
	}

	clone.GetSample(sampling.Pos{Pos: 1})
	if clone.Underruns() != 6 {
		t.Fatalf("after next sample: %d",
			clone.Underruns())
	}
}

func TestMODSwapErrors(t *testing.T) {
	outgoing, incoming := errors.New("old stream"), errors.New("new stream")
	first, second := modStreamInstrument(t, outgoing), modStreamInstrument(t, incoming)
	current := makeS3MVoice().(*s3mVoice)
	if err := current.Setup(&first); err != nil {
		t.Fatal(err)
	}

	current.QueueMODSample(&second)
	current.GetSample(sampling.Pos{Pos: 3})
	current.GetSample(sampling.Pos{Pos: 4})
	err := current.SetPos(sampling.Pos{Pos: 5})
	if !errors.Is(err, outgoing) || !errors.Is(err, incoming) || current.Underruns() != 0 {
		t.Fatalf("swap errors: %v, misses: %d",
			err,
			current.Underruns())
	}

	if err := current.SetPos(sampling.Pos{}); err != nil {
		t.Fatalf("repeated stale error: %v",
			err)
	}
}

func BenchmarkPrepareMODSwap(b *testing.B) {
	current := s3mVoice{swap: &modSampleSwap{boundary: 800}}
	start := sampling.Pos{Pos: 2, Frac: 0.375}
	step := sampling.NewIncrement(44100.0 / 48000)
	b.ReportAllocs()
	for b.Loop() {
		current.PrepareSampleSwap(start, step, 960)
	}
}

func TestS3MVoiceSetupAndSample(t *testing.T) {
	v := makeS3MVoice()
	inst := makeS3MInstrument()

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

func TestOPL2NeverVirtual(t *testing.T) {
	current := makeS3MVoice()
	inst := makeS3MInstrument()
	if err := current.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	var output render.Channel[period.Amiga]
	output.StartVoice(current, nil)
	if !output.CanVirtualize(false) {
		t.Fatal("PCM voice should allow cursor-only playback")
	}

	inst.Inst = &instrument.OPL2{}
	if err := current.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	if output.CanVirtualize(false) || output.CanVirtualize(true) {
		t.Fatal("shared chip voice must remain physical under both policies")
	}

	if output.ParallelSource() != nil {
		t.Fatal("shared chip voice must stay on the render owner")
	}
}

func TestS3MVoiceStopMarksDone(t *testing.T) {
	v := makeS3MVoice()
	inst := makeS3MInstrument()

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

func TestS3MVoiceNoteAfterCut(t *testing.T) {
	v := makeS3MVoice()
	inst := makeS3MInstrument()

	// Celestial Fantasia cuts every channel before playing its first note.
	v.Stop()
	if err := v.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	if v.IsDone() || !v.IsActive() || v.GetSample(sampling.Pos{}).Get(0) == 0 {
		t.Fatal("first note after a cut was silent")
	}

	// Retriggering the same instrument skips Setup.
	v.Stop()
	if err := v.Reset(); err != nil {
		t.Fatal(err)
	}

	if v.IsDone() || !v.IsActive() || v.GetSample(sampling.Pos{}).Get(0) == 0 {
		t.Fatal("retrigger after a cut was silent")
	}
}
