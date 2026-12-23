package main

import (
	"bytes"
	"slices"
	"testing"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	s3mChannel "github.com/gotracker/playback/format/s3m/channel"
	s3mLayout "github.com/gotracker/playback/format/s3m/layout"
	xmLayout "github.com/gotracker/playback/format/xm/layout"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/output"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
)

func TestST3ReverbSend(t *testing.T) {
	data := s3mSequence([]sequenceCell{{inst: 1}, {}, {}}, false)
	data.ST3MasterVolume = 128 + 32
	data.ChannelSettings[0].Category = s3mfile.ChannelCategoryPCMLeft
	user := settings.UserSettings{Player: settings.PlayerST321, Platform: settings.PlatformSBPro2}
	newEngine := func() machine.MachineTicker {
		t.Helper()
		engine, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		return engine
	}

	dry := newEngine()
	user.SongReverb = true
	wet, premix := newEngine(), newEngine()
	out := pullOutput(8000)
	out.StereoSeparation = 1
	if err := dry.Tick(out); err != nil {
		t.Fatal(err)
	}

	plain := slices.Clone(out.Stereo.Frames)
	if err := wet.Tick(out); err != nil {
		t.Fatal(err)
	}

	if fmEnergy(plain) == 0 || slices.Equal(plain, out.Stereo.Frames) {
		t.Error("native ST3 reverb did not change the dry signal")
	}

	var pcm []byte
	mixed := sampler.NewSampler(8000, 2, 1, func(block *output.PremixData) {
		pcm = (mixing.Mixer{Channels: 2}).Flatten(block.SamplesLen, block.Data, block.MixerVolume, sampling.Format16BitLESigned)
	})
	if err := premix.Tick(mixed); err != nil || !bytes.Equal(pcm, out.Stereo.AppendPCM16LE(nil)) {
		t.Fatalf("ST3 reverb premix differs from direct playback: %v",
			err)
	}

	if !out.Stereo.Drain() || fmEnergy(out.Stereo.Frames) == 0 {
		t.Error("missing direct ST3 reverb tail")
	}

	user.Cards = []settings.Platform{settings.PlatformSBPro2, settings.PlatformSBPro2}
	user.CardMap = []int{2}
	rack := newEngine()
	speakers := sampler.NewSampler(8000, 4, 1, nil)
	var rear bool
	speakers.OnSpeakers = func(_ render.RowRender, samples []volume.Volume) {
		for index, value := range samples {
			if index%4 < 2 && value != 0 {
				t.Fatal("secondary ST3 reverb leaked onto the first card")
			}

			rear = rear || value != 0
		}
	}

	if err := rack.Tick(speakers); err != nil {
		t.Fatal(err)
	}

	rear = false
	drain := rack.(interface {
		DrainSpeakers(*sampler.Sampler) (int, error)
	})
	if count, err := drain.DrainSpeakers(speakers); err != nil || count == 0 || !rear {
		t.Errorf("missing secondary ST3 reverb tail: %d frames, %v",
			count,
			err)
	}
}

