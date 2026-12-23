package settings

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
)

type fakeTracer struct {
	calls    []string
	closed   bool
	lastTick struct {
		order index.Order
		row   index.Row
		tick  int
	}
}

func (f *fakeTracer) Close() error {
	f.closed = true
	return nil
}

func (f *fakeTracer) OutputTraces() {
	f.calls = append(f.calls, "output")
}

func (f *fakeTracer) SetTracingTick(order index.Order, row index.Row, tick int) {
	f.calls = append(f.calls, "tick")
	f.lastTick = struct {
		order index.Order
		row   index.Row
		tick  int
	}{order, row, tick}
}

func (f *fakeTracer) Trace(op string) {
	f.calls = append(f.calls, "trace:"+op)
}

func (f *fakeTracer) TraceWithComment(op, commentFmt string, commentParams ...any) {
	f.calls = append(f.calls, "tracecomment:"+op)
}

func (f *fakeTracer) TraceValueChange(op string, prev, new any) {
	f.calls = append(f.calls, "traceval:"+op)
}

func (f *fakeTracer) TraceValueChangeWithComment(op string, prev, new any, commentFmt string, commentParams ...any) {
	f.calls = append(f.calls, "tracevalcomment:"+op)
}

func (f *fakeTracer) TraceChannel(ch index.Channel, op string) {
	f.calls = append(f.calls, "channel:"+op)
}

func (f *fakeTracer) TraceChannelWithComment(ch index.Channel, op, commentFmt string, commentParams ...any) {
	f.calls = append(f.calls, "channelcomment:"+op)
}

func (f *fakeTracer) TraceChannelValueChange(ch index.Channel, op string, prev, new any) {
	f.calls = append(f.calls, "channelval:"+op)
}

func (f *fakeTracer) TraceChannelValueChangeWithComment(ch index.Channel, op string, prev, new any, commentFmt string, commentParams ...any) {
	f.calls = append(f.calls, "channelvalcomment:"+op)
}

func TestAudioDrivePCM(t *testing.T) {
	for _, test := range []struct {
		platform             Platform
		clock, divisor, bits int
		mono                 bool
	}{
		{PlatformES488, 44100, 1, 12, true},
		{PlatformES688, 44100, 1, 16, false},
		{PlatformES1488, 44100, 1, 12, true},
		{PlatformESS, 44100, 1, 16, false},
		{PlatformES1868, 795444, 18, 16, false},
		{PlatformES1869, 48000, 1, 16, false},
		{PlatformES1968, 48000, 1, 16, false},
	} {
		clock, divisor, bits, mono := test.platform.PCM(8)
		if clock != test.clock || divisor != test.divisor || bits != test.bits || mono != test.mono {
			t.Fatalf("%s: clock %d/%d, %d-bit, mono %t",
				test.platform,
				clock,
				divisor,
				bits,
				mono)
		}
	}
}

func TestPlatformFM(t *testing.T) {
	var user UserSettings
	for _, test := range []struct {
		platforms      []Platform
		fm, dual, opl3 bool
	}{
		{[]Platform{PlatformPAS16, PlatformAWE32, PlatformAWE64, PlatformAdLibGold, PlatformWSS, PlatformCrystal}, true, false, true},
		{[]Platform{PlatformES688, PlatformES1488, PlatformESS, PlatformES1868, PlatformES1869}, true, false, true},
		{[]Platform{PlatformPAS}, true, true, false},
		{[]Platform{PlatformSB1, PlatformSB2, PlatformAdLib, PlatformES488, PlatformSoundscape}, true, false, false},
		{[]Platform{PlatformGUS, PlatformGUSMax, PlatformGUSPnP, PlatformES1968, PlatformCovox, PlatformDisney}, false, false, false},
	} {
		for _, platform := range test.platforms {
			user.Platform = platform
			user.ApplyPlatformDefaults()
			if platform.HasFM() != test.fm || user.OpenMPTOPL3 != test.opl3 || user.DualOPL2 != test.dual || user.SoundBlasterFilter || user.SBProStereo {
				t.Fatalf("unexpected FM or Pro defaults on %s",
					platform)
			}
		}
	}
}

