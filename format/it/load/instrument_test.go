package load

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
	"testing"
	"time"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	itblock "github.com/gotracker/goaudiofile/music/tracked/it/block"
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/format/common"
	itPanning "github.com/gotracker/playback/format/it/panning"
	itPeriod "github.com/gotracker/playback/format/it/period"
	itSettings "github.com/gotracker/playback/format/it/settings"
	itVoice "github.com/gotracker/playback/format/it/voice"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/envelope"
	"github.com/gotracker/playback/voice/mixer"
)

func init() {
	machine.RegisterMachine(itSettings.GetMachineSettings[period.Amiga]())
	machine.RegisterMachine(itSettings.GetMachineSettings[period.Hertz]())
	machine.RegisterMachine(itSettings.GetMachineSettings[period.Linear]())
}

func TestITPitchMode(t *testing.T) {
	for _, test := range []struct {
		writer uint16
		stamp  uint32
		want   any
	}{
		{0x0214, 0, itSettings.GetMachineSettings[period.Hertz]()},
		{0x5129, 0, itSettings.GetMachineSettings[period.Amiga]()},
		{0x5130, 0, itSettings.GetMachineSettings[period.Hertz]()},
		{0x5130, 0x35, itSettings.GetMachineSettings[period.Amiga]()},
		{0x5130, 0x36, itSettings.GetMachineSettings[period.Hertz]()},
		{0x1051, 0, itSettings.GetMachineSettings[period.Amiga]()},
		{0x1fff, 5000, itSettings.GetMachineSettings[period.Hertz]()},
	} {
		var file itfile.File
		file.Head.TrackerVersion = test.writer
		binary.LittleEndian.PutUint32(file.Head.Reserved3C[:], test.stamp)
		data, err := convertItFileToSong(&file, nil)
		if err != nil || data.GetMachineSettings() != test.want {
			t.Errorf("writer %04x stamp %d: got %T (%v), want %T",
				test.writer,
				test.stamp,
				data,
				err,
				test.want)
		}
	}
}

func itPitchPlayer(t *testing.T, file *itfile.File, rows uint16, pattern []byte) machine.MachineTicker {
	t.Helper()
	file.Head.OrderCount, file.Head.PatternCount = 1, 1
	file.Head.InitialSpeed, file.Head.InitialTempo = 3, 125
	file.Head.GlobalVolume, file.Head.MixingVolume, file.Head.ChannelVol[0] = 128, 64, 64
	file.Head.TrackerCompatVersion = 0x214
	file.OrderList = []uint8{0}
	file.Patterns = []itfile.PackedPattern{{Length: uint16(len(pattern)), Rows: rows, Data: pattern}}
	data, err := convertItFileToSong(file, nil)
	if err != nil {
		t.Fatal(err)
	}

	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	return player
}

func TestITRenderedPitch(t *testing.T) {
	const transition = 400
	const outputRate = 48000
	for _, test := range []struct {
		name   string
		writer uint16
		flags  itfile.IMPMFlags
		key    itfile.Note
		hz     float64
	}{
		{"reference", 0x0214, itfile.IMPMFlagUseInstruments, 60, 22050},
		{"remapped", 0x0214, itfile.IMPMFlagUseInstruments, 69, 37083},
		{"high", 0x5131, itfile.IMPMFlagUseInstruments, 81, 74167},
		{"legacy", 0x5129, itfile.IMPMFlagUseInstruments, 69, 37188.1875},
		{"linear", 0x0214, itfile.IMPMFlagUseInstruments | itfile.IMPMFlagLinearSlides, 60, 22050},
		{"sample", 0x0214, 0, 60, 22050},
	} {
		t.Run(test.name, func(t *testing.T) {
			var file itfile.File
			file.Head.TrackerVersion, file.Head.Flags = test.writer, test.flags
			if test.flags.IsUseInstruments() {
				header := &itfile.IMPIInstrument{GlobalVolume: 128}
				header.NoteSampleKeyboard[60] = itfile.NoteSample{Note: test.key, Sample: 1}
				file.Instruments = []itfile.IMPIIntf{header}
			}

			raw := make([]byte, 2048)
			for pos := transition; pos < len(raw); pos++ {
				raw[pos] = 96
			}

			file.Samples = []itfile.FullSample{{Header: itfile.Sample{Flags: itfile.SampleFlagSampleExists, Length: uint32(len(raw)), ConvertFlags: 1, GlobalVolume: 64, Volume: 64, C5Speed: 22050}, Data: raw}}
			player := itPitchPlayer(t, &file, 1, []byte{0x81, 3, 60, 1, 0})
			out := sampler.NewSampler(outputRate, 2, 0.5, nil)
			out.Stereo = &mixing.StereoMixer{}
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			frames := out.Stereo.Frames
			first := slices.IndexFunc(frames, func(frame mixing.StereoFrame) bool { return frame[0] > frames[len(frames)-1][0]/2 })
			if want := int(math.Ceil((transition - 0.5) * outputRate / test.hz)); first != want {
				t.Fatalf("step at frame %d, want %d (%g Hz)",
					first,
					want,
					test.hz)
			}
		})
	}
}