func TestST3SoundBlasterPCM(t *testing.T) {
	user := settings.UserSettings{Player: settings.PlayerST321, Platform: settings.PlatformSBPro2}
	for _, category := range []s3mfile.ChannelCategory{s3mfile.ChannelCategoryPCMLeft, s3mfile.ChannelCategoryPCMRight} {
		data := s3mSequence([]sequenceCell{{inst: 1, command: 19, param: 0x88}, {command: 24, param: 64, volume: 160}}, false)
		data.InitialBPM, data.InitialTempo = 137, 1
		data.ST3MasterVolume = 128 + 32
		data.ChannelSettings[0].Category = category
		before := renderSequence(t, data, 2)
		strict := renderSequenceWithSettings(t, data, 2, settings.UserSettings{Player: settings.PlayerST321, Platform: settings.PlatformSB16})
		for _, frames := range strict {
			if fmEnergy(frames) == 0 || slices.ContainsFunc(frames, func(pair mixing.StereoFrame) bool { return pair[0] != pair[1] }) {
				t.Fatal("SB16 must play the legacy DMA stream in mono")
			}
		}

		direct, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		premix, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(48000)
		out.StereoSeparation = 1
		var pcm []byte
		mixed := sampler.NewSampler(48000, 2, 1, func(block *output.PremixData) {
			pcm = (mixing.Mixer{Channels: 2}).Flatten(block.SamplesLen, block.Data, block.MixerVolume, sampling.Format16BitLESigned)
		})
		for tick := range 2 {
			mixed.ReusePremix = tick == 1
			if err := direct.Tick(out); err != nil {
				t.Fatal(err)
			}

			if err := premix.Tick(mixed); err != nil {
				t.Fatal(err)
			}

			if len(out.Stereo.Frames) != (tick+1)*401*48000/22000-tick*401*48000/22000 || fmEnergy(out.Stereo.Frames) == 0 || !bytes.Equal(pcm, out.Stereo.AppendPCM16LE(nil)) {
				t.Fatalf("driver tick %d: %d frames, energy %v, identical premix=%t",
					tick,
					len(out.Stereo.Frames),
					fmEnergy(out.Stereo.Frames),
					bytes.Equal(pcm, out.Stereo.AppendPCM16LE(nil)))
			}

			for _, pair := range out.Stereo.Frames {
				if category == s3mfile.ChannelCategoryPCMLeft && pair[1] != 0 || category == s3mfile.ChannelCategoryPCMRight && pair[0] != 0 {
					t.Fatalf("GUS panning changed hardware routing: %v",
						pair)
				}
			}
		}

		after := renderSequence(t, data, 2)
		if data.ChannelSettings[0].Memory.Shared.ST321Effects || !slices.Equal(before[0], after[0]) || !slices.Equal(before[1], after[1]) {
			t.Fatal("the driver changed the original song")
		}
	}
}

func TestS3MDesktopVersions(t *testing.T) {
	data := s3mSequence([]sequenceCell{{inst: 1}}, false)
	for _, test := range []struct {
		player                settings.Player
		offset, retrig, porta bool
	}{
		{settings.PlayerOpenMPT120, false, true, false},
		{settings.PlayerOpenMPT126, false, true, false},
		{settings.PlayerOpenMPT130, true, false, false},
		{settings.PlayerOpenMPT132, true, false, true},
	} {
		user := settings.UserSettings{Player: test.player}
		prepared, _ := user.PreparePlayback(data)
		shared := prepared.(*s3mLayout.Song).ChannelSettings[0].Memory.Shared
		if shared == data.ChannelSettings[0].Memory.Shared || shared.OffsetWithoutInstrument != test.offset || shared.OPLRealRetrig != test.retrig || shared.DeferOPLPorta != test.porta {
			t.Fatalf("%s: incorrect S3M compatibility: %+v",
				test.player,
				shared)
		}
	}
}

func TestST3VersionSelection(t *testing.T) {
	data := s3mSequence([]sequenceCell{{inst: 1}}, false)
	data.ST3GUSVoices = 28
	data.ChannelSettings[0].Category = s3mfile.ChannelCategoryPCMLeft
	original := data.ChannelSettings[0].Memory.Shared
	for _, version := range []settings.Player{settings.PlayerST300, settings.PlayerST301, settings.PlayerST303, settings.PlayerST320, settings.PlayerST321} {
		for _, platform := range []settings.Platform{settings.PlatformSBPro1, settings.PlatformGUS} {
			user := settings.UserSettings{Player: version, Platform: platform}
			prepared, playback := user.PreparePlayback(data)
			copy := prepared.(*s3mLayout.Song)
			memory := copy.ChannelSettings[0].Memory
			early := version == settings.PlayerST300 || version == settings.PlayerST301
			newPan := version == settings.PlayerST320 || version == settings.PlayerST321
			if memory.Shared == original || playback.Renderer == nil || memory.Shared.IgnoreOffsetRecall != early || memory.Shared.DeferOPLPorta == early || memory.Shared.ST300Portas != (version == settings.PlayerST300) || memory.Shared.VolSlideEveryTick != (version == settings.PlayerST300) {
				t.Fatalf("%s %s: wrong slide or memory policy: %+v",
					version,
					platform,
					memory.Shared)
			}

			if memory.Shared.GUSPanning != (newPan && platform.IsGUS()) || (copy.GUSVoices() == 28) != newPan || (memory.LegacyStereoPan != 0) != (version != settings.PlayerST320 && !platform.IsGUS()) {
				t.Fatalf("%s %s: wrong pan or GUS policy",
					version,
					platform)
			}
		}
	}

	if original.ST321Effects || original.VolSlideEveryTick || data.ST3GUSVoices != 28 {
		t.Fatal("version choice mutated the source song")
	}
}

