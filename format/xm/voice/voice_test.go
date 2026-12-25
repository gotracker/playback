package voice

import (
	"bytes"
	"errors"
	"io"
	"testing"

	xmPanning "github.com/gotracker/playback/format/xm/panning"
	xmPeriod "github.com/gotracker/playback/format/xm/period"
	xmSystem "github.com/gotracker/playback/format/xm/system"
	xmVolume "github.com/gotracker/playback/format/xm/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
	voiceCore "github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/autovibrato"
	"github.com/gotracker/playback/voice/envelope"
	"github.com/gotracker/playback/voice/loop"
	"github.com/gotracker/playback/voice/pcm"
)

func makeXMInstrument() instrument.Instrument[period.Linear, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning] {
	sample := pcm.NewSampleNative([]volume.Matrix{{StaticMatrix: volume.StaticMatrix{1, 1}, Channels: 2}}, 1, 2)

	return instrument.Instrument[period.Linear, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]{
		Static: instrument.StaticValues[period.Linear, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]{
			PC:     xmPeriod.LinearConverter,
			Volume: xmVolume.XmVolume(32),
			AutoVibrato: autovibrato.AutoVibratoConfig[period.Linear]{
				PC:          xmPeriod.LinearConverter,
				FactoryName: "vibrato",
			},
		},
		Inst:       &instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]{Sample: sample},
		SampleRate: xmSystem.DefaultC4SampleRate,
	}
}

type xmTestVoice interface {
	voiceCore.RenderSampler[period.Linear]
	Setup(*instrument.Instrument[period.Linear, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]) error
}

func makeXMVoice() xmTestVoice {
	cfg := voiceCore.VoiceConfig[period.Linear, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]{
		PC:            xmPeriod.LinearConverter,
		InitialVolume: xmVolume.XmVolume(32),
		InitialMixing: xmVolume.DefaultXmMixingVolume,
		PanEnabled:    true,
		InitialPan:    xmPanning.DefaultPanning,
	}
	return New[period.Linear](cfg).(xmTestVoice)
}

func TestXMVoiceSetupAndSample(t *testing.T) {
	v := makeXMVoice()
	inst := makeXMInstrument()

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

func TestXMSilentLoopLifetime(t *testing.T) {
	for _, integer := range []bool{false, true} {
		cfg := voiceCore.VoiceConfig[period.Linear, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]{
			PC: xmPeriod.LinearConverter, IntegerMixer: integer,
		}

		cfg.Vol0Optimization.Enabled = true
		cfg.Vol0Optimization.MaxRowsAt0 = 3
		current := New(cfg).(*xmVoice[period.Linear])
		inst := makeXMInstrument()
		data := inst.Inst.(*instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning])
		data.Sample = pcm.NewSample(make([]byte, 33), 33, 1, pcm.SampleDataFormat8BitSigned)
		data.Loop = &loop.Normal{Settings: loop.Settings{End: 33}}
		if err := current.Setup(&inst); err != nil {
			t.Fatal(err)
		}

		current.Attack()
		for range 3 {
			current.vol0Opt.ObserveVolume(0)
		}

		if current.IsDone() == integer {
			t.Fatalf("integer=%t: unexpected silent loop retirement",
				integer)
		}

		current.Stop()
		if !current.IsDone() {
			t.Fatal("explicit stop did not retire the loop")
		}
	}
}

