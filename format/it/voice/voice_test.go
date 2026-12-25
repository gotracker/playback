package voice

import (
	"math"
	"math/rand/v2"
	"sync"
	"testing"

	"github.com/gotracker/playback/filter"
	itPanning "github.com/gotracker/playback/format/it/panning"
	itPeriod "github.com/gotracker/playback/format/it/period"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/render"
	voiceCore "github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/autovibrato"
	"github.com/gotracker/playback/voice/envelope"
	"github.com/gotracker/playback/voice/fadeout"
	"github.com/gotracker/playback/voice/loop"
	"github.com/gotracker/playback/voice/mixer"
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

func TestITMicroTuningTargets(t *testing.T) {
	inst := makeTestInstrument()
	current := makeVoice().(*itVoice[period.Linear])
	if err := current.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	for _, target := range []int{-32768, 32767, 0, -1} {
		for left := 6; left > 0; left-- {
			current.SetMicroTuning(target, 12, left)
			if left > 1 && target != -1 && current.microTuning == target {
				t.Fatal("reached target early", target, left)
			}
		}

		if current.microTuning != target || current.tuningRatio != math.Exp2(float64(target)/32768) {
			t.Fatal("inexact final tuning", target, current.microTuning, current.tuningRatio)
		}
	}

	if err := current.Reset(); err != nil || current.microTuning != 0 || current.tuningRatio != 0 {
		t.Fatal("new note retained tuning", err, current.microTuning, current.tuningRatio)
	}
}

func TestITInstrumentAttackChange(t *testing.T) {
	current := makeVoice().(*itVoice[period.Linear])
	for _, timing := range []struct {
		attack uint16
		length int
	}{{1000, 480}, {101, 48}, {0, 17}} {
		inst := makeTestInstrument()
		inst.Static.VolumeRampUp = timing.attack
		if err := current.Setup(&inst); err != nil {
			t.Fatal(err)
		}

		current.Attack()
		current.PrepareVolumeRamp(48000, 8, 1, panning.CompatibleFT2)
		if got := current.gain.stereo.Length(); got != timing.length {
			t.Fatal("instrument attack length", timing, got)
		}
	}
}

func TestITScalarInstrumentAttack(t *testing.T) {
	const (
		rate         = 48000
		tickFrames   = 960
		attackFrames = 4800
	)

	inst := makeTestInstrument()
	inst.Static.VolumeRampUp = 10000
	current := makeVoice().(*itVoice[period.Linear])
	if err := current.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	current.Attack()
	current.surround = true
	current.finalVol = 1
	for tick := range attackFrames / tickFrames {
		if current.PrepareVolumeRamp(rate, tickFrames, 1, panning.Compatible) {
			t.Fatal("surround voice unexpectedly used the stereo ramp")
		}

		for lane := range 2 {
			for frame := range tickFrames {
				elapsed := tick*tickFrames + frame + 1
				want := volume.Volume(elapsed) / attackFrames
				if got := current.gain.next(lane); math.Abs(float64(got-want)) > 1e-6 {
					t.Fatalf("lane %d frame %d: gain %v, want %v",
						lane,
						elapsed,
						got,
						want)
				}
			}
		}
	}

	if current.gain.target != 1 {
		t.Fatal("attack did not reach full gain")
	}

	current.finalVol = 2
	current.PrepareVolumeRamp(rate, tickFrames, 1, panning.Compatible)
	current.finalVol = 0
	current.PrepareVolumeRamp(rate, tickFrames, 1, panning.Compatible)
	if current.gain.start != 1.2 || current.gain.target != 0 || current.gain.attackLeft != 0 {
		t.Fatal("changed destination did not cancel the attack at its current level")
	}
}

func TestITSurroundAttackTransition(t *testing.T) {
	inst := makeTestInstrument()
	inst.Static.VolumeRampUp = 10000
	current := makeVoice().(*itVoice[period.Linear])
	if err := current.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	current.Attack()
	current.finalVol = 1
	current.PrepareVolumeRamp(48000, 960, 1, panning.Compatible)
	current.surround = true
	current.PrepareVolumeRamp(48000, 960, 1, panning.Compatible)
	if got := current.gain.next(0); math.Abs(float64(got)-961.0/4800) > 1e-6 {
		t.Fatalf("surround started at %g, want frame 961 of 4800", got)
	}

	current.surround = false
	current.PrepareVolumeRamp(48000, 960, 1, panning.Compatible)
	if length := current.gain.stereo.Length(); length != 2880 {
		t.Fatalf("resumed stereo ramp length %d, want 2880", length)
	}

	current.surround = true
	current.PrepareVolumeRamp(48000, 1920, 1, panning.Compatible)
	if got := current.gain.next(0); math.Abs(float64(got)-2881.0/4800) > 1e-6 || current.gain.target != 1 {
		t.Fatalf("second surround transition: first %g, end %g", got, current.gain.target)
	}
}

func TestITSilentEnvelopeEnd(t *testing.T) {
	inst := makeTestInstrument()
	data := inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
	data.VolEnv = envelope.Envelope[itVolume.Volume]{Enabled: true, Length: 1, Values: []envelope.Point[itVolume.Volume]{{Y: 64, Length: 1}, {Pos: 1, Y: 0}}}
	current := makeVoice().(*itVoice[period.Linear])
	if err := current.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	current.Attack()
	current.PrepareVolumeRamp(44100, 512, 1, panning.Compatible)
	if err := current.Tick(); err != nil {
		t.Fatal(err)
	}

	current.PrepareVolumeRamp(44100, 512, 1, panning.Compatible)
	if !current.volEnv.AtFinalTick() || current.GetFinalVolume() != 0 || current.gain.stereo.Length() != 42 || current.cutRamp {
		t.Fatal("a natural envelope end should ramp to zero without a sample cut")
	}
}

func TestITShortCutRamp(t *testing.T) {
	inst := makeTestInstrument()
	current := makeVoice().(*itVoice[period.Linear])
	if err := current.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	current.Attack()
	current.PrepareVolumeRamp(44100, 32, 1, panning.Compatible)
	if !current.BeginCutRamp() {
		t.Fatal("expected audible note")
	}

	for tick := range 3 {
		current.PrepareVolumeRamp(44100, 16, 1, panning.Compatible)
		if current.GetSample(sampling.Pos{}).Get(0) == 0 || current.gain.stereo.Length() != 42-16*tick {
			t.Fatalf("tick %d: release truncated or restarted",
				tick)
		}

		if err := current.Tick(); err != nil || current.IsDone() != (tick == 2) {
			t.Fatalf("tick %d: unexpected voice retirement: %v",
				tick,
				err)
		}
	}
}

func TestITSampleLifetime(t *testing.T) {
	newVoice := func(whole, sustain loop.Loop) *itVoice[period.Linear] {
		inst := makeTestInstrument()
		data := inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
		data.Sample = pcm.NewSample([]byte{8, 16, 24, 32, 40, 48, 56, 64}, 8, 1, pcm.SampleDataFormat8BitSigned)
		data.Loop, data.SustainLoop = whole, sustain
		data.FadeOut = fadeout.Settings{Mode: fadeout.ModeAlwaysActive, Amount: 0.125}
		current := makeVoice().(*itVoice[period.Linear])
		if err := current.Setup(&inst); err != nil {
			t.Fatal(err)
		}

		if err := current.SetPeriod(itPeriod.LinearConverter.GetPeriod(note.Normal(60))); err != nil {
			t.Fatal(err)
		}

		current.Attack()
		return current
	}

	ended := newVoice(nil, nil)
	if err := voiceCore.AdvanceAndTick[period.Linear](ended, itPeriod.LinearConverter, mixer.Details{SampleRate: 8363, Samples: 8}); err != nil || !ended.IsDone() {
		t.Fatalf("virtual sample did not retire at its physical end: %v",
			err)
	}

	ended.SetPos(sampling.Pos{})
	ended.Attack()
	if ended.IsDone() || ended.GetSample(sampling.Pos{}).Get(0) == 0 {
		t.Fatal("virtual completion prevented a new attack")
	}

	forward := &loop.Normal{Settings: loop.Settings{Begin: 2, End: 6}}
	bounce := loop.NewLoop(loop.ModeITPingPong, forward.Settings)
	virtual := newVoice(nil, bounce)
	for _, count := range []int{6, 1, 3, 59997} {
		if err := voiceCore.AdvanceAndTick[period.Linear](virtual, itPeriod.LinearConverter, mixer.Details{SampleRate: 8363, Samples: count}); err != nil {
			t.Fatal(err)
		}
	}

	virtual.Release()
	if pos, err := virtual.GetPos(); err != nil || pos != (sampling.Pos{Pos: 3}) {
		t.Fatalf("reverse virtual release: %v %v",
			pos,
			err)
	}

	for _, scenario := range []struct {
		held, whole loop.Loop
		start, want sampling.Pos
	}{
		{forward, nil, sampling.Pos{Pos: 40005, Frac: 0.25}, sampling.Pos{Pos: 5, Frac: 0.25}},
		{forward, &loop.Normal{Settings: loop.Settings{Begin: 3, End: 7}}, sampling.Pos{Pos: 40005, Frac: 0.25}, sampling.Pos{Pos: 5, Frac: 0.25}},
		{forward, &loop.Normal{Settings: loop.Settings{Begin: 1, End: 4}}, sampling.Pos{Pos: 40005, Frac: 0.25}, sampling.Pos{Pos: 2, Frac: 0.25}},
		{bounce, nil, sampling.Pos{Pos: 60006, Frac: 0.25}, sampling.Pos{Pos: 3, Frac: 0.75}},
	} {
		current := newVoice(scenario.whole, scenario.held)
		current.SetPos(scenario.start)
		current.Release()
		if got, err := current.GetPos(); err != nil || got != scenario.want {
			t.Fatalf("%v release got %v %v want %v", scenario.start, got, err, scenario.want)
		}

		if current.GetSample(scenario.want).Get(0) <= 0 {
			t.Fatal("release lost physical sample")
		}

		current.SetPos(sampling.Pos{Pos: 8})
		if current.IsDone() != (scenario.whole == nil) {
			t.Fatal("wrong release tail lifetime")
		}
	}

	for _, sustain := range []bool{false, true} {
		var whole, held loop.Loop = forward, nil
		if sustain {
			whole, held = nil, forward
		}

		live := newVoice(whole, held)
		for _, count := range []int{359, 1, 39645} {
			if err := voiceCore.AdvanceAndTick[period.Linear](live, itPeriod.LinearConverter, mixer.Details{SampleRate: 8363, Samples: count}); err != nil {
				t.Fatal(err)
			}
		}

		past := live.Clone(true).(*itVoice[period.Linear])
		released := live.Clone(true).(*itVoice[period.Linear])
		released.Release()
		if pos, _ := released.GetPos(); sustain && pos.Pos != 5 || !sustain && pos.Pos != 40005 {
			t.Fatalf("sustain %t after virtual release: %v",
				sustain,
				pos)
		}

		cut := live.Clone(true)
		cut.Stop()
		if !cut.IsDone() || live.IsDone() {
			t.Fatal("cut changed another voice")
		}

		for _, current := range []*itVoice[period.Linear]{live, past} {
			current.Fadeout()
			first := current.GetSample(sampling.Pos{Pos: 40005}).Get(0)
			for tick := range 8 {
				pos := sampling.Pos{Pos: 40005 + 4*tick}
				current.SetPos(pos)
				got := current.GetSample(pos).Get(0)
				if current.IsDone() || first <= 0 || got != first*volume.Volume(8-tick)/8 {
					t.Fatalf("sustain=%t fade tick %d got %v first %v",
						sustain,
						tick,
						got,
						first)
				}

				if err := current.Tick(); err != nil {
					t.Fatal(err)
				}
			}

			if !current.IsDone() || current.GetFinalVolume() != 0 {
				t.Fatal("fade remained alive")
			}
		}
	}
}

func TestITFadeActivation(t *testing.T) {
	current := makeVoice().(*itVoice[period.Linear])
	for _, test := range []struct {
		name                                string
		enabled, looping, release, explicit bool
		end                                 itVolume.Volume
	}{
		{"held", false, false, false, false, 64},
		{"release", false, false, true, false, 64},
		{"loop", true, true, true, false, 64},
		{"tail", true, false, true, false, 32},
		{"fade", true, false, false, true, 64},
		{"held-end", true, false, false, false, 32},
		{"silent", true, false, false, false, 0},
	} {
		inst := makeTestInstrument()
		payload := inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
		payload.FadeOut = fadeout.Settings{Mode: fadeout.ModeAlwaysActive, Amount: 0.125}
		payload.VolEnvFinishFadesOut = true
		payload.VolEnv = envelope.Envelope[itVolume.Volume]{Enabled: test.enabled, Length: 2, Values: []envelope.Point[itVolume.Volume]{{Length: 2, Y: 64}, {Pos: 2, Y: test.end}}}
		if test.looping {
			payload.VolEnv.Loop = &loop.Normal{Settings: loop.Settings{End: 3}}
		}

		if err := current.Setup(&inst); err != nil {
			t.Fatal(err)
		}

		current.Attack()
		past := current.Clone(true).(*itVoice[period.Linear])
		past.integerMixer = true
		past.Fadeout()
		if err := past.RefreshFinal(); err != nil {
			t.Fatal(err)
		}

		if got, want := past.GetFinalVolume(), current.GetFinalVolume()*0.875; got != want || past.GetFadeoutVolume() != 1 {
			t.Fatalf("%s: first fade gain %g, want %g before cursor advance",
				test.name,
				got,
				want)
		}

		if err := past.Tick(); err != nil {
			t.Fatal(err)
		}

		if past.GetFadeoutVolume() != 0.875 || current.IsFadeout() || current.GetFadeoutVolume() != 1 {
			t.Fatalf("%s: clone changed held fade",
				test.name)
		}

		if test.release {
			current.Release()
		}

		if test.explicit {
			current.Fadeout()
		}

		immediate := test.explicit || test.release && (!test.enabled || test.looping)
		for tick := range 4 {
			if err := current.Tick(); err != nil {
				t.Fatal(err)
			}

			if test.end == 0 && tick >= 2 {
				if !current.IsDone() || current.GetFinalVolume() != 0 {
					t.Fatal("silent IT endpoint stayed active")
				}

				continue
			}

			want := volume.Volume(1)
			if immediate {
				want -= volume.Volume(tick+1) / 8
			} else if test.enabled && tick >= 3 {
				want -= volume.Volume(tick-2) / 8
			}

			if current.GetFadeoutVolume() != want {
				t.Fatalf("%s tick %d fade %v, want %v",
					test.name,
					tick,
					current.GetFadeoutVolume(),
					want)
			}

			if test.enabled && !test.looping && tick >= 1 && current.GetCurrentVolumeEnvelope() != test.end {
				t.Fatalf("%s changed endpoint",
					test.name)
			}
		}
	}
}

func TestITEnvelopePause(t *testing.T) {
	for _, filterMode := range []bool{false, true} {
		inst := makeTestInstrument()
		data := inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
		data.PitchFiltMode = filterMode
		data.PitchFiltEnv = envelope.Envelope[int8]{
			Enabled: true,
			Length:  4,
			Values: []envelope.Point[int8]{
				{Y: 4, Length: 4},
				{Pos: 4, Y: 20},
			},
		}

		data.PanEnv = envelope.Envelope[itPanning.Panning]{
			Enabled: true,
			Length:  4,
			Values: []envelope.Point[itPanning.Panning]{
				{Y: 64, Length: 4},
				{Pos: 4, Y: 192},
			},
		}

		current := makeVoice().(*itVoice[period.Linear])
		if err := current.Setup(&inst); err != nil {
			t.Fatal(err)
		}

		current.Attack()
		for tick, want := range []int{4, 8, 8, 8, 12} {
			if tick == 2 || tick == 4 {
				if err := current.EnablePitchEnvelope(tick == 4); err != nil {
					t.Fatal(err)
				}

				if err := current.EnablePanEnvelope(tick == 4); err != nil {
					t.Fatal(err)
				}
			}

			got := -int(current.GetCurrentPitchEnvelope())
			if filterMode {
				if got != 0 || current.IsPitchEnvelopeEnabled() {
					t.Fatal("filter envelope changed pitch")
				}

				got = int(current.GetCurrentFilterEnvelope()) - 32
			}

			if got != want || current.GetCurrentPanEnvelope() != itPanning.Panning(32+want*8) {
				t.Fatalf("filter=%v tick %d: envelope %d, pan %d",
					filterMode,
					tick,
					got,
					current.GetCurrentPanEnvelope())
			}

			if err := current.Tick(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestITLowPitchEnvelope(t *testing.T) {
	inst := makeTestInstrument()
	inst.SampleRate = 13488
	current := makeVoice().(*itVoice[period.Linear])
	if err := current.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	base := itPeriod.LinearConverter.GetPeriod(note.Normal(12))
	current.pitchEnv.Setup(envelope.Envelope[int8]{Enabled: true, Values: []envelope.Point[int8]{{Y: -32}}}, 8)
	shifted, ratio := current.applyPitchEnvelope(base)
	got := itPeriod.LinearConverter.GetSamplerAdd(shifted, inst.SampleRate, 1) * ratio
	if shifted.IsInvalid() || math.Abs(got-335) > 1e-6 {
		t.Fatalf("low envelope: period %v, frequency %v, want 335 Hz",
			shifted,
			got)
	}
}

func TestITAmigaEnvelopeBounds(t *testing.T) {
	for _, test := range []struct {
		pc         period.PeriodConverter[period.Amiga]
		base, want period.Amiga
	}{
		{itPeriod.AmigaConverter, 60000, math.MaxUint16},
		{itPeriod.LegacyLinearConverter{}, 80000, 160000},
		{itPeriod.LegacyLinearConverter{ModPlug: true}, math.MaxInt32, math.MaxInt32},
	} {
		current := New[period.Amiga](voiceCore.VoiceConfig[period.Amiga, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{PC: test.pc}).(*itVoice[period.Amiga])
		current.pitchEnv.Setup(envelope.Envelope[int8]{Enabled: true, Values: []envelope.Point[int8]{{Y: -24}}}, 8)
		if got, _ := current.applyPitchEnvelope(test.base); got != test.want {
			t.Errorf("%T envelope on %d: got %d, want %d",
				test.pc,
				test.base,
				got,
				test.want)
		}
	}
}

func TestITPitchEnvelope(t *testing.T) {
	for _, key := range []note.Normal{36, 60} {
		for _, level := range []int8{-32, -24, -3, 0, 3, 24, 32} {
			for _, filterMode := range []bool{false, true} {
				env := envelope.Envelope[int8]{Enabled: true, Values: []envelope.Point[int8]{{Y: level}}}
				linear := itVoice[period.Linear]{pitchAndFilterEnvShared: true, filterEnvActive: filterMode, shiftPitch: pitchEnvelopeFor[period.Linear](itPeriod.LinearConverter)}
				amiga := itVoice[period.Amiga]{pitchAndFilterEnvShared: true, filterEnvActive: filterMode, shiftPitch: pitchEnvelopeFor(itPeriod.AmigaConverter)}
				hertz := itVoice[period.Hertz]{pitchAndFilterEnvShared: true, filterEnvActive: filterMode, shiftPitch: pitchEnvelopeFor[period.Hertz](itPeriod.HertzConverter{})}
				linear.pitchEnv.Setup(env, 8)
				amiga.pitchEnv.Setup(env, 8)
				hertz.pitchEnv.Setup(env, 8)
				steps := min(max(int(level)*8, -255), 255)
				if filterMode {
					steps = 0
				}

				want := math.Exp2(float64(steps) / 192)
				hz := itPeriod.HertzConverter{}.GetPeriodAtRate(key, 22050)
				if shifted, _ := hertz.applyPitchEnvelope(hz); shifted != period.Hertz(int64(hz)*int64(math.Round(want*65536))>>16) {
					t.Fatalf("%d Hz pitch envelope %d: got %d Hz",
						hz,
						steps,
						shifted)
				}

				root := itPeriod.LinearConverter.GetPeriod(key)
				adjusted, ratio := linear.applyPitchEnvelope(root)
				got := ratio * float64(itPeriod.LinearConverter.GetFrequency(adjusted)) / float64(itPeriod.LinearConverter.GetFrequency(root))
				base := itPeriod.AmigaConverter.GetPeriod(key)
				shifted, _ := amiga.applyPitchEnvelope(base)
				if math.Abs(got-want) > 1e-5 || math.Abs(float64(shifted)-float64(base)/want) > 1 || steps == 0 && shifted != base {
					t.Fatalf("key=%v value=%d filter=%t ratio=%f period=%d from %d want %f",
						key,
						level,
						filterMode,
						got,
						shifted,
						base,
						want)
				}
			}
		}
	}
}

func TestITBackgroundReuse(t *testing.T) {
	inst := makeTestInstrument()
	inst.Static.VoiceFilter = filter.Info{Name: "itresonant", Params: filter.ITResonantFilterParams{Cutoff: 0xc0, Resonance: 0xa0}}
	current := makeVoice().(*itVoice[period.Linear])
	if err := current.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	current.SetPeriod(itPeriod.LinearConverter.GetPeriod(note.Normal(60)))
	current.Attack()
	current.SetPlaybackRate(48000)
	current.GetSample(sampling.Pos{})
	past := current.CloneBackground(nil).(*itVoice[period.Linear])
	if current.CloneBackground(past) == past || current.CloneBackground(current) == current {
		t.Fatal("reused an active voice")
	}

	previousSampler, previousFilter := past.voicer, past.voiceFilter
	if previousSampler == current.voicer || previousFilter == nil || previousFilter == current.voiceFilter {
		t.Fatal("shared sample or filter state")
	}

	replace := func() {
		past.Stop()
		if current.CloneBackground(past) != past || past.voicer != previousSampler || past.voiceFilter != previousFilter {
			t.Fatal("stopped voice storage was not reused")
		}

		past.Release()
		past.SetPos(sampling.Pos{Pos: 1})
		past.GetSample(sampling.Pos{})
	}

	if allocs := testing.AllocsPerRun(100, replace); allocs != 0 {
		t.Fatalf("%g allocations per warmed replacement",
			allocs)
	}

	if pos, err := current.GetPos(); err != nil || pos.Pos != 0 || current.IsKeyFadeout() {
		t.Fatal("replacement modified the foreground voice", pos, err)
	}

	past.Stop()
	current.CloneBackground(past)
	if past.IsDone() || past.GetSample(sampling.Pos{}) != current.GetSample(sampling.Pos{}) {
		t.Fatal("replacement failed to restore the current sample and filter history")
	}
}

func TestITAutoVibratoClone(t *testing.T) {
	inst := makeTestInstrument()
	auto := &inst.Static.AutoVibrato
	auto.Enabled, auto.Depth, auto.Sweep, auto.Rate = true, 22, 191, 11
	newNote := func() *itVoice[period.Linear] {
		current := makeVoice().(*itVoice[period.Linear])
		if err := current.Setup(&inst); err != nil {
			t.Fatal(err)
		}

		current.SetPeriod(period.Linear{Finetune: 4096})
		current.Attack()
		return current
	}

	active, control := newNote(), newNote()
	for range 13 {
		active.Tick()
		control.Tick()
	}

	past := active.Clone(true).(*itVoice[period.Linear])
	active.Attack()
	fresh := newNote()
	different := false
	for tick := range 32 {
		if tick == 5 {
			past.Release()
		}

		if past.finalPeriod != control.finalPeriod || past.SamplePitchRatio() != control.SamplePitchRatio() || active.finalPeriod != fresh.finalPeriod {
			t.Fatalf("tick %d: past=%v control=%v new=%v fresh=%v",
				tick,
				past.finalPeriod,
				control.finalPeriod,
				active.finalPeriod,
				fresh.finalPeriod)
		}

		different = different || past.finalPeriod != active.finalPeriod
		for _, current := range []*itVoice[period.Linear]{past, control, active, fresh} {
			if err := current.Tick(); err != nil {
				t.Fatal(err)
			}
		}
	}

	if !different {
		t.Fatal("outgoing voice restarted with incoming sweep")
	}

	previous := active.vibratoRandom
	if err := past.autoVibrato.Reset(); err != nil {
		t.Fatal(err)
	}

	if active.vibratoRandom != previous || past.initialRandom != active.initialRandom || past.vibratoRandom == previous {
		t.Fatal("resetting a cloned oscillator must advance only its own seed generator")
	}
}

func TestITHertzAutoVibrato(t *testing.T) {
	pc := itPeriod.HertzConverter{}
	inst := instrument.Instrument[period.Hertz, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{
		SampleRate: 22050,
		Inst:       makeTestInstrument().Inst,
	}

	inst.Static.PC = pc
	inst.Static.AutoVibrato = autovibrato.AutoVibratoConfig[period.Hertz]{PC: pc, Enabled: true, WaveformSelection: 2, Depth: 7, Rate: 1, Sweep: 255}
	current := New[period.Hertz](voiceCore.VoiceConfig[period.Hertz, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{PC: pc, InitialVolume: 32, InitialMixing: 64}).(*itVoice[period.Hertz])
	if err := current.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	current.SetPeriod(pc.GetPeriodAtRate(note.Normal(69), inst.SampleRate))
	current.Attack()
	for tick, ratio := range []int64{65536, 65595, 65654, 65714, 65773} {
		units := 37083 * ratio >> 12
		want := sampling.NewIncrement(float64(units) / (16 * 48000))
		_, got, err := voiceCore.PrepareSample[period.Hertz](current, pc, mixer.Details{SampleRate: 48000, Samples: 1})
		if err != nil || got != want || current.GetPeriod() != 37083 {
			t.Fatalf("tick %d: step %d want %d base %d (%v)",
				tick,
				got,
				want,
				current.GetPeriod(),
				err)
		}

		if err := current.Tick(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestITAutoVibratoIncrement(t *testing.T) {
	inst := instrument.Instrument[period.Amiga, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{
		SampleRate: 8363,
		Inst:       makeTestInstrument().Inst,
	}

	inst.Static.PC = itPeriod.AmigaConverter
	inst.Static.AutoVibrato = autovibrato.AutoVibratoConfig[period.Amiga]{PC: inst.Static.PC, Enabled: true, WaveformSelection: 2, Depth: 7, Rate: 1, Sweep: 255}
	current := New[period.Amiga](voiceCore.VoiceConfig[period.Amiga, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{PC: inst.Static.PC, InitialVolume: 32, InitialMixing: 64}).(*itVoice[period.Amiga])
	if err := current.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	current.SetPeriod(428)
	current.Attack()
	for tick, fine := range []int64{65536, 65477, 65418, 65359, 65536, 65477, 65418, 65359} {
		base := int64(428 * 256)
		fixed := base * fine >> 16
		if tick >= 4 {
			fixed += (base * 65300 >> 16) - base
		}

		want := sampling.NewIncrement(float64(base) / float64(fixed))
		_, got, err := voiceCore.PrepareSample[period.Amiga](current, inst.Static.PC, mixer.Details{SampleRate: 8363, Samples: 1})
		if err != nil || got != want || current.GetPeriod() != 428 {
			t.Fatalf("tick %d: step %d want %d base %d (%v)",
				tick,
				got,
				want,
				current.GetPeriod(),
				err)
		}

		if err := current.Tick(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestITPanEnvelopeSteps(t *testing.T) {
	inst := makeTestInstrument()
	data := inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
	data.PanEnv = envelope.Envelope[itPanning.Panning]{
		Enabled: true,
		Length:  8,
		Values: []envelope.Point[itPanning.Panning]{
			{Y: 128, Length: 4},
			{Pos: 4, Y: 124, Length: 4},
			{Pos: 8, Y: 128},
		},
	}

	current := makeVoice().(*itVoice[period.Linear])
	if err := current.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	current.Attack()
	for tick, want := range []itPanning.Panning{128, 128, 128, 124, 124, 124, 128, 128, 128} {
		if got := current.GetCurrentPanEnvelope(); got != want {
			t.Fatalf("tick %d: got %d, want %d",
				tick,
				got,
				want)
		}

		current.panEnv.Advance()
	}
}

func TestITPanbrelloEnvelope(t *testing.T) {
	for _, point := range []itPanning.Panning{128, 192} {
		inst := makeTestInstrument()
		data := inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
		data.PanEnv = envelope.Envelope[itPanning.Panning]{Enabled: true, Length: 4, Values: []envelope.Point[itPanning.Panning]{{Y: point, Length: 4}, {Pos: 4, Y: point}}}
		current := makeVoice().(*itVoice[period.Linear])
		if err := current.Setup(&inst); err != nil {
			t.Fatal(err)
		}

		current.Attack()
		for _, base := range []itPanning.Panning{8, 128, 248} {
			current.SetPan(base)
			current.SetPanDelta(0)
			current.RefreshFinal()
			plain := current.GetFinalPan()
			current.SetPanDelta(48)
			current.RefreshFinal()
			with := current.GetFinalPan()
			past := current.Clone(true).(*itVoice[period.Linear])
			if past.GetPanDelta() != 0 || past.GetFinalPan() != plain || current.GetPanDelta() != 48 || current.GetPan() != base || current.Clone(false).(*itVoice[period.Linear]).GetFinalPan() != with {
				t.Fatalf("envelope %d base %d: pan offset leaked into NNA or changed foreground",
					point,
					base)
			}

			if point == 128 && with != base.AddDelta(48).ToPosition() || base == 248 && with != itPanning.MaxPanning.ToPosition() {
				t.Fatalf("envelope %d base %d: unexpected pan %v",
					point,
					base,
					with)
			}

			if point == 192 && base == 128 && with != itPanning.Panning(240).ToPosition() {
				t.Fatalf("offset applied before envelope: %v",
					with)
			}
		}
	}
}

func TestITRefreshFinal(t *testing.T) {
	inst := makeTestInstrument()
	data := inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
	data.VolEnv = envelope.Envelope[itVolume.Volume]{Enabled: true, Length: 4, Values: []envelope.Point[itVolume.Volume]{{Y: 64, Length: 4}, {Pos: 4, Y: 0}}}
	current := makeVoice().(*itVoice[period.Linear])
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	check(current.Setup(&inst))
	check(current.SetPeriod(period.Linear{Finetune: 4096}))
	check(current.SetPan(128))
	check(current.SetVolume(32))
	current.Attack()
	assertOutput := func(pitch note.Finetune, level volume.Volume, pan itPanning.Panning) {
		t.Helper()
		got, err := current.GetFinalPeriod()
		check(err)
		if got.Finetune != pitch || current.GetFinalVolume() != level || current.GetFinalPan() != pan.ToPosition() {
			t.Fatalf("pitch=%v gain=%v pan=%v want %v %v %v",
				got,
				current.GetFinalVolume(),
				current.GetFinalPan(),
				pitch,
				level,
				pan.ToPosition())
		}
	}

	assertOutput(4096, 0.25, 128)
	check(current.SetPeriodDelta(32))
	check(current.SetVolumeDelta(-8))
	check(current.SetPanDelta(32))
	for range 2 {
		check(current.RefreshFinal())
		assertOutput(4128, 0.1875, 160)
	}

	check(current.Tick())
	assertOutput(4128, 0.140625, 160)
	check(current.SetPeriodDelta(0))
	check(current.SetVolumeDelta(0))
	check(current.SetPanDelta(0))
	check(current.RefreshFinal())
	assertOutput(4096, 0.1875, 128)
}

func TestITIndependentCarry(t *testing.T) {
	for mask := range 8 {
		for _, filterMode := range []bool{false, true} {
			inst := makeTestInstrument()
			data := inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
			data.VolEnv = envelope.Envelope[itVolume.Volume]{Enabled: true, Carry: mask&1 != 0, Length: 8, Values: []envelope.Point[itVolume.Volume]{{Y: 64, Length: 8}, {Pos: 8, Y: 32}}}
			data.PanEnv = envelope.Envelope[itPanning.Panning]{Enabled: true, Carry: mask&2 != 0, Length: 8, Values: []envelope.Point[itPanning.Panning]{{Y: 128, Length: 8}, {Pos: 8, Y: 192}}}
			data.PitchFiltMode = filterMode
			data.PitchFiltEnv = envelope.Envelope[int8]{Enabled: true, Carry: mask&4 != 0, Length: 8, Values: []envelope.Point[int8]{{Length: 8}, {Pos: 8, Y: 8}}}
			current := makeVoice().(*itVoice[period.Linear])
			if err := current.Setup(&inst); err != nil {
				t.Fatal(err)
			}

			current.Attack()
			for range 3 {
				if err := current.Tick(); err != nil {
					t.Fatal(err)
				}
			}

			current.PrepareEnvelopeCarry()
			current.Release()
			if err := current.Reset(); err != nil {
				t.Fatal(err)
			}

			current.Attack()
			got := [4]int{current.GetVolumeEnvelopePosition(), current.GetPanEnvelopePosition(), current.GetPitchEnvelopePosition(), current.GetFilterEnvelopePosition()}
			want := [4]int{3 * (mask & 1), 3 * ((mask >> 1) & 1)}
			if filterMode {
				want[3] = 3 * (mask >> 2)
			} else {
				want[2] = 3 * (mask >> 2)
			}

			if got != want || current.volEnv.AppliedValue(0) != 256-16*want[0] || int(current.GetCurrentPanEnvelope()) != 128+8*want[1] || current.pitchEnv.AppliedValue(0) != 8*want[2] || current.filterEnv.AppliedValue(0) != 8*want[3] {
				t.Fatalf("mask %d filter %t: got %v, want %v or incorrect carried value",
					mask,
					filterMode,
					got,
					want)
			}
		}
	}
}

func TestITModPlugNoteVariation(t *testing.T) {
	inst := makeTestInstrument()
	inst.Static.LegacySwing, inst.Static.VolumeVariation = true, 50
	current := makeVoice().(*itVoice[period.Linear])
	current.integerMixer = true
	current.random = *rand.NewPCG(11, 12)
	control := rand.NewPCG(11, 12)
	if err := current.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	audibleAtZero := false
	for trigger := range 16 {
		base := 32
		if trigger%2 == 0 {
			base = 64
			current.PrepareVolumeSwing(itVolume.Volume(base))
		}

		current.Attack()
		draw := int(int8(control.Uint64() >> 56))
		delta := (draw*50/64 + 1) * (base * 2) / 199
		for _, level := range []itVolume.Volume{32, 64, 1, 0} {
			if err := current.SetVolume(level); err != nil {
				t.Fatal(err)
			}

			if err := current.updateFinal(); err != nil {
				t.Fatal(err)
			}

			want := volume.Volume(min(max(int(level)*4+delta, 0), 256)) / 256 * current.instrumentGain * current.GetMixingVolume().ToVolume()
			if current.SilentPastNote() != (level == 0) {
				t.Fatalf("trigger %d level %d: background eligibility followed swing %d",
					trigger,
					level,
					delta)
			}

			audibleAtZero = audibleAtZero || level == 0 && current.finalVol > 0
			if current.finalVol != want {
				t.Fatalf("trigger %d level %d: %g, want %g",
					trigger,
					level,
					current.finalVol,
					want)
			}
		}

		if err := current.SetVolume(32); err != nil {
			t.Fatal(err)
		}
	}

	if !audibleAtZero {
		t.Fatal("no positive swing at zero base volume")
	}
}

func TestITNoteVariation(t *testing.T) {
	for _, amounts := range [][2]uint8{{}, {100, 0}, {0, 64}, {100, 64}, {40, 12}} {
		inst := makeTestInstrument()
		inst.Static.VolumeVariation, inst.Static.PanVariation = amounts[0], amounts[1]
		data := inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
		data.MixingVolume.Set(96)
		current := makeVoice().(*itVoice[period.Linear])
		current.random = *rand.NewPCG(11, 12)
		control := rand.NewPCG(11, 12)
		if err := current.Setup(&inst); err != nil {
			t.Fatal(err)
		}

		for trigger := range 64 {
			gain, pan := 48, 128
			if amounts[0] != 0 {
				draw := int(int8(control.Uint64() >> 56))
				gain = min(max(48+(draw*int(amounts[0])/64+1)*48/199, 0), 64)
			}

			if amounts[1] != 0 {
				draw := int(int8(control.Uint64() >> 56))
				pan = min(max(128+draw*int(amounts[1])/32, 0), 256)
			}

			current.Attack()
			past := current.Clone(true).(*itVoice[period.Linear])
			for tick := range 4 {
				for _, source := range []*itVoice[period.Linear]{current, past} {
					if source.GetPan() != 128 || source.GetVolume() != 32 || source.GetFinalPan() != itPanning.Panning(pan).ToPosition() || source.GetFinalVolume() != source.amp.GetFinalVolume()*volume.Volume(gain)/64 {
						t.Fatalf("variation %v, trigger %d tick %d: gain %g pan %v, want %d/64 and %d",
							amounts,
							trigger,
							tick,
							source.GetFinalVolume(),
							source.GetFinalPan(),
							gain,
							pan)
					}

					if err := source.Tick(); err != nil {
						t.Fatal(err)
					}
				}
			}
		}

		if current.random.Uint64() != control.Uint64() {
			t.Fatalf("variation %v consumed extra random values",
				amounts)
		}
	}
}

func TestITEnvelopePrecision(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		inst := makeTestInstrument()
		data := inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
		start, end := itVolume.Volume(64), itVolume.Volume(63)
		if reverse {
			start, end = end, start
		}

		data.VolEnv = envelope.Envelope[itVolume.Volume]{Enabled: true, Length: 8, Values: []envelope.Point[itVolume.Volume]{{Y: start, Length: 8}, {Pos: 8, Y: end}}}
		data.PitchFiltMode = true
		data.PitchFiltEnv = envelope.Envelope[int8]{Enabled: true, Length: 8, Values: []envelope.Point[int8]{{Y: -1, Length: 4}, {Pos: 4, Y: 0}, {Pos: 4, Y: 1, Length: 4}, {Pos: 8, Y: 2}}}
		current := makeVoice().(*itVoice[period.Linear])
		if err := current.Setup(&inst); err != nil {
			t.Fatal(err)
		}

		current.Attack()
		for tick, modifier := range []int{-8, -6, -4, -2, 0, 10, 12, 14, 16} {
			level := 256 - tick/2
			if reverse {
				level = 252 + (tick+1)/2
			}

			want := current.amp.GetFinalVolume() * volume.Volume(level) / 256
			if got := current.GetFinalVolume(); got != want || want == 0 || current.filterEnv.AppliedValue(256) != modifier {
				t.Fatalf("reverse=%t tick=%d gain=%v modifier=%d want %v and %d",
					reverse,
					tick,
					got,
					current.filterEnv.AppliedValue(256),
					want,
					modifier)
			}

			if err := current.Tick(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestITInsertTailGain(t *testing.T) {
	renderTail := func(gain volume.Volume, premix bool) mixing.StereoFrame {
		t.Helper()
		inst := makeTestInstrument()
		payload := inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
		payload.Sample = pcm.NewSample([]byte{64, 0, 0, 0}, 4, 1, pcm.SampleDataFormat8BitSigned)
		current := makeVoice().(*itVoice[period.Linear])
		if err := current.Setup(&inst); err != nil {
			t.Fatal(err)
		}

		if err := current.SetPeriod(itPeriod.LinearConverter.GetPeriod(note.Normal(60))); err != nil {
			t.Fatal(err)
		}

		current.Attack()
		current.voiceFilter = filter.WithTail(filter.NewAmigaLPF(8363), 1)
		current.finalVol = gain
		channel := render.Channel[period.Linear]{
			GlobalVolume: 0.5,
			PluginFilter: filter.NewAmigaLPF(8363),
		}

		channel.StartVoice(current, nil)
		var bus mixing.StereoMixer
		bus.Begin(1, 1)
		details := mixer.Details{SampleRate: 8363, Samples: 1}
		if err := channel.RenderStereoAndTick(itPeriod.LinearConverter, details, &bus, 0); err != nil {
			t.Fatal(err)
		}

		current.finalVol = 0
		bus.Begin(1, 1)
		if premix {
			details.Mix = &mixing.Mixer{Channels: 2}
			details.Panmixer = mixing.GetPanMixer(2)
			details.StereoSeparation = 1
			center := details.Panmixer.GetMixingMatrix(panning.CenterAhead, 1)
			if err := bus.AddPremix(*channel.DrainPremix(center, details)); err != nil {
				t.Fatal(err)
			}
		} else {
			channel.DrainStereo(&bus, 0)
		}

		return bus.Frames[0]
	}

	full := renderTail(1, false)
	if full == (mixing.StereoFrame{}) {
		t.Fatal("expected a nonzero insert tail")
	}

	for _, gain := range []volume.Volume{0.25, 0} {
		want := mixing.StereoFrame{full[0] * gain, full[1] * gain}
		for _, premix := range []bool{false, true} {
			if got := renderTail(gain, premix); got != want {
				t.Errorf("premix=%t gain %v: drained %v, want %v",
					premix,
					gain,
					got,
					want)
			}
		}
	}
}

func TestITFilterRampToSilence(t *testing.T) {
	inst := makeTestInstrument()
	inst.Static.VoiceFilter = filter.Info{Name: "itresonant", Params: filter.ITResonantFilterParams{Cutoff: 0x98, Resonance: 0xa0}}
	current := makeVoice().(*itVoice[period.Linear])
	if err := current.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	current.Attack()
	if err := current.SetPlaybackRate(44100); err != nil {
		t.Fatal(err)
	}

	level := current.finalVol
	current.PrepareVolumeRamp(44100, 128, 1, panning.Compatible)
	current.finalVol = 0
	current.PrepareVolumeRamp(44100, 128, 1, panning.Compatible)
	if current.CutFrame() != 0 || current.CanRenderParallel() {
		t.Fatal("temporary silence must not retire the voice or bypass the filter cutoff frame")
	}

	ref := current.voiceFilter.Clone()
	dry := current.voicer.(sampling.SampleStream).GetSample(sampling.Pos{})
	for frame := range 128 {
		want := volume.Matrix{Channels: dry.Channels}
		if frame < 42 {
			want = ref.Filter(dry)
		}

		if got := current.GetSample(sampling.Pos{}); got != want {
			t.Fatalf("frame %d: got %v, want %v",
				frame,
				got,
				want)
		}
	}

	current.finalVol = level
	current.PrepareVolumeRamp(44100, 128, 1, panning.Compatible)
	if got, want := current.GetSample(sampling.Pos{}), ref.Filter(dry); got != want {
		t.Fatalf("first audible sample: got %v, want %v",
			got,
			want)
	}
}

func TestITFilterAttack(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		inst := makeTestInstrument()
		inst.Static.VoiceFilter = filter.Info{Name: "itresonant", Params: filter.ITResonantFilterParams{}}
		payload := inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
		payload.PitchFiltMode = true
		payload.PitchFiltEnv = envelope.Envelope[int8]{Enabled: enabled, Length: 1, Values: []envelope.Point[int8]{{Y: -24, Length: 1}, {Pos: 1, Y: 16}}}
		current := makeVoice().(*itVoice[period.Linear])
		if err := current.Setup(&inst); err != nil {
			t.Fatal(err)
		}

		ref := filter.NewITResonantFilter(0, 0, false, false)
		ref.SetPlaybackRate(48000)
		for attack := range 2 {
			current.Attack()
			if err := current.SetPlaybackRate(48000); err != nil {
				t.Fatal(err)
			}

			for tick, value := range []uint8{8, 48} {
				if enabled {
					ref.UpdateEnv(value)
				}

				dry := current.voicer.(sampling.SampleStream).GetSample(sampling.Pos{})
				want := ref.Filter(dry).Apply(current.GetFinalVolume())
				if got := current.GetSample(sampling.Pos{}); got != want || got.StaticMatrix[0] == 0 {
					t.Fatalf("enabled=%t attack=%d tick=%d got %v want %v",
						enabled,
						attack,
						tick,
						got,
						want)
				}

				if err := current.Tick(); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func TestITFilterInstrumentChanges(t *testing.T) {
	current := makeVoice().(*itVoice[period.Linear])
	inst := makeTestInstrument()
	for _, test := range []struct{ cutoff, resonance, wantCutoff, wantResonance byte }{
		{0x90, 0, 0x90, 0},
		{0x7f, 0xa0, 0x90, 0xa0},
		{0x98, 0x30, 0x98, 0xa0},
		{0, 0, 0x98, 0xa0},
	} {
		inst.Static.VoiceFilter = filter.Info{}
		if test.cutoff|test.resonance != 0 {
			inst.Static.VoiceFilter = filter.Info{
				Name: "itresonant",
				Params: filter.ITResonantFilterParams{
					Cutoff:    test.cutoff,
					Resonance: test.resonance,
				},
			}
		}

		if err := current.Setup(&inst); err != nil {
			t.Fatal(err)
		}

		if err := current.SetPlaybackRate(48000); err != nil {
			t.Fatal(err)
		}

		current.voiceFilter.(*filter.ResonantFilter).ResetHistory()
		ref := filter.NewITResonantFilter(test.wantCutoff, test.wantResonance, false, false)
		ref.SetPlaybackRate(48000)
		impulse := volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{1}}
		if got, want := current.voiceFilter.Filter(impulse), ref.Filter(impulse); got != want || got == impulse {
			t.Fatalf("cutoff=%02X resonance=%02X: got %v want %v",
				test.cutoff,
				test.resonance,
				got,
				want)
		}
	}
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