func TestPlayerPlatformPCM(t *testing.T) {
	for _, test := range []struct {
		format string
		player settings.Player
	}{
		{"xm", settings.PlayerFT209},
		{"it", settings.PlayerIT214P3},
	} {
		data := trackerSequence(test.format, []sequenceCell{{inst: 1}, {inst: 2}})
		render := func(platform settings.Platform) []mixing.StereoFrame {
			user := settings.UserSettings{Player: test.player, Platform: platform}
			return renderSequenceWithSettings(t, data, 7, user)[6]
		}

		plain, a500, a1200 := render(settings.PlatformDefault), render(settings.PlatformA500), render(settings.PlatformA1200)
		if fmEnergy(a500) == 0 || fmEnergy(a1200) == 0 || slices.Equal(plain, a500) || slices.Equal(plain, a1200) || slices.Equal(a500, a1200) {
			t.Fatalf("%s did not render distinct Paula outputs",
				test.player)
		}

		pro, sb16 := render(settings.PlatformSBPro2), render(settings.PlatformSB16)
		if fmEnergy(pro) == 0 || fmEnergy(sb16) == 0 || slices.Equal(plain, pro) || slices.Equal(plain, sb16) || slices.Equal(pro, sb16) {
			t.Fatalf("%s did not render distinct native Sound Blaster outputs",
				test.player)
		}
	}

	data := xmSequence([]sequenceCell{{inst: 1}, {}})
	data.SampleMix = &song.SampleMix{PreAmp: 0.5}
	before := renderSequenceWithSettings(t, data, 1, settings.UserSettings{Player: settings.PlayerFT206})[0]
	after := renderSequenceWithSettings(t, data, 1, settings.UserSettings{Player: settings.PlayerFT209})[0]
	if fmEnergy(before) == 0 || fmEnergy(after) == 0 || slices.Equal(before, after) {
		t.Fatal("FT2 anti-click selection did not affect the attack")
	}
}

func TestProTrackerChannelRouting(t *testing.T) {
	for _, player := range []settings.Player{settings.PlayerPT2, settings.PlayerPT23D} {
		for slot, side := range []int{0, 1, 1, 0, 0, 1, 1, 0} {
			data := xmSequence([]sequenceCell{{inst: 1}, {command: 8, param: byte(255 * (1 - side))}, {}})
			data.InitialTempo = 1
			data.MixProfile = panning.CompatibleFT2
			data.SampleMix = &song.SampleMix{PreAmp: 0.5}
			data.ChannelSettings = slices.Repeat(data.ChannelSettings, 8)
			for row, raw := range data.Patterns[0] {
				cells := raw.(xmLayout.Row[period.Linear])
				voices := make(xmLayout.Row[period.Linear], 8)
				voices[slot] = cells[0]
				data.Patterns[0][row] = voices
			}

			engine, err := machine.NewMachine(data, settings.UserSettings{Player: player, Platform: settings.PlatformESS})
			if err != nil {
				t.Fatal(err)
			}

			out := pullOutput(48000)
			out.StereoSeparation = 1
			for tick := range 2 {
				if err := engine.Tick(out); err != nil {
					t.Fatal(err)
				}

				if fmEnergy(out.Stereo.Frames) == 0 || slices.ContainsFunc(out.Stereo.Frames, func(pair mixing.StereoFrame) bool { return pair[1-side] != 0 }) {
					t.Fatalf("%s channel %d tick %d: expected sound only on side %d",
						player,
						slot,
						tick,
						side)
				}
			}
		}
	}
}

func TestProTrackerFormatRouting(t *testing.T) {
	for _, format := range []string{"mod", "s3m", "it", "opl3"} {
		t.Run(format, func(t *testing.T) {
			rows := []sequenceCell{{inst: 1}, {command: 24, param: 128}, {}}
			var data song.Data
			if format == "opl3" {
				fm := fmSequence(rows...)
				fm.ChannelSettings[0].Category = s3mfile.ChannelCategoryOPL2Melody
				data = fm
			} else {
				data = trackerSequence(format, rows)
			}

			engine, err := machine.NewMachine(data, settings.UserSettings{Player: settings.PlayerPT2, Platform: settings.PlatformESS, EnableNewNoteActions: true})
			if err != nil {
				t.Fatal(err)
			}

			out := pullOutput(48000)
			out.StereoSeparation = 1
			for tick := range 7 {
				if err := engine.Tick(out); err != nil {
					t.Fatal(err)
				}

				if fmEnergy(out.Stereo.Frames) == 0 || slices.ContainsFunc(out.Stereo.Frames, func(pair mixing.StereoFrame) bool { return pair[1] != 0 }) {
					t.Fatalf("channel 0 escaped the left speaker at tick %d",
						tick)
				}
			}
		})
	}
}