func TestGUSInterpolationDefaults(t *testing.T) {
	user := UserSettings{Player: PlayerST321, Platform: PlatformGUS}
	user.ApplyPlayerDefaults()
	prior := user.Resampler
	for _, platform := range []Platform{PlatformGUS, PlatformGUSMax, PlatformGUSPnP} {
		user.Platform = platform
		user.ApplyPlatformDefaults()
		if !user.Resampler.OverridesMetadata() || user.Resampler.Mode() != sampling.Linear {
			t.Fatalf("%s did not select linear interpolation",
				platform)
		}
	}

	user.Platform = PlatformPAS16
	user.ApplyPlatformDefaults()
	if user.Resampler != prior {
		t.Fatal("GUS left a stale interpolation setting on PAS16")
	}
	user.Platform = PlatformGUS
	user.ApplyPlatformDefaults()
	user.Resampler = sampling.NewResamplerOverride(sampling.Cubic)
	user.Platform = PlatformPAS
	user.ApplyPlatformDefaults()
	if user.Resampler.Mode() != sampling.Cubic {
		t.Fatal("changing platform replaced explicit interpolation")
	}
}

func TestPlayerAndPlatformDefaults(t *testing.T) {
	for _, player := range []Player{PlayerST321, PlayerFT210, PlayerIT212, PlayerIT214} {
		user := UserSettings{Player: player, Platform: PlatformA500}
		user.ApplyPlayerDefaults()
		user.ApplyPlatformDefaults()
		if profile, _ := user.Quirks.Profile.Get(); profile != string(player) || user.Paula != sampling.PaulaA500 || user.OpenMPTOPL3 {
			t.Fatalf("player and hardware settings were not independent for %s",
				player)
		}

		if (player == PlayerFT210) != (user.MixProfile == panning.CompatibleFT2) {
			t.Fatalf("unexpected FT2 mix profile for %s",
				player)
		}

		user.Paula, user.Resampler = sampling.PaulaOff, sampling.NewResamplerOverride(sampling.Cubic)
		user.ApplyPlayerDefaults()
		user.ApplyPlatformDefaults()
		if user.Paula != sampling.PaulaOff || user.Resampler.Mode() != sampling.Cubic {
			t.Fatal("machine initialization replaced explicit overrides")
		}
	}
}

func TestUserSettingsReset(t *testing.T) {
	ft := &fakeTracer{}
	s := UserSettings{Tracer: ft, SongLoopCount: 2}
	s.Start.Order.Set(index.Order(5))
	s.Start.Row.Set(index.Row(6))
	s.Start.Tempo = 7
	s.Start.BPM = 8
	s.PlayUntil.Order.Set(index.Order(9))
	s.PlayUntil.Row.Set(index.Row(10))
	s.LongChannelOutput = false
	s.SkipRowText = true
	s.IgnoreUnknownEffect = true
	s.EnableNewNoteActions = false
	s.CubicInterpolation = true
	s.RawMODPeriods, s.SoundBlasterFilter = true, true
	s.Platform, s.Player, s.UseHardwareLimits = PlatformA500, PlayerST321, true
	s.ApplyPlatformDefaults()
	s.SBProStereo = true
	s.DualOPL2, s.OPL2Rhythm = true, true

	s.Reset()

	if s.Platform != PlatformDefault || s.Player != PlayerDefault || s.UseHardwareLimits {
		t.Fatal("playback target survived reset")
	}

	if s.RawMODPeriods || s.SoundBlasterFilter || s.SBProStereo || s.DualOPL2 || s.OPL2Rhythm {
		t.Fatal("optional hardware playback settings survived reset")
	}

	if s.Tracer != ft {
		t.Fatal("expected tracer preserved after reset")
	}

	if s.SongLoopCount != 0 {
		t.Fatalf("expected SongLoopCount reset to 0, got %d",
			s.SongLoopCount)
	}

	if _, ok := s.Start.Order.Get(); ok {
		t.Fatal("expected Start.Order cleared")
	}

	if _, ok := s.Start.Row.Get(); ok {
		t.Fatal("expected Start.Row cleared")
	}

	if s.Start.Tempo != 0 || s.Start.BPM != 0 {
		t.Fatal("expected Start tempo/BPM reset")
	}

	if _, ok := s.PlayUntil.Order.Get(); ok {
		t.Fatal("expected PlayUntil.Order cleared")
	}

	if _, ok := s.PlayUntil.Row.Get(); ok {
		t.Fatal("expected PlayUntil.Row cleared")
	}

	if !s.LongChannelOutput || s.SkipRowText {
		t.Fatal("expected long row output enabled by default")
	}

	if s.IgnoreUnknownEffect {
		t.Fatal("expected IgnoreUnknownEffect default false")
	}

	if !s.EnableNewNoteActions {
		t.Fatal("expected EnableNewNoteActions default true")
	}

	if s.CubicInterpolation {
		t.Fatal("expected default linear interpolation")
	}
}