func TestITAmigaSlides(t *testing.T) {
	var file itfile.File
	file.Head.TrackerVersion, file.Head.Flags = 0x0214, itfile.IMPMFlagUseInstruments
	header := &itfile.IMPIInstrument{GlobalVolume: 128}
	header.NoteSampleKeyboard[69] = itfile.NoteSample{Note: 69, Sample: 1}
	header.NoteSampleKeyboard[72] = itfile.NoteSample{Note: 72, Sample: 1}
	file.Instruments = []itfile.IMPIIntf{header}
	file.Samples = []itfile.FullSample{{Header: itfile.Sample{Flags: itfile.SampleFlagSampleExists, Length: 16384, GlobalVolume: 64, Volume: 64, C5Speed: 22050}, Data: make([]byte, 16384)}}
	player := itPitchPlayer(t, &file, 3, []byte{
		0x81, 11, 69, 1, 'F' - '@', 1, 0,
		0x81, 9, 72, 'G' - '@', 4, 0,
		0x81, 8, 'G' - '@', 0, 0,
	})
	channel := player.(interface {
		GetChannelPeriod(index.Channel) (period.Hertz, error)
	})
	for tick, want := range []period.Hertz{37083, 37471, 37867, 37867, 39540, 41367, 41367, 43372, 44100} {
		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		if got, err := channel.GetChannelPeriod(0); err != nil || got != want {
			t.Fatalf("tick %d: got %d Hz, want %d (%v)",
				tick,
				got,
				want,
				err)
		}
	}
}

func TestITAmigaSampleChanges(t *testing.T) {
	for _, test := range []struct {
		flags itfile.IMPMFlags
		want  period.Hertz
	}{
		{0, 37083},
		{0x20, 18541},
	} {
		var file itfile.File
		file.Head.TrackerVersion, file.Head.Flags = 0x0214, test.flags
		for _, rate := range []uint32{22050, 11025} {
			file.Samples = append(file.Samples, itfile.FullSample{
				Header: itfile.Sample{Flags: itfile.SampleFlagSampleExists, Length: 16384, GlobalVolume: 64, Volume: 64, C5Speed: rate},
				Data:   make([]byte, 16384),
			})
		}
		player := itPitchPlayer(t, &file, 3, []byte{
			0x81, 3, 60, 1, 0,
			0x81, 2, 2, 0,
			0x81, 11, 69, 1, 'G' - '@', 0x80, 0,
		})
		channel := player.(interface {
			GetChannelPeriod(index.Channel) (period.Hertz, error)
		})
		for row, want := range []period.Hertz{22050, 11025, test.want} {
			for range 3 {
				if err := player.Advance(); err != nil {
					t.Fatal(err)
				}
			}

			if got, err := channel.GetChannelPeriod(0); err != nil || got != want {
				t.Fatalf("flags %02x row %d: got %d Hz, want %d (%v)",
					test.flags,
					row,
					got,
					want,
					err)
			}
		}
	}
}

func TestSchismPortaDates(t *testing.T) {
	if got := common.SchismDate(0x1051, 0); got != 20091101 {
		t.Fatal(got)
	}

	for _, date := range []int{20220429, 20220430, 20231021, 20231022, 20241012, 20241013} {
		epoch := time.Date(2009, 10, 31, 0, 0, 0, 0, time.UTC)
		stamp := time.Date(date/10000, time.Month(date/100%100), date%100, 0, 0, 0, 0, time.UTC)
		days := uint32(stamp.Sub(epoch) / (24 * time.Hour))
		if got := common.SchismDate(0x1fff, days); got != date {
			t.Fatalf("%d got %d",
				date,
				got)
		}
	}
}