func TestProTrackerMonoCard(t *testing.T) {
	data := xmSequence([]sequenceCell{{inst: 1}, {}})
	engine, err := machine.NewMachine(data, settings.UserSettings{Player: settings.PlayerPT23D, Platform: settings.PlatformSB2})
	if err != nil {
		t.Fatal(err)
	}

	out := pullOutput(48000)
	out.StereoSeparation = 1
	if err := engine.Tick(out); err != nil {
		t.Fatal(err)
	}

	if fmEnergy(out.Stereo.Frames) == 0 || slices.ContainsFunc(out.Stereo.Frames, func(pair mixing.StereoFrame) bool { return pair[0] != pair[1] }) {
		t.Fatal("expected audible mono output from the SB2")
	}
}

func TestCrossFormatPlayback(t *testing.T) {
	for _, test := range []struct {
		format   string
		player   settings.Player
		platform settings.Platform
	}{
		{"xm", settings.PlayerPT2, settings.PlatformSB16},
		{"it", settings.PlayerST321, settings.PlatformESS},
	} {
		t.Run(test.format, func(t *testing.T) {
			data := trackerSequence(test.format, []sequenceCell{{inst: 1}, {inst: 2}, {}})
			render := func(player settings.Player, platform settings.Platform) [][]mixing.StereoFrame {
				return renderSequenceWithSettings(t, data, 7, settings.UserSettings{Player: player, Platform: platform})
			}

			selected := render(test.player, test.platform)
			otherPlayer := render(settings.PlayerOpenMPT, test.platform)
			otherCard := render(test.player, settings.PlatformSB2)
			for _, tick := range []int{0, 6} {
				if fmEnergy(selected[tick]) == 0 || slices.Equal(selected[tick], otherPlayer[tick]) || slices.Equal(selected[tick], otherCard[tick]) {
					t.Fatalf("%s/%s tick %d: silence or missing player/card behavior",
						test.player,
						test.platform,
						tick)
				}
			}
		})
	}
}

func TestPlayerFormatCombinations(t *testing.T) {
	for _, format := range []string{"mod", "s3m", "xm", "it"} {
		data := trackerSequence(format, []sequenceCell{{inst: 1}, {inst: 2}, {}})
		if native, ok := data.(*s3mLayout.Song); ok && !native.IsMOD() {
			native.ST3MasterVolume = 0xa0
			native.ChannelSettings[0].Category = s3mfile.ChannelCategoryPCMLeft
		}

		for _, user := range []settings.UserSettings{
			{Player: settings.PlayerPT2, Platform: settings.PlatformSB16},
			{Player: settings.PlayerST321, Platform: settings.PlatformESS},
			{Player: settings.PlayerFT206, Platform: settings.PlatformA500},
			{Player: settings.PlayerIT214, Platform: settings.PlatformGUS},
		} {
			t.Run(format+"/"+string(user.Player)+"/"+string(user.Platform), func(t *testing.T) {
				user.EnableNewNoteActions = true
				frames := renderSequenceWithSettings(t, data, 7, user)
				if fmEnergy(frames[0]) == 0 || fmEnergy(frames[6]) == 0 {
					t.Fatal("expected audio for both notes")
				}
			})
		}
	}
}