func TestUserSettingsTraceDelegation(t *testing.T) {
	ft := &fakeTracer{}
	s := UserSettings{Tracer: ft}

	s.OutputTraces()
	s.SetTracingTick(1, 2, 3)
	s.Trace("a")
	s.TraceWithComment("b", "fmt")
	s.TraceValueChange("c", 1, 2)
	s.TraceValueChangeWithComment("d", 1, 2, "fmt")
	s.TraceChannel(4, "e")
	s.TraceChannelWithComment(5, "f", "fmt")
	s.TraceChannelValueChange(6, "g", 1, 2)
	s.TraceChannelValueChangeWithComment(7, "h", 1, 2, "fmt")

	if len(ft.calls) != 10 {
		t.Fatalf("expected 10 tracer calls, got %d",
			len(ft.calls))
	}
	if ft.lastTick.order != 1 || ft.lastTick.row != 2 || ft.lastTick.tick != 3 {
		t.Fatalf("unexpected SetTracingTick args: %+v",
			ft.lastTick)
	}
	if ft.closed {
		t.Fatal("tracer should not be closed yet")
	}
	if err := s.CloseTracing(); err != nil {
		t.Fatalf("CloseTracing returned error: %v",
			err)
	}
	if !ft.closed {
		t.Fatal("expected tracer closed after CloseTracing")
	}
}

func TestUserSettingsTracingNilGuard(t *testing.T) {
	var s UserSettings
	s.OutputTraces()
	s.SetTracingTick(0, 0, 0)
	s.Trace("noop")
	s.TraceWithComment("noop", "fmt")
	s.TraceValueChange("noop", 1, 2)
	s.TraceValueChangeWithComment("noop", 1, 2, "fmt")
	s.TraceChannel(0, "noop")
	s.TraceChannelWithComment(0, "noop", "fmt")
	s.TraceChannelValueChange(0, "noop", 1, 2)
	s.TraceChannelValueChangeWithComment(0, "noop", 1, 2, "fmt")
	if err := s.CloseTracing(); err != nil {
		t.Fatalf("CloseTracing returned error on nil tracer: %v",
			err)
	}
}

func TestSetupTracingWithFilename(t *testing.T) {
	var s UserSettings
	path := filepath.Join(t.TempDir(), "trace.log")
	if err := s.SetupTracingWithFilename(path); err != nil {
		t.Fatalf("SetupTracingWithFilename error: %v",
			err)
	}

	if s.Tracer == nil {
		t.Fatal("expected tracer to be created")
	}

	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected trace file to exist: %v",
			err)
	}

	if err := s.CloseTracing(); err != nil {
		t.Fatalf("CloseTracing error: %v",
			err)
	}
}