func TestXMScalarInstrumentAttack(t *testing.T) {
	current := makeXMVoice().(*xmVoice[period.Linear])
	inst := makeXMInstrument()
	inst.Static.VolumeRampUp = 10000
	if err := current.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	current.Attack()
	current.SetSurround(true)
	gain := current.GetFinalVolume()
	if gain <= 0 {
		t.Fatal("expected an audible voice")
	}

	const blockFrames = 960
	const attackFrames = 4800
	for block := range 5 {
		if current.PrepareVolumeRamp(48000, blockFrames, 1, panning.CompatibleFT2) {
			t.Fatal("surround voice used stereo ramp")
		}

		_, stage, ok := current.PrepareBlockVoice()
		if !ok || stage.Before == nil || stage.Gain != 1 {
			t.Fatal("missing scalar attack stage")
		}

		for lane := range 2 {
			var samples [blockFrames]volume.Volume
			for frame := range samples {
				samples[frame] = 1
			}

			stage.Before.ProcessChannel(lane, samples[:])
			for frame, sample := range samples {
				want := gain * volume.Volume(block*blockFrames+frame+1) / attackFrames
				if sample != want {
					t.Fatalf("block %d lane %d frame %d: got %g, want %g",
						block,
						lane,
						frame,
						sample,
						want)
				}
			}
		}
	}

	current.Attack()
	current.SetSurround(false)
	dry := current.voicer.(sampling.SampleStream).GetSample(sampling.Pos{}).Get(0)
	if dry == 0 {
		t.Fatal("expected a nonzero sample before the voice gain")
	}

	current.PrepareVolumeRamp(48000, blockFrames, 1, panning.Default)
	if got, want := current.GetSample(sampling.Pos{}).Get(0), dry*(gain/attackFrames); got != want {
		t.Fatalf("retrigger sample %g, want %g", got, want)
	}

	inst.Static.VolumeRampUp = 0
	current.PrepareVolumeRamp(48000, blockFrames, 1, panning.Default)
	if got, want := current.GetSample(sampling.Pos{}).Get(0), dry*gain; got != want {
		t.Fatalf("zero attack sample %g, want %g", got, want)
	}
}

func TestXMSurroundAttackTransition(t *testing.T) {
	current := makeXMVoice().(*xmVoice[period.Linear])
	inst := makeXMInstrument()
	inst.Static.VolumeRampUp = 10000
	if err := current.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	current.Attack()
	gain := current.GetFinalVolume()
	current.PrepareVolumeRamp(48000, 960, 1, panning.CompatibleFT2)
	current.SetSurround(true)
	current.PrepareVolumeRamp(48000, 960, 1, panning.CompatibleFT2)
	if got, want := current.scalar.next(0), gain*961/4800; got < want-1e-6 || got > want+1e-6 {
		t.Fatalf("first surround frame %g, want %g", got, want)
	}

	current.SetSurround(false)
	current.PrepareVolumeRamp(48000, 2880, 1, panning.CompatibleFT2)
	if length := current.StereoGainRamp().Length(); length != 2880 {
		t.Fatalf("resumed stereo ramp length %d, want 2880", length)
	}

	current.SetSurround(true)
	current.PrepareVolumeRamp(48000, 960, 1, panning.CompatibleFT2)
	current.SetSurround(false)
	current.PrepareVolumeRamp(48000, 960, 1, panning.CompatibleFT2)
	if length := current.StereoGainRamp().Length(); length != 0 {
		t.Fatalf("completed attack restarted for %d frames", length)
	}
}

func TestXMCutAcrossShortBlocks(t *testing.T) {
	current := makeXMVoice().(*xmVoice[period.Linear])
	inst := makeXMInstrument()
	if err := current.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	current.Attack()
	current.PrepareVolumeRamp(44100, 64, 1, panning.Compatible)
	past := current.CloneBackground(nil).(*xmVoice[period.Linear])
	if !past.BeginCutRamp() {
		t.Fatal("could not start cut")
	}

	for block, end := range []int{0, 0, 10} {
		past.PrepareVolumeRamp(44100, 16, 1, panning.Compatible)
		if got := past.CutFrame(); got != end {
			t.Fatalf("block %d: cut frame %d, want %d",
				block,
				got,
				end)
		}

		if err := past.Tick(); err != nil || past.IsDone() != (end != 0) {
			t.Fatalf("block %d: done %t, err %v",
				block,
				past.IsDone(),
				err)
		}
	}

	source := past.voicer
	if next := current.CloneBackground(past); next != past || past.voicer != source || past.IsDone() || current.IsDone() {
		t.Fatal("retired cut slot or sampler not reused independently")
	}
}