func TestCrossFormatPlayerPolicy(t *testing.T) {
	xm := xmSequence([]sequenceCell{{inst: 1}})
	xm.Resampler = sampling.NewResampler(sampling.Cubic)
	pt2 := settings.UserSettings{Player: settings.PlayerPT2, Platform: settings.PlatformSB16}
	if _, playback := pt2.PreparePlayback(xm); playback.Resampler != xm.Resampler {
		t.Fatal("PT2 fallback replaced the song's interpolation setting")
	}

	for _, format := range []string{"xm", "it"} {
		data := trackerSequence(format, []sequenceCell{{inst: 1}, {}})
		user := settings.UserSettings{Player: settings.PlayerST321, Platform: settings.PlatformESS}
		prepared, playback := user.PreparePlayback(data)
		if prepared != data || playback.Renderer != nil || playback.DAC == nil || !playback.InstantVolume || playback.Resampler.Mode() != sampling.Nearest {
			t.Fatalf("%s: lost the format voices or ST3/ESS playback policy",
				format)
		}

		reference := mixing.NewST3CardMixer(0xa0, mixing.NewCardDAC(settings.PlatformESS.PCM(1)), false)
		for range 137 {
			if playback.TickSamples(48000, 137) != reference.TickSamples(48000, 137) {
				t.Fatalf("%s: ST3 clock differs from the native ESS driver",
					format)
			}
		}

		user = settings.UserSettings{Player: settings.PlayerPT2, Platform: settings.PlatformSB16}
		_, playback = user.PreparePlayback(data)
		if playback.Resampler.Mode() != sampling.Nearest || playback.DAC == nil || playback.VoiceDAC != nil {
			t.Fatalf("%s: missing PT2 sample playback through SB16",
				format)
		}

		user.Resampler = sampling.NewResamplerOverride(sampling.Cubic)
		_, playback = user.PreparePlayback(data)
		if playback.Resampler.Mode() != sampling.Cubic {
			t.Fatalf("%s: PT2 replaced manual interpolation",
				format)
		}
	}
}

func TestTrackerClocks(t *testing.T) {
	data := xmSequence([]sequenceCell{{inst: 1}})
	for _, test := range []struct {
		player  settings.Player
		frames  int
		instant bool
	}{
		{settings.PlayerFT206, 120000, true},
		{settings.PlayerFT209, 120000, false},
		{settings.PlayerFT210, 137 * (120000 / 137), false},
		{settings.PlayerPT23D, 137 * 48000 * (1773447/137 + 1) / 709379, false},
	} {
		user := settings.UserSettings{Player: test.player}
		_, playback := user.PreparePlayback(data)
		total := 0
		for range 137 {
			total += playback.TickSamples(48000, 137)
		}

		if total != test.frames || playback.InstantVolume != test.instant {
			t.Fatalf("%s: %d frames, instant volume %t",
				test.player,
				total,
				playback.InstantVolume)
		}
	}
}

func TestPlayerAppComponents(t *testing.T) {
	data := s3mSequence([]sequenceCell{{inst: 1}}, false)
	data.ST3MasterVolume = 0xa0
	data.ChannelSettings[0].Category = s3mfile.ChannelCategoryPCMLeft
	data.ChannelSettings[0].Memory.Shared.LowPassFilterEnable = true
	build := func(player settings.Player, platform settings.Platform, limits bool) settings.Playback {
		user := settings.UserSettings{Player: player, Platform: platform, UseHardwareLimits: limits}
		_, playback := user.PreparePlayback(data)
		return playback
	}

	first := build(settings.PlayerST321, settings.PlatformSBPro2, false)
	second := build(settings.PlayerST321, settings.PlatformSBPro2, false)
	if first.Filter == nil || second.Filter == nil || first.TickSamples == nil || second.TickSamples == nil {
		t.Fatal("missing song-requested output filter or player clock")
	}

	initial := first.TickSamples(48000, 137)
	if first.TickSamples(48000, 137) == initial || second.TickSamples(48000, 137) != initial {
		t.Fatal("clock residual is missing or shared between machines")
	}

	first.SetPlaybackRate(48000)
	second.SetPlaybackRate(48000)
	first.Stereo([]mixing.StereoFrame{{1, 0}})
	tail, silence := make([]mixing.StereoFrame, 8), make([]mixing.StereoFrame, 8)
	first.Stereo(tail)
	second.Stereo(silence)
	if fmEnergy(tail) == 0 || fmEnergy(silence) != 0 {
		t.Fatal("filter history is missing or shared between machines")
	}

	software := build(settings.PlayerST321, settings.PlatformA500, false)
	direct := build(settings.PlayerST321, settings.PlatformA500, true)
	if software.Renderer == nil || software.VoiceDAC != nil || direct.Renderer != nil || direct.VoiceDAC == nil || direct.ChannelLimit != 4 {
		t.Fatal("Paula should operate on the stereo mix or on individual voices, never both")
	}

	native := build(settings.PlayerST321, settings.PlatformPAS16, false)
	shared := build(settings.PlayerFT210, settings.PlatformPAS16, false)
	if native.Renderer == nil || native.DAC != nil || shared.Renderer != nil || shared.DAC == nil {
		t.Fatal("the renderer and shared PCM path must not both own the card DAC")
	}

	converted := s3mSequence([]sequenceCell{{inst: 1}}, true)
	user := settings.UserSettings{Player: settings.PlayerST321, Platform: settings.PlatformPAS16}
	_, fallback := user.PreparePlayback(converted)
	if fallback.Renderer != nil || fallback.DAC == nil || fallback.Gains.GlobalOnVoices {
		t.Fatal("converted MOD inherited the S3M renderer or gain policy")
	}

	if user.Player != settings.PlayerST321 || !fallback.InstantVolume {
		t.Fatal("converted MOD lost its selected player")
	}
}