func TestITAutoVibratoHeader(t *testing.T) {
	for index, want := range []uint8{0, 1, 2, 3, 8, 0, 0, 0} {
		var sample itfile.FullSample
		sample.Header.Length = 1
		sample.Header.VibratoSpeed, sample.Header.VibratoDepth = 9, 0x87
		sample.Header.VibratoSweep, sample.Header.VibratoType = 53, 0xf8|uint8(index)
		var inst instrument.Instrument[period.Amiga, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]
		inst.Static.PC = itPeriod.AmigaConverter
		var payload instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning]
		if err := addSampleInfoToConvertedInstrument(&inst, &payload, &sample, 1, convertITInstrumentSettings{}, nil); err != nil {
			t.Fatal(err)
		}

		if got := inst.Static.AutoVibrato; got.PC == nil || !got.Enabled || got.Depth != 7 || got.Rate != 9 || got.Sweep != 53 || got.WaveformSelection != want {
			t.Fatalf("index %d: %+v want selector %d",
				index,
				got,
				want)
		}
	}
}

func TestITLegacyEnvelope(t *testing.T) {
	old := itfile.IMPIInstrumentOld{
		Flags:            itfile.IMPIOldFlagUseVolumeLoop | itfile.IMPIOldFlagUseSustainVolumeLoop,
		VolumeLoopStart:  1,
		VolumeLoopEnd:    2,
		SustainLoopStart: 1,
		SustainLoopEnd:   1,
		Fadeout:          32,
	}

	old.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
	old.NodePoints = [25]itfile.NodePoint16{
		{Tick: 0, Magnitude: 80},
		{Tick: 7, Magnitude: 32},
		{Tick: 19, Magnitude: 12},
		{Tick: 255},
		{Tick: 30, Magnitude: 56},
	}

	samples := []itfile.FullSample{
		{
			Header: itfile.Sample{
				Length:       1,
				GlobalVolume: 64,
			},
			Data: []byte{1},
		},
	}

	for _, enabled := range []bool{false, true} {
		if enabled {
			old.Flags |= itfile.IMPIOldFlagUseVolumeEnvelope
		}

		converted, err := convertITInstrumentOldToInstrument(&old, itPeriod.LinearConverter, samples, convertITInstrumentSettings{}, nil)
		if err != nil {
			t.Fatal(err)
		}

		payload := converted[0].Inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
		env := payload.VolEnv
		if payload.FadeOut.Amount != 1.0/16 || env.Enabled != enabled || len(env.Values) != 3 || env.Length != 19 || env.Values[0].Y != 64 || env.Values[1].Length != 12 || env.Values[2].Y != 12 {
			t.Fatalf("legacy envelope: %+v",
				env)
		}

		if pos, _ := env.Loop.CalcPos(20, 19); pos != 7 {
			t.Fatalf("legacy loop at %d",
				pos)
		}
		if pos, _ := env.Sustain.CalcPos(14, 19); pos != 7 {
			t.Fatalf("legacy sustain at %d",
				pos)
		}
	}

	modern := itfile.IMPIInstrument{Fadeout: 32, NoteSampleKeyboard: old.NoteSampleKeyboard, GlobalVolume: 128}
	converted, err := convertITInstrumentToInstrument(&modern, itPeriod.LinearConverter, samples, convertITInstrumentSettings{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	if converted[0].Inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning]).FadeOut.Amount != 1.0/32 {
		t.Fatal("modern fade scale")
	}
}

func TestITMalformedEnvelope(t *testing.T) {
	input := itfile.Envelope{Flags: itfile.EnvelopeFlagEnvelopeOn | itfile.EnvelopeFlagLoopOn, Count: 255, LoopEnd: 32}
	input.NodePoints[0] = itfile.NodePoint24{Tick: 12, Y: -5}
	input.NodePoints[1] = itfile.NodePoint24{Tick: 300, Y: 110}
	input.NodePoints[2].Tick = 20
	var env envelope.Envelope[itVolume.Volume]
	if err := convertEnvelope(&env, &input, convertVolEnvValue); err != nil {
		t.Fatal(err)
	}

	if len(env.Values) != 25 || env.Values[0].Pos != 0 || env.Values[0].Y != 0 || env.Values[1].Y != 64 || env.Values[2].Pos != 532 || env.Values[1].Length != 232 || env.Loop.Enabled() {
		t.Fatalf("malformed envelope: %+v",
			env)
	}

	input.Count = 0
	if err := convertEnvelope(&env, &input, convertVolEnvValue); err != nil || env.Enabled || env.Length != 0 || env.Loop.Enabled() {
		t.Fatalf("empty envelope %+v %v",
			env,
			err)
	}
}