func TestXMStreamDecoderFailure(t *testing.T) {
	stream, err := pcm.NewPCMStream(bytes.NewReader(nil), 4, 2, pcm.SampleDataFormat16BitLESigned, pcm.StreamConfig{})
	if err != nil {
		t.Fatal(err)
	}

	defer stream.Close()
	if err := stream.Prime(t.Context(), 0); !errors.Is(err, io.EOF) {
		t.Fatalf("missing source: %v",
			err)
	}

	inst := makeXMInstrument()
	inst.Inst.(*instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]).Sample = stream
	current := makeXMVoice()
	if err := current.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	if frame := current.GetSample(sampling.Pos{}); frame != (volume.Matrix{Channels: 2}) {
		t.Fatalf("failed sample: %v",
			frame)
	}

	if err := current.SetPos(sampling.Pos{Pos: 1}); !errors.Is(err, io.EOF) {
		t.Fatalf("cursor commit: %v",
			err)
	}
}

func TestXMPanbrelloAfterEnvelope(t *testing.T) {
	inst := makeXMInstrument()
	payload := inst.Inst.(*instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning])
	payload.PanEnv = envelope.Envelope[xmPanning.Panning]{
		Enabled: true,
		Length:  6,
		Values: []envelope.Point[xmPanning.Panning]{
			{Length: 6, Y: 192},
			{Pos: 6, Y: 192},
		},
	}

	current := makeXMVoice().(*xmVoice[period.Linear])
	if err := current.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	current.Attack()
	base := xmPanning.PanningToXm(current.GetFinalPan())
	if err := current.SetPanDelta(32); err != nil {
		t.Fatal(err)
	}

	if got := xmPanning.PanningToXm(current.GetFinalPan()); base == 128 || got != base+32 {
		t.Fatalf("envelope pan %d, modulated pan %d",
			base,
			got)
	}
}

func TestXMPanSustain(t *testing.T) {
	for _, test := range []struct {
		release, loopEnd int
		want             []int
	}{
		{1, 0, []int{0, 1, 2, 3, 4, 5, 6, 6}},
		{4, 0, []int{0, 1, 2, 2, 2, 2, 2, 2}},
		{3, 2, []int{0, 1, 0, 1, 2, 3, 4, 5}},
		{1, 4, []int{0, 1, 2, 3, 0, 1, 2, 3}},
	} {
		inst := makeXMInstrument()
		payload := inst.Inst.(*instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning])
		payload.PanEnv = envelope.Envelope[xmPanning.Panning]{Enabled: true, Length: 6,
			Values: []envelope.Point[xmPanning.Panning]{
				{Length: 6, Y: 128},
				{Pos: 6, Y: 188},
			},
			Sustain: &loop.Normal{Settings: loop.Settings{Begin: 2, End: 3}},
		}

		if test.loopEnd != 0 {
			payload.PanEnv.Loop = &loop.Normal{Settings: loop.Settings{End: test.loopEnd}}
		}

		current := makeXMVoice().(*xmVoice[period.Linear])
		if err := current.Setup(&inst); err != nil {
			t.Fatal(err)
		}

		current.Attack()
		for tick, want := range test.want {
			if tick == test.release {
				current.Release()
			}

			if current.GetPanEnvelopePosition() != want || int(current.GetCurrentPanEnvelope()) != 128+10*want {
				t.Fatalf("release %d loop %d tick %d: position %d value %d",
					test.release,
					test.loopEnd,
					tick,
					current.GetPanEnvelopePosition(),
					current.GetCurrentPanEnvelope())
			}

			if err := current.Tick(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestXMVoiceStopMarksDone(t *testing.T) {
	v := makeXMVoice()
	inst := makeXMInstrument()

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