func TestST3CardRouting(t *testing.T) {
	data := s3mSequence([]sequenceCell{{inst: 1}, {command: 19, param: 0x8f}}, false)
	data.InitialTempo, data.ST3MasterVolume = 1, 0xa0
	data.ChannelSettings[0].Category = s3mfile.ChannelCategoryPCMLeft
	data.ChannelSettings[0].InitialPanning = 3
	render := func(platform settings.Platform) [][]mixing.StereoFrame {
		t.Helper()
		player, err := machine.NewMachine(data, settings.UserSettings{Player: settings.PlayerST321, Platform: platform})
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(48000)
		out.StereoSeparation = 1
		var result [][]mixing.StereoFrame
		for range 2 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			result = append(result, slices.Clone(out.Stereo.Frames))
		}

		return result
	}

	left := func(pair mixing.StereoFrame) bool { return pair[0] != 0 }
	right := func(pair mixing.StereoFrame) bool { return pair[1] != 0 }
	classic := render(settings.PlatformGUS)
	if !slices.ContainsFunc(classic[0], left) || !slices.ContainsFunc(classic[0], right) || slices.ContainsFunc(classic[1][32:], left) || !slices.ContainsFunc(classic[1][32:], right) {
		t.Fatal("GUS should honor initial balance and S8F")
	}

	if !slices.Equal(classic[0], render(settings.PlatformGUSMax)[0]) || slices.Equal(classic[0], render(settings.PlatformGUSPnP)[0]) {
		t.Fatal("expected a common GF1 clock and a distinct native InterWave clock")
	}

	data.ST3GUSVoices = 32
	if slices.Equal(classic[0], render(settings.PlatformGUS)[0]) {
		t.Fatal("GF1 ignored the configured oscillator count")
	}

	pas, pas16 := render(settings.PlatformPAS), render(settings.PlatformPAS16)
	if fmEnergy(pas[0]) == 0 || slices.Equal(pas[0], pas16[0]) || slices.ContainsFunc(pas16[1], right) {
		t.Fatal("PAS must retain stereo routing and distinguish PCM resolution")
	}

	if fmEnergy(render(settings.PlatformAdLib)[0]) != 0 {
		t.Fatal("AdLib played digital audio")
	}

	data.Patterns[0][1].(s3mLayout.Row)[0].Info = 0xa1
	if slices.ContainsFunc(render(settings.PlatformPAS16)[1], right) || !slices.ContainsFunc(render(settings.PlatformSBPro2)[1][32:], right) {
		t.Fatal("SA1 must swap SB Pro channels without affecting native PAS16 output")
	}

	if data.ChannelSettings[0].Memory.Shared.GUSPanning || data.ChannelSettings[0].InitialPanning != 3 {
		t.Fatal("card selection changed the original song")
	}
}

func TestAudioDriveFMOutput(t *testing.T) {
	for _, platform := range []settings.Platform{settings.PlatformES488, settings.PlatformES1488, settings.PlatformES1869, settings.PlatformES1968} {
		data := fmSequence(sequenceCell{inst: 1, command: 24, param: 128})
		data.ChannelSettings[0].Category = s3mfile.ChannelCategoryOPL2Melody
		engine, err := machine.NewMachine(data, settings.UserSettings{Player: settings.PlayerFT210, Platform: platform})
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(48000)
		out.StereoSeparation = 1
		if err := engine.Tick(out); err != nil {
			t.Fatal(err)
		}

		audible := fmEnergy(out.Stereo.Frames) > 0
		stereo := slices.ContainsFunc(out.Stereo.Frames, func(pair mixing.StereoFrame) bool { return pair[0] != pair[1] })
		if audible != (platform != settings.PlatformES1968) || stereo != (platform == settings.PlatformES1488 || platform == settings.PlatformES1869) {
			t.Fatalf("%s: FM audible=%t stereo=%t",
				platform,
				audible,
				stereo)
		}
	}
}