func TestITEnvelopeNodeTicks(t *testing.T) {
	input := itfile.Envelope{Flags: itfile.EnvelopeFlagEnvelopeOn | itfile.EnvelopeFlagLoopOn | itfile.EnvelopeFlagSustainLoopOn, Count: 3, LoopBegin: 1, LoopEnd: 2, SustainLoopBegin: 1, SustainLoopEnd: 1}
	input.NodePoints[1].Tick, input.NodePoints[2].Tick = 8, 20
	var env envelope.Envelope[itVolume.Volume]
	if err := convertEnvelope(&env, &input, convertVolEnvValue); err != nil {
		t.Fatal(err)
	}

	for tick, want := range map[int]int{0: 0, 8: 8, 20: 20, 21: 8, 22: 9} {
		if got, _ := env.Loop.CalcPos(tick, env.Length); got != want {
			t.Fatalf("tick %d: got %d want %d",
				tick,
				got,
				want)
		}
	}

	if got, _ := env.Sustain.CalcPos(100, env.Length); got != 8 {
		t.Fatalf("sustain at %d",
			got)
	}
}

func TestITEmptyOrderDuration(t *testing.T) {
	file := itfile.File{
		Head: itfile.ModuleHeader{
			OrderCount:           2,
			PatternCount:         2,
			InitialSpeed:         2,
			InitialTempo:         125,
			GlobalVolume:         128,
			MixingVolume:         64,
			TrackerCompatVersion: 0x215,
		},
		OrderList: []uint8{0, 1},
		Patterns: []itfile.PackedPattern{
			{Length: 64, Rows: 64, Data: make([]byte, 64)},
			{Length: 1, Rows: 1, Data: []byte{0}},
		},
	}

	data, err := convertItFileToTypedSong[period.Amiga](&file, nil, false)
	if err != nil {
		t.Fatal(err)
	}

	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	clock := player.(interface{ GetPosition() machine.Position })
	for tick := range 129 {
		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		pos := clock.GetPosition()
		if int(pos.Order) != tick/128 || int(pos.Row) != tick/2%64 || pos.Tick != tick%2 {
			t.Fatalf("tick %d: position %+v",
				tick,
				pos)
		}
	}
}

func TestITPitchPanAndDisabledEnvelope(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		header := itfile.IMPIInstrument{
			PitchPanSeparation: 16,
			PitchPanCenter:     60,
			GlobalVolume:       128,
		}

		header.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
		header.PanningEnvelope.Count = 1
		if enabled {
			header.PanningEnvelope.Flags = itfile.EnvelopeFlagEnvelopeOn
		}

		header.VolumeEnvelope.Count = 1
		header.VolumeEnvelope.NodePoints[0].Y = 32
		samples := []itfile.FullSample{{Header: itfile.Sample{Length: 1, GlobalVolume: 64}, Data: []byte{1}}}
		converted, err := convertITInstrumentToInstrument(&header, itPeriod.LinearConverter, samples, convertITInstrumentSettings{}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}

		current := itVoice.New(voice.VoiceConfig[period.Linear, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{
			PC:            itPeriod.LinearConverter,
			InitialVolume: 64,
			InitialMixing: 128,
			PanEnabled:    true,
			InitialPan:    96,
		})
		if err := current.Setup(converted[0].Inst); err != nil {
			t.Fatal(err)
		}

		current.Attack()
		output := current.(voice.RenderSampler[period.Linear])
		for key, pan := range map[note.Semitone]itPanning.Panning{48: 0, 59: 88, 60: 96, 61: 104, 80: 255} {
			if err := current.(voice.PitchPanModulator[itPanning.Panning]).SetPitchPanNote(key); err != nil {
				t.Fatal(err)
			}
			if got := output.GetFinalPan(); got != pan.ToPosition() {
				t.Fatalf("pan envelope %v, key %d: got %v want %v",
					enabled,
					key,
					got,
					pan.ToPosition())
			}
		}

		if output.GetFinalVolume() != 1 {
			t.Fatal("disabled volume envelope affected the note")
		}

		if err := current.(interface{ EnableVolumeEnvelope(bool) error }).EnableVolumeEnvelope(true); err != nil || output.GetFinalVolume() != .5 {
			t.Fatalf("enabling stored node: gain %v, err=%v",
				output.GetFinalVolume(),
				err)
		}
	}
}