func TestCardAudioPaths(t *testing.T) {
	fm := fmSequence(sequenceCell{inst: 1})
	fm.ChannelSettings[0].Category = s3mfile.ChannelCategoryOPL2Melody
	pcm := s3mSequence([]sequenceCell{{inst: 1}}, false)
	pcm.ST3MasterVolume = 0xa0
	pcm.ChannelSettings[0].Category = s3mfile.ChannelCategoryPCMLeft
	xm := xmSequence([]sequenceCell{{inst: 1}})
	xm.ChannelSettings[0].InitialPanning = 48
	for _, platform := range []settings.Platform{
		settings.PlatformGUS, settings.PlatformGUSMax, settings.PlatformGUSPnP, settings.PlatformPAS, settings.PlatformPAS16,
		settings.PlatformSB1, settings.PlatformSB2, settings.PlatformAWE32, settings.PlatformAWE64,
		settings.PlatformAdLib, settings.PlatformAdLibGold, settings.PlatformWSS,
		settings.PlatformES488, settings.PlatformES688, settings.PlatformES1488, settings.PlatformESS,
		settings.PlatformES1868, settings.PlatformES1869, settings.PlatformES1968,
		settings.PlatformCrystal, settings.PlatformSoundscape, settings.PlatformCovox, settings.PlatformDisney,
	} {
		for _, player := range []settings.Player{settings.PlayerST321, settings.PlayerFT210} {
			user := settings.UserSettings{Platform: platform, Player: player}
			if got := fmEnergy(renderSequenceWithSettings(t, fm, 1, user)[0]) != 0; got != platform.HasFM() {
				t.Fatalf("%s/%s: FM audible=%t",
					player,
					platform,
					got)
			}

			var data song.Data = xm
			if player == settings.PlayerST321 {
				data = pcm
			}

			direct, err := machine.NewMachine(data, user)
			if err != nil {
				t.Fatal(err)
			}

			premix, err := machine.NewMachine(data, user)
			if err != nil {
				t.Fatal(err)
			}

			out := pullOutput(48000)
			out.StereoSeparation = 1
			var raw []byte
			mixed := sampler.NewSampler(48000, 2, 1, func(block *output.PremixData) {
				raw = (mixing.Mixer{Channels: 2}).Flatten(block.SamplesLen, block.Data, block.MixerVolume, sampling.Format16BitLESigned)
			})
			for tick := range 3 {
				mixed.ReusePremix = tick > 0
				if err := direct.Tick(out); err != nil {
					t.Fatal(err)
				}

				if err := premix.Tick(mixed); err != nil {
					t.Fatal(err)
				}

				if !bytes.Equal(raw, out.Stereo.AppendPCM16LE(nil)) {
					t.Fatalf("%s/%s tick %d: direct and premix differ",
						player,
						platform,
						tick)
				}

				if (fmEnergy(out.Stereo.Frames) == 0) != (platform == settings.PlatformAdLib) {
					t.Fatalf("%s/%s tick %d: unexpected PCM routing",
						player,
						platform,
						tick)
				}

				if _, _, _, mono := platform.PCM(1); mono {
					if slices.ContainsFunc(out.Stereo.Frames, func(pair mixing.StereoFrame) bool { return pair[0] != pair[1] }) {
						t.Fatalf("%s/%s: non-mono output",
							player,
							platform)
					}
				}
			}
		}
	}
}

func TestST3DuplicateHardwareChannels(t *testing.T) {
	user := settings.UserSettings{Player: settings.PlayerST321, Platform: settings.PlatformSB16}
	data := s3mSequence([]sequenceCell{{inst: 1}, {inst: 2}}, false)
	data.InitialTempo = 1
	data.ST3MasterVolume = 32
	data.ChannelSettings[0].Category = s3mfile.ChannelCategoryPCMLeft
	want := renderSequenceWithSettings(t, data, 2, user)
	data.NumChannels, data.ChannelOrders = 2, []index.Channel{0, 1}
	data.ChannelSettings = append(data.ChannelSettings, data.ChannelSettings[0])
	event := data.Patterns[0][1].(s3mLayout.Row)[0]
	event.What |= 1
	data.Patterns[0][1] = s3mLayout.Row{s3mChannel.Data{}, event}
	got := renderSequenceWithSettings(t, data, 2, user)
	if !slices.Equal(got[1], want[1]) || data.Patterns[0][1].(s3mLayout.Row)[1] != event || !data.ChannelSettings[1].Enabled {
		t.Fatal("same hardware channel did not replace the previous note or changed the source song")
	}
	user.Cards = []settings.Platform{settings.PlatformGUS, settings.PlatformSB16}
	prepared := data.ST3RackCopy(user.Player, &user).(*s3mLayout.Song)
	front, rear := prepared.ChannelSettings[0], prepared.ChannelSettings[1]
	if !front.Enabled || !rear.Enabled || !front.Memory.Shared.GUSPanning || !rear.Memory.Shared.SoundBlaster || front.Memory.Shared == rear.Memory.Shared {
		t.Fatal("ST3 merged two independent hardware slots or shared card panning")
	}

	if energy := rackEnergy(t, data, user); energy[0]+energy[1] == 0 || energy[2]+energy[3] == 0 {
		t.Fatalf("missing a card after ST3 slot preparation: %v",
			energy)
	}
}

func TestST3SoundBlasterFM(t *testing.T) {
	data := fmSequence(sequenceCell{inst: 1, command: 24, param: 0})
	data.ST3MasterVolume = 128 + 48
	data.ChannelSettings[0].Category = s3mfile.ChannelCategoryOPL2Melody
	user := settings.UserSettings{OpenMPTOPL3: true}
	regular := renderSequenceWithSettings(t, data, 1, user)[0]
	user.Player, user.Platform = settings.PlayerST321, settings.PlatformSB16
	mono := renderSequenceWithSettings(t, data, 1, user)[0]
	stereo := func(pair mixing.StereoFrame) bool { return pair[0] != pair[1] }
	if fmEnergy(mono) == 0 || slices.ContainsFunc(mono, stereo) || !slices.ContainsFunc(regular, stereo) {
		t.Fatal("expected mono AdLib only with the ST3 driver")
	}
}

func TestST3PaulaPlatform(t *testing.T) {
	data := s3mSequence([]sequenceCell{{inst: 1, command: 24, param: 64}}, false)
	data.ST3MasterVolume = 0xa0
	data.ChannelSettings[0].Category = s3mfile.ChannelCategoryPCMLeft
	data.NumChannels = 5
	for slot := 1; slot < data.NumChannels; slot++ {
		setting := data.ChannelSettings[0]
		setting.OutputChannelNum = slot
		data.ChannelSettings = append(data.ChannelSettings, setting)
		data.ChannelOrders = append(data.ChannelOrders, index.Channel(slot))
	}

	event := data.Patterns[0][0].(s3mLayout.Row)[0]
	user := settings.UserSettings{Player: settings.PlayerST321, Platform: settings.PlatformA500}
	render := func(limits bool) []mixing.StereoFrame {
		t.Helper()
		user.UseHardwareLimits = limits
		player, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(48000)
		out.StereoSeparation = 1
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		return out.Stereo.Frames
	}

	for slot := range data.NumChannels {
		row := make(s3mLayout.Row, data.NumChannels)
		row[slot] = event
		row[slot].What |= s3mfile.PatternFlags(slot)
		data.Patterns[0][0] = row
		software := render(false)
		if fmEnergy(software) == 0 || slices.ContainsFunc(software, func(pair mixing.StereoFrame) bool { return pair[1] != 0 }) {
			t.Fatalf("software mix lost ST3 routing for PCM %d",
				slot)
		}

		limited := render(true)
		if (fmEnergy(limited) == 0) != (slot == 4) {
			t.Fatalf("unexpected hardware voice limit at PCM %d",
				slot)
		}

		silent := 1
		if slot == 1 || slot == 2 {
			silent = 0
		}

		for _, pair := range limited {
			if int(pair[silent]*32768) != 0 {
				t.Fatalf("unexpected Paula routing on channel %d: %g",
					slot,
					pair[silent])
			}
		}
	}

	fm := fmSequence(sequenceCell{inst: 1})
	fm.ChannelSettings[0].Category = s3mfile.ChannelCategoryOPL2Melody
	for _, limits := range []bool{false, true} {
		user.UseHardwareLimits = limits
		if fmEnergy(renderSequenceWithSettings(t, fm, 1, user)[0]) != 0 {
			t.Fatal("AdLib played through Paula")
		}
	}
}