func TestITKeyboardSlots(t *testing.T) {
	var file itfile.File
	file.Head.Flags = itfile.IMPMFlagUseInstruments
	header := &itfile.IMPIInstrument{}
	header.NoteSampleKeyboard[0] = itfile.NoteSample{Note: 0, Sample: 1}
	header.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
	header.NoteSampleKeyboard[62] = itfile.NoteSample{Note: 62, Sample: 2}
	file.Instruments = []itfile.IMPIIntf{header, &itfile.IMPIInstrument{}}
	file.Samples = []itfile.FullSample{{}}
	data, err := convertItFileToTypedSong[period.Amiga](&file, nil, false)
	if err != nil {
		t.Fatal(err)
	}

	for _, key := range []note.Semitone{0, 60, 61, 62, 120} {
		inst, pitch := data.GetInstrument(1, key)
		if (inst != nil) != (key == 0 || key == 60) || pitch != key || !data.IsUnmappedKey(2, key) {
			t.Fatalf("key %d: instrument %v, pitch %d",
				key,
				inst,
				pitch)
		}
	}
}

func TestITCompatiblePortaMemory(t *testing.T) {
	for _, flags := range []itfile.IMPMFlags{0, 0x20} {
		var file itfile.File
		file.Head.Flags = flags
		data, err := convertItFileToTypedSong[period.Amiga](&file, nil, false)
		if err != nil {
			t.Fatal(err)
		}

		mem := &data.ChannelSettings[0].Memory
		mem.PortaDown(4)
		if mem.PortaUp(0) != 4 || (mem.PortaToNote(0) == 4) != (flags == 0) {
			t.Fatalf("E04 F00 G00 memory mismatch for flags %02X",
				flags)
		}

		mem.PortaToNote(7)
		if (mem.PortaDown(0) == 7) != (flags == 0) {
			t.Fatalf("G07 E00 memory mismatch for flags %02X",
				flags)
		}
	}
}

func TestITSampleGainAndRate(t *testing.T) {
	for _, test := range []struct {
		sample  itfile.Volume
		inst    itfile.FineVolume
		channel itVolume.FineVolume
		want    volume.Volume
	}{
		{0, 128, 128, 0},
		{64, 0, 128, 0},
		{32, 64, 128, 0.25},
		{32, 64, 64, 0.125},
		{64, 128, 128, 1},
	} {
		var mono sampling.Pos
		for _, flags := range []itfile.SampleFlags{0, itfile.SampleFlagStereo} {
			header := itfile.IMPIInstrument{GlobalVolume: test.inst}
			header.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
			samples := []itfile.FullSample{
				{
					Header: itfile.Sample{
						Length:       256,
						Flags:        flags,
						GlobalVolume: test.sample,
						Volume:       64,
						C5Speed:      11025,
					},
				},
			}

			converted, err := convertITInstrumentToInstrument(&header, itPeriod.LinearConverter, samples, convertITInstrumentSettings{}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}

			inst := converted[0].Inst
			current := itVoice.New(voice.VoiceConfig[period.Linear, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{
				PC:            itPeriod.LinearConverter,
				InitialVolume: 64,
				InitialMixing: test.channel,
			})
			if err := current.Setup(inst); err != nil {
				t.Fatal(err)
			}

			if err := current.(voice.FreqModulator[period.Linear]).SetPeriod(itPeriod.LinearConverter.GetPeriod(note.Normal(60))); err != nil {
				t.Fatal(err)
			}

			current.Attack()
			source := current.(voice.RenderSampler[period.Linear])
			if source.GetFinalVolume() != test.want || source.GetSampleRate() != 11025 {
				t.Fatalf("%+v flags=%d: gain %v rate %v",
					test,
					flags,
					source.GetFinalVolume(),
					source.GetSampleRate())
			}

			if err := voice.AdvanceAndTick(current, itPeriod.LinearConverter, mixer.Details{SampleRate: 48000, Samples: 127}); err != nil {
				t.Fatal(err)
			}

			pos, err := source.GetPos()
			if err != nil || pos.Pos == 0 || flags != 0 && pos != mono {
				t.Fatalf("mono=%v flags=%d cursor=%v err=%v",
					mono,
					flags,
					pos,
					err)
			}

			mono = pos
		}
	}
}

func TestITEchoSavedVersion(t *testing.T) {
	if _, ok := any(&itfile.File{}).(interface{ LastSavedVersion() uint32 }); !ok {
		t.Skip("reader does not expose the OpenMPT saved version")
	}

	for _, version := range []uint32{0, 0x0126ffff, 0x01270000, 0x013005ff, 0x01300600} {
		header := itfile.ModuleHeader{IMPM: [4]byte{'I', 'M', 'P', 'M'}, TrackerVersion: 0x5130}
		copy(header.Reserved3C[:], "OMPT")
		var raw bytes.Buffer
		for _, part := range []any{header, []byte("FX04"), uint32(156), []byte("OMXD"), uint32(0xef3e932c), [120]byte{}, uint32(24), [6]float32{0, 0.3, 0.6, 0.25, 0.75, 1}, []byte("STPMVWSL"), uint16(4), version} {
			if err := binary.Write(&raw, binary.LittleEndian, part); err != nil {
				t.Fatal(err)
			}
		}

		file, err := itfile.Read(&raw)
		if err != nil {
			t.Fatal(err)
		}

		data, err := convertItFileToTypedSong[period.Linear](file, nil, true)
		if err != nil {
			t.Fatal(err)
		}

		want := float32(0.25)
		if version == 0 || version >= 0x01270000 && version < 0x01300600 {
			want = 499.0 / 1999
		}

		if effect, ok := data.FilterPlugins[4].Params.(filter.EchoFilterSettings); !ok || effect.LeftDelay != want {
			t.Fatalf("version %08x: Echo %+v, want left delay %v",
				version,
				effect,
				want)
		}
	}
}

func TestITEchoIdentity(t *testing.T) {
	var raw bytes.Buffer
	if err := binary.Write(&raw, binary.LittleEndian, [6]float32{0, 0.3, 0.6, 0.25, 0.75, 1}); err != nil {
		t.Fatal(err)
	}

	fx := &itblock.FX{PluginType: itblock.PluginTypeDMO, Data: raw.Bytes(), DataLength: 24}
	copy(fx.Identifier[:], "FX04")
	copy(fx.LibraryName[:], "renamed")
	copy(fx.UserPluginName[:], "delay send")
	binary.LittleEndian.PutUint32(fx.UniqueID[:], 0xef3e932c)
	for _, test := range []struct {
		tracker, patch uint16
		legacy         bool
	}{
		{0x0215, 0, false},
		{0x5126, 0, false},
		{0x5127, 0, true},
		{0x5130, 0x05ff, true},
		{0x5130, 0x0600, false},
		{0x5131, 0, false},
	} {
		file := &itfile.File{Blocks: []itblock.Block{fx}}
		file.Head.TrackerVersion = test.tracker
		binary.LittleEndian.PutUint16(file.Head.Reserved3C[:], test.patch)
		data, err := convertItFileToTypedSong[period.Linear](file, nil, true)
		if err != nil {
			t.Fatal(err)
		}

		want := filter.EchoFilterSettings{WetDryMix: 0.3, Feedback: 0.6, LeftDelay: 0.25, RightDelay: 0.75, PanDelay: 1}
		if test.legacy {
			want.LeftDelay, want.RightDelay = 499.0/1999, 1499.0/1999
		}

		if got := data.FilterPlugins[4]; got.Name != "echo" || got.Params != want {
			t.Fatalf("version %+v: got %+v, want %+v",
				test,
				got,
				want)
		}
	}

	copy(fx.UserPluginName[:], "Echo\x00")
	copy(fx.LibraryName[:], "Echo\x00")
	fx.PluginType = itblock.PluginTypeVST
	if _, err := decodeFilter(fx, 0); err == nil {
		t.Fatal("VST mistaken for DMO")
	}

	fx.PluginType = itblock.PluginTypeDMO
	fx.UniqueID[0]++
	if _, err := decodeFilter(fx, 0); err == nil {
		t.Fatal("unrelated DMO named Echo was accepted")
	}

	fx.UniqueID[0]--
	fx.Data = fx.Data[:23]
	if _, err := decodeFilter(fx, 0); err == nil {
		t.Fatal("short state accepted")
	}
}

func TestITInstrumentEchoSlot(t *testing.T) {
	inst := itfile.IMPIInstrument{MidiChannel: 0x82}
	inst.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
	plugins := map[int]filter.Info{1: {Name: "echo", Params: filter.EchoFilterSettings{WetDryMix: 1}}}
	samples := []itfile.FullSample{{Header: itfile.Sample{Length: 1}}}
	converted, err := convertITInstrumentToInstrument(&inst, itPeriod.LinearConverter, samples, convertITInstrumentSettings{}, plugins, nil)
	if err != nil {
		t.Fatal(err)
	}

	if got := converted[0].Inst.Static; got.PluginSlot != 2 || got.PluginFilter.Name != "" {
		t.Fatalf("instrument slot %d, per-voice filter %q",
			got.PluginSlot,
			got.PluginFilter.Name)
	}
}

func TestITFilterEnableBits(t *testing.T) {
	for _, test := range []struct {
		cutoff, resonance, flags byte
		enabled                  bool
	}{
		{0x90, 0, 0, true},
		{0, 0x90, 0, true},
		{0x10, 0x7f, 0, false},
		{0, 0, 0, false},
		{0, 0, 1, false},
		{0, 0, 0x81, true},
	} {
		inst := itfile.IMPIInstrument{InitialFilterCutoff: test.cutoff, InitialFilterResonance: test.resonance}
		inst.PitchEnvelope.Flags = itfile.EnvelopeFlags(test.flags)
		inst.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
		samples := []itfile.FullSample{{Header: itfile.Sample{Length: 1}}}
		converted, err := convertITInstrumentToInstrument(&inst, itPeriod.LinearConverter, samples, convertITInstrumentSettings{}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}

		if info := converted[0].Inst.GetVoiceFilterInfo(); (info.Name == "itresonant") != test.enabled {
			t.Fatalf("cutoff=%02X resonance=%02X: filter %q",
				test.cutoff,
				test.resonance,
				info.Name)
		}
	}
}

func TestITOffsetWriterVersion(t *testing.T) {
	for _, version := range []uint16{0x100, 0x1ff, 0x200, 0x215} {
		var file itfile.File
		file.Head.TrackerVersion = version
		data, err := convertItFileToTypedSong[period.Amiga](&file, nil, false)
		if err != nil {
			t.Fatal(err)
		}

		if data.ChannelSettings[0].Memory.Shared.IgnoreHighOffset != (version < 0x200) {
			t.Fatalf("wrong SAx handling for writer %04X",
				version)
		}
	}
}

func TestITHeaderAndSamplePan(t *testing.T) {
	for _, test := range []struct {
		raw  byte
		want itPanning.Panning
	}{
		{0, 0},
		{32, 128},
		{64, 255},
	} {
		var file itfile.File
		file.Head.Flags = itfile.IMPMFlagStereo
		file.Head.ChannelPan[0] = itfile.PanValue(test.raw | 0x80)
		data, err := convertItFileToTypedSong[period.Amiga](&file, nil, false)
		if err != nil {
			t.Fatal(err)
		}

		if ch := data.ChannelSettings[0]; !ch.Muted || ch.GetInitialPanning() != test.want {
			t.Fatalf("header pan %d: muted=%t pan=%d",
				test.raw,
				ch.Muted,
				ch.GetInitialPanning())
		}

		for _, flag := range []byte{0, 0x80} {
			var sample itfile.FullSample
			sample.Header.Length = 1
			sample.Header.DefaultPan = itfile.SamplePanValue(flag | test.raw)
			var inst instrument.Instrument[period.Amiga, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]
			var pcm instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning]
			if err := addSampleInfoToConvertedInstrument(&inst, &pcm, &sample, 1, convertITInstrumentSettings{}, nil); err != nil {
				t.Fatal(err)
			}

			if pan, set := pcm.Panning.Get(); set != (flag != 0) || set && pan != test.want {
				t.Fatalf("sample pan %02X: set=%t pan=%d",
					sample.Header.DefaultPan,
					set,
					pan)
			}
		}
	}
}

func TestConvertPanEnvValueScalesToPanRange(t *testing.T) {
	tests := []struct {
		in   int8
		want itPanning.Panning
	}{
		{-32, 0},
		{0, itPanning.DefaultPanning},
		{32, itPanning.MaxPanning},
	}

	for _, tt := range tests {
		got := convertPanEnvValue(tt.in)
		if got != tt.want {
			t.Fatalf("convertPanEnvValue(%d) = %d, want %d", tt.in, got, tt.want)
		}
	}
}
