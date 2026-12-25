package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"testing"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	modfile "github.com/gotracker/goaudiofile/music/tracked/mod"
	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	xmfile "github.com/gotracker/goaudiofile/music/tracked/xm"
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/format"
	itChannel "github.com/gotracker/playback/format/it/channel"
	itLayout "github.com/gotracker/playback/format/it/layout"
	itPan "github.com/gotracker/playback/format/it/panning"
	itSettings "github.com/gotracker/playback/format/it/settings"
	itVolume "github.com/gotracker/playback/format/it/volume"
	s3mChannel "github.com/gotracker/playback/format/s3m/channel"
	s3mLayout "github.com/gotracker/playback/format/s3m/layout"
	s3mLoad "github.com/gotracker/playback/format/s3m/load"
	s3mPan "github.com/gotracker/playback/format/s3m/panning"
	s3mSettings "github.com/gotracker/playback/format/s3m/settings"
	s3mSystem "github.com/gotracker/playback/format/s3m/system"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	xmChannel "github.com/gotracker/playback/format/xm/channel"
	xmLayout "github.com/gotracker/playback/format/xm/layout"
	xmLoad "github.com/gotracker/playback/format/xm/load"
	xmPan "github.com/gotracker/playback/format/xm/panning"
	xmPeriod "github.com/gotracker/playback/format/xm/period"
	xmSettings "github.com/gotracker/playback/format/xm/settings"
	xmSystem "github.com/gotracker/playback/format/xm/system"
	xmVolume "github.com/gotracker/playback/format/xm/volume"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/output"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/instruction"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/quirks"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/envelope"
	"github.com/gotracker/playback/voice/loop"
	"github.com/gotracker/playback/voice/pcm"
	"github.com/gotracker/playback/voice/types"
)

type sequenceCell struct {
	inst    byte
	command byte
	param   byte
	volume  byte
}

func sequenceSample(inst int) pcm.Sample {
	raw := make([]byte, 509)
	for frame := range raw {
		value := 32 + frame%80
		if inst == 2 {
			value = -value
		}

		raw[frame] = byte(value)
	}

	return pcm.NewSample(raw, len(raw), 1, pcm.SampleDataFormat8BitSigned)
}

func trackerSequence(format string, rows []sequenceCell) song.Data {
	switch format {
	case "it":
		data := (itWorkload{channels: 1, speed: 6, noteRows: 64}).song()
		for idx, inst := range data.Instruments[:2] {
			inst.Static.Volume = 64
			inst.Inst = &instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning]{Sample: sequenceSample(idx + 1), Loop: &loop.Normal{Settings: loop.Settings{End: 509}}}
		}

		for row, cell := range rows {
			var event itChannel.Data[period.Linear]
			if cell.inst != 0 {
				event.What, event.Note, event.Instrument = itfile.ChannelDataFlagNote|itfile.ChannelDataFlagInstrument, 60, cell.inst
			}

			if cell.command != 0 {
				event.What |= itfile.ChannelDataFlagCommand
				event.Effect, event.EffectParameter = itChannel.Command(cell.command), itChannel.DataEffect(cell.param)
			}

			data.Patterns[0][row] = itLayout.Row[period.Linear]{event}
		}

		return data
	case "xm":
		return xmSequence(rows)
	default:
		return s3mSequence(rows, format == "mod")
	}
}

func xmSequence(rows []sequenceCell) *xmLayout.Song[period.Linear] {
	var data xmLayout.Song[period.Linear]
	data.System, data.MS = xmSystem.XMSystem, xmSettings.GetMachineSettings[period.Linear]()
	data.GlobalVolume, data.MixingVolume = 64, 64
	data.InitialBPM, data.InitialTempo = 125, 6
	data.OrderList = []index.Pattern{0}
	data.ChannelSettings = []xmLayout.ChannelSetting{{Enabled: true, InitialVolume: 64, InitialPanning: xmPan.DefaultPanning, Memory: xmChannel.Memory{Shared: &xmChannel.SharedMemory{}}}}
	for number := 1; number <= 2; number++ {
		payload := &instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning]{Sample: sequenceSample(number), Loop: &loop.Normal{Settings: loop.Settings{End: 509}}}
		inst := &instrument.Instrument[period.Linear, xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning]{Inst: payload, SampleRate: 8363}
		inst.Static.ID = xmChannel.SampleID{InstID: uint8(number), SampID: uint8(number - 1)}
		inst.Static.Volume, inst.Static.PC = 64, data.MS.PeriodConverter
		inst.Static.AutoVibrato.PC = inst.Static.PC
		inst.Static.AutoVibrato.FactoryName = "vibrato"
		data.Instruments = append(data.Instruments, inst)
	}

	pattern := make(song.Pattern, len(rows))
	for row, cell := range rows {
		var event xmChannel.Data[period.Linear]
		if cell.inst != 0 {
			event.What, event.Note, event.Instrument = 3, 49, cell.inst
		}

		if cell.command != 0 {
			event.What |= 0x18
			event.Effect, event.EffectParameter = xmChannel.Command(cell.command), xmChannel.DataEffect(cell.param)
		}

		if cell.volume != 0 {
			event.What |= 4
			event.Volume = xmVolume.VolEffect(0x10 + cell.volume)
		}

		pattern[row] = xmLayout.Row[period.Linear]{event}
	}

	data.Patterns = []song.Pattern{pattern}
	return &data
}

func s3mSequence(rows []sequenceCell, mod bool) *s3mLayout.Song {
	var data s3mLayout.Song
	data.System, data.MS = s3mSystem.S3MSystem, s3mSettings.GetMachineSettings(false)
	data.GlobalVolume, data.MixingVolume = 64, 64
	data.InitialBPM, data.InitialTempo = 125, 6
	data.OrderList, data.ChannelOrders, data.NumChannels = []index.Pattern{0}, []index.Channel{0}, 1
	data.ChannelSettings = []s3mLayout.ChannelSetting{{Enabled: true, InitialVolume: 64, PanEnabled: true, InitialPanning: s3mPan.DefaultPanning, Memory: s3mChannel.Memory{Shared: &s3mChannel.SharedMemory{ModCompatibility: mod}}}}
	for number := 1; number <= 2; number++ {
		payload := &instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning]{Sample: sequenceSample(number), Loop: &loop.Normal{Settings: loop.Settings{End: 509}}}
		inst := &instrument.Instrument[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning]{Inst: payload, SampleRate: 8363}
		inst.Static.ID = s3mChannel.InstID(number)
		inst.Static.Volume, inst.Static.PC = 64, data.MS.PeriodConverter
		data.Instruments = append(data.Instruments, inst)
	}

	pattern := make(song.Pattern, len(rows))
	for row, cell := range rows {
		var event s3mChannel.Data
		if cell.inst != 0 {
			event.What, event.Note, event.Instrument = s3mfile.PatternFlagNote, 0x40, cell.inst
		}

		if cell.command != 0 {
			event.What |= s3mfile.PatternFlagCommand
			event.Command, event.Info = cell.command, s3mChannel.DataEffect(cell.param)
		}

		if cell.volume != 0 {
			event.What |= s3mfile.PatternFlagVolume
			event.Volume = s3mVolume.Volume(cell.volume)
		}

		pattern[row] = s3mLayout.Row{event}
	}

	data.Patterns = []song.Pattern{pattern}
	return &data
}

func commandSequence(format string, command, param, volPan byte) song.Data {
	data := trackerSequence(format, []sequenceCell{{}, {inst: 1, command: command, param: param}, {inst: 2}})
	orders := []index.Pattern{0, 0}
	switch data := data.(type) {
	case *itLayout.Song[period.Linear]:
		data.InitialTempo, data.OrderList = 1, orders
		data.ChannelSettings = append(data.ChannelSettings, data.ChannelSettings[0])
		cell := data.Patterns[0][1].(itLayout.Row[period.Linear])[0]
		if volPan != 0 {
			cell.What |= itfile.ChannelDataFlagVolPan
			cell.VolPan = volPan
		}

		data.Patterns[0][1] = itLayout.Row[period.Linear]{{What: itfile.ChannelDataFlagNote | itfile.ChannelDataFlagInstrument, Note: 65, Instrument: 1}, cell}
	case *xmLayout.Song[period.Linear]:
		data.InitialTempo, data.OrderList = 1, orders
		data.ChannelSettings = append(data.ChannelSettings, data.ChannelSettings[0])
		cell := data.Patterns[0][1].(xmLayout.Row[period.Linear])[0]
		data.Patterns[0][1] = xmLayout.Row[period.Linear]{{What: 3, Note: 54, Instrument: 1}, cell}
	case *s3mLayout.Song:
		data.InitialTempo, data.OrderList = 1, orders
		data.ChannelSettings = append(data.ChannelSettings, data.ChannelSettings[0])
		data.NumChannels, data.ChannelOrders = 2, []index.Channel{0, 1}
		cell := data.Patterns[0][1].(s3mLayout.Row)[0]
		cell.What |= 1
		data.Patterns[0][1] = s3mLayout.Row{{What: s3mfile.PatternFlagNote, Note: 0x45, Instrument: 1}, cell}
	}

	return data
}

func TestUnhandledCommands(t *testing.T) {
	for _, test := range []struct {
		format string
		cmd    byte
		param  byte
		volPan byte
		want   string
	}{
		{"it", 0xff, 0xab, 0, "IT order 1 row 1 channel 1: unhandled effect 0xFF 0xAB"},
		{"it", 'M' - '@', 32, 0x7d, "IT order 1 row 1 channel 1: unhandled volume command 0x7D"},
		{"xm", 0xfe, 0x03, 0, "XM order 1 row 1 channel 1: unhandled effect 0xFE 0x03"},
		{"xm", 0x21, 0x30, 0, "XM order 1 row 1 channel 1: unhandled effect 0x21 0x30"},
		{"s3m", 0x1f, 0x48, 0, "S3M order 1 row 1 channel 1: unhandled effect 0x1F 0x48"},
		{"s3m", 'X' - '@', 0x81, 0, ""},
		{"xm", 0x21, 0x00, 0, ""},
	} {
		t.Run(fmt.Sprintf("%s-%02X-%02X", test.format, test.cmd, test.param), func(t *testing.T) {
			var user settings.UserSettings
			user.Reset()
			user.Start.Order.Set(1)
			user.LongChannelOutput = true
			user.EnableNewNoteActions = false
			var controlCommand byte
			if test.volPan != 0 {
				controlCommand = test.cmd
			}

			control := renderSequence(t, commandSequence(test.format, controlCommand, test.param, 0), 3)
			for _, ignore := range []bool{false, true} {
				user.IgnoreUnknownEffect = ignore
				for _, render := range []bool{false, true} {
					player, err := machine.NewMachine(commandSequence(test.format, test.cmd, test.param, test.volPan), user)
					if err != nil {
						t.Fatal(err)
					}

					out := pullOutput(8000)
					for row, expected := range control {
						if render {
							err = player.Tick(out)
						} else {
							err = player.Advance()
						}

						if row == 1 && !ignore && test.want != "" {
							if err == nil || err.Error() != test.want {
								t.Fatalf("render=%v: got %v, want %s",
									render,
									err,
									test.want)
							}

							break
						}

						if err != nil {
							t.Fatalf("row %d, ignore=%v, render=%v: %v",
								row,
								ignore,
								render,
								err)
						}

						if render && (!slices.Equal(out.Stereo.Frames, expected) || row > 0 && fmEnergy(expected) == 0) {
							t.Fatalf("row %d, ignore=%v: audio differs from control or unexpectedly silent",
								row,
								ignore)
						}
					}
				}
			}
		})
	}
}

func TestXMUnhandledVolumeCommand(t *testing.T) {
	for _, ignore := range []bool{false, true} {
		var user settings.UserSettings
		user.Reset()
		user.IgnoreUnknownEffect = ignore
		player, err := machine.NewMachine(xmSequence([]sequenceCell{{}}), user)
		if err != nil {
			t.Fatal(err)
		}

		command := xmChannel.UnhandledVolCommand[period.Linear]{Vol: 0x5f}
		err = command.RowStart(0, player.(machine.Machine[period.Linear, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning]))
		if ignore && err != nil || !ignore && (err == nil || err.Error() != "XM order 0 row 0 channel 0: unhandled volume command 0x5F") {
			t.Fatalf("ignore=%v: got %v",
				ignore,
				err)
		}
	}
}

func TestS3MTunedPlayback(t *testing.T) {
	const outputRate = 48000
	const transition = 600
	raw := make([]byte, 2048)
	for idx := transition; idx < len(raw); idx++ {
		raw[idx] = 96
	}

	for _, test := range []struct {
		key   s3mfile.Note
		rate  frequency.Frequency
		pitch int
	}{
		{0x49, 22050, 385},
		{0x52, 22050, 289},
		{0x54, 22050, 257},
		{0x56, 22050, 229},
		{0x59, 22050, 192},
		{0x5b, 22050, 172},
		{0x49, 24050, 353},
	} {
		data := s3mSequence([]sequenceCell{{inst: 1}}, false)
		data.Patterns[0][0].(s3mLayout.Row)[0].Note = test.key
		data.Instruments[0].SampleRate = test.rate
		data.Instruments[0].Inst = &instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning]{Sample: pcm.NewSample(raw, len(raw), 1, pcm.SampleDataFormat8BitSigned)}
		var user settings.UserSettings
		user.Reset()
		player, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(outputRate)
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		frames := out.Stereo.Frames
		first := slices.IndexFunc(frames, func(frame mixing.StereoFrame) bool { return frame[0] > frames[len(frames)-1][0]/2 })
		sampleHz := float64(8363*1712*16/test.pitch) / 16
		want := int(math.Ceil((transition - 0.5) * outputRate / sampleHz))
		if first != want {
			t.Errorf("note %02x at %v: transition at frame %d, want %d (period %d)",
				test.key,
				test.rate,
				first,
				want,
				test.pitch)
		}
	}
}

func TestS3MTunedSlides(t *testing.T) {
	data := s3mSequence([]sequenceCell{
		{inst: 1, command: 'F' - '@', param: 1},
		{inst: 1, command: 'G' - '@', param: 4},
	}, false)
	data.Instruments[0].SampleRate = 22050
	data.Patterns[0][0].(s3mLayout.Row)[0].Note = 0x49
	target := &data.Patterns[0][1].(s3mLayout.Row)[0]
	target.Note, target.Instrument = 0x52, 0
	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	channel := player.(interface {
		GetChannelPeriod(index.Channel) (period.Amiga, error)
	})
	out := pullOutput(44100)
	for tick, want := range []period.Amiga{385, 381, 377, 373, 369, 365, 365, 349, 333, 317, 301, 289} {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		if got, err := channel.GetChannelPeriod(0); err != nil || got != want {
			t.Fatalf("tick %d: period %d, want %d, err %v",
				tick,
				got,
				want,
				err)
		}
	}
}

func fmSequence(rows ...sequenceCell) *s3mLayout.Song {
	data := s3mSequence(rows, false)
	data.ChannelSettings[0].Category = s3mfile.ChannelCategoryPCMLeft
	operator := instrument.OPL2OperatorData{FrequencyMultiplier: 1, AttackRate: 15, Sustain: true, SustainLevel: 15, ReleaseRate: 1, Volume: 63}
	data.Instruments[0].Inst = &instrument.OPL2{Modulator: operator, Carrier: operator}
	return data
}

func TestS3MMutedEffectOverride(t *testing.T) {
	data := s3mSequence([]sequenceCell{{command: 'A' - '@', param: 1}, {}}, false)
	data.ChannelSettings[0].Muted = true
	for _, skip := range []bool{true, false, true} {
		var user settings.UserSettings
		user.Quirks.DoNotProcessEffectsOnMutedChannelsOverride.Set(skip)
		player, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		for range 2 {
			if err := player.Advance(); err != nil {
				t.Fatal(err)
			}
		}

		pos := player.(interface{ GetPosition() machine.Position }).GetPosition()
		if (pos.Row == 0) != skip {
			t.Fatalf("skip-muted-effects=%t: unexpected position %+v",
				skip,
				pos)
		}
	}
}

func TestS3MSoundBlasterMix(t *testing.T) {
	for _, rate := range []int{44100, 48000} {
		render := func(data *s3mLayout.Song, user settings.UserSettings) []mixing.StereoFrame {
			t.Helper()
			player, err := machine.NewMachine(data, user)
			if err != nil {
				t.Fatal(err)
			}

			out := pullOutput(rate)
			var frames []mixing.StereoFrame
			for range 3 {
				if err := player.Tick(out); err != nil {
					t.Fatal(err)
				}

				frames = append(frames, out.Stereo.Frames...)
			}

			return frames
		}

		play := func(data *s3mLayout.Song, enabled bool) []mixing.StereoFrame {
			return render(data, settings.UserSettings{SoundBlasterFilter: enabled})
		}

		var forced settings.UserSettings
		forced.SoundBlasterFilterOverride.Set(true)
		for _, sweep := range []bool{false, true} {
			data := s3mSequence([]sequenceCell{{inst: 1}}, false)
			shared := data.ChannelSettings[0].Memory.Shared
			shared.SoundBlaster = true
			data.NumChannels = 2
			data.ChannelOrders = []index.Channel{0, 1}
			data.ChannelSettings = append(data.ChannelSettings, data.ChannelSettings[0])
			data.ChannelSettings[1].InitialPanning = 2
			row := data.Patterns[0][0].(s3mLayout.Row)
			data.Patterns[0][0] = append(row, row[0])
			raw := make([]byte, rate/10)
			raw[0], raw[rate/50-1] = 64, 64
			if sweep {
				for idx := range raw {
					seconds := float64(idx) / float64(rate)
					raw[idx] = byte(int8(64 * math.Sin(2*math.Pi*seconds*(100+100000*seconds))))
				}
			}

			data.Instruments[0].SampleRate = frequency.Frequency(rate)
			data.Instruments[0].Inst = &instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning]{Sample: pcm.NewSample(raw, len(raw), 1, pcm.SampleDataFormat8BitSigned)}
			dry := play(data, true)
			manual := render(data, forced)
			shared.LowPassFilterEnable = true
			if fmEnergy(dry) == 0 || !slices.Equal(dry, play(data, false)) {
				t.Fatalf("%d sweep=%t: default and flag-off differ or are silent",
					rate,
					sweep)
			}

			wet := mixing.StereoMixer{Frames: play(data, true)}
			if !slices.Equal(manual, wet.Frames) {
				t.Fatal("explicit filter did not supersede a clear header flag")
			}

			if slices.Equal(wet.Frames, dry) {
				t.Fatal("no filter response")
			}

			var reference filter.SoundBlasterLPF
			reference.SetPlaybackRate(rate)
			for idx, pair := range dry {
				for side, sample := range pair {
					want := reference.ProcessChannel(side, sample)
					if math.Abs(float64(wet.Frames[idx][side]-want)) > 1e-6 {
						t.Fatalf("%d sweep=%t frame %d side %d: got %g, want %g",
							rate,
							sweep,
							idx,
							side,
							wet.Frames[idx][side],
							want)
					}
				}
			}

			for _, reuse := range []bool{false, true} {
				player, err := machine.NewMachine(data, settings.UserSettings{SoundBlasterFilter: true})
				if err != nil {
					t.Fatal(err)
				}

				var result []byte
				out := sampler.NewSampler(rate, 2, pullOutput(rate).StereoSeparation, func(block *output.PremixData) {
					if len(block.Data) != 1 || len(block.Data[0]) != 1 {
						t.Fatal("expected a single PCM bus")
					}

					result = append(result, (mixing.Mixer{Channels: 2}).Flatten(block.SamplesLen, block.Data, block.MixerVolume, sampling.Format16BitLESigned)...)
				})
				out.ReusePremix = reuse
				for range 3 {
					if err := player.Tick(out); err != nil {
						t.Fatal(err)
					}
				}

				if !bytes.Equal(result, wet.AppendPCM16LE(nil)) {
					t.Fatalf("%d sweep=%t reuse=%t: premix differs",
						rate,
						sweep,
						reuse)
				}
			}

			shared.SoundBlaster = false
			if !slices.Equal(dry, play(data, true)) || !slices.Equal(dry, render(data, forced)) {
				t.Fatal("GUS filtered")
			}
		}

		for _, data := range []*s3mLayout.Song{fmSequence(sequenceCell{inst: 1}), s3mSequence([]sequenceCell{{inst: 1}}, true)} {
			shared := data.ChannelSettings[0].Memory.Shared
			shared.SoundBlaster, shared.LowPassFilterEnable = true, true
			for _, user := range []settings.UserSettings{{}, {DualOPL2: true}, {OpenMPTOPL3: true}} {
				dry := render(data, user)
				user.SoundBlasterFilter = true
				if fmEnergy(dry) == 0 || !slices.Equal(dry, render(data, user)) {
					t.Fatalf("%d MOD=%t dual=%t OPL3=%t: AdLib or MOD filtered",
						rate,
						shared.ModCompatibility,
						user.DualOPL2,
						user.OpenMPTOPL3)
				}
			}
		}
	}
}

func TestS3MFMBytes(t *testing.T) {
	play := func(kind, gain, override byte) []mixing.StereoFrame {
		header := s3mfile.ModuleHeader{SCRM: [4]byte{'S', 'C', 'R', 'M'}, Type: 16, Reserved1C: 26, OrderCount: 2, InstrumentCount: 1, PatternCount: 1, TrackerVersion: 0x1303, FileFormatInformation: 2, GlobalVolume: 64, InitialSpeed: 6, InitialTempo: 125, MixingVolume: 0xc0}
		patch := s3mfile.SCRSAdlibHeader{Volume: s3mfile.Volume(gain), C2Spd: s3mfile.HiLo32{Lo: 8363}, SCRI: [4]byte{'S', 'C', 'R', 'I'}}
		patch.OPL2 = s3mfile.OPL2Specs{Modulat0: 0x21, Carrier0: 0x21, Modulat2: 0xf0, Carrier2: 0xf0, Modulat3: 1, Carrier3: 1}
		pattern := []byte{0x20, 0x40, 1}
		if override != 0 {
			pattern[0] |= 0x40
			pattern = append(pattern, override)
		}

		var raw bytes.Buffer
		for _, part := range []any{header, [32]s3mfile.ChannelSetting{24}, [2]byte{0, 255}, [2]uint16{7, 12}, [10]byte{}, s3mfile.SCRSHeader{Type: s3mfile.SCRSType(kind)}, patch, uint16(len(pattern) + 66), pattern, [64]byte{}} {
			if err := binary.Write(&raw, binary.LittleEndian, part); err != nil {
				t.Fatal(err)
			}
		}

		data, err := s3mLoad.S3M(bytes.NewReader(raw.Bytes()), nil)
		if err != nil {
			t.Fatal(err)
		}

		return renderSequence(t, data, 1)[0]
	}

	full := play(2, 64, 0)
	if fmEnergy(full) == 0 || !slices.Equal(full, play(2, 65, 0)) || !slices.Equal(full, play(2, 255, 0)) {
		t.Fatal("AdLib header volume not clamped")
	}

	if quiet := play(2, 255, 16); !slices.Equal(quiet, play(2, 16, 0)) || fmEnergy(quiet) >= fmEnergy(full)/2 {
		t.Fatal("AdLib volume column did not override default")
	}

	for kind := byte(3); kind <= 7; kind++ {
		if fmEnergy(play(kind, 64, 0)) != 0 {
			t.Fatalf("rhythm patch %d sounded as melodic",
				kind)
		}
	}
}

func rhythmSong(t *testing.T, kinds ...byte) *s3mLayout.Song {
	t.Helper()
	header := s3mfile.ModuleHeader{SCRM: [4]byte{'S', 'C', 'R', 'M'}, Type: 16, Reserved1C: 26, OrderCount: 2, InstrumentCount: uint16(len(kinds)), PatternCount: 1, TrackerVersion: 0x1303, FileFormatInformation: 2, GlobalVolume: 64, InitialSpeed: 1, InitialTempo: 125, MixingVolume: 0xc0}
	var channels [32]s3mfile.ChannelSetting
	for slot := range channels {
		channels[slot] = 255
	}

	var pattern []byte
	pointers := make([]uint16, len(kinds)+1)
	for idx, kind := range kinds {
		channels[idx] = s3mfile.ChannelSetting(25 + kind - 3)
		if kind == 2 {
			channels[idx] = 16
		}

		pointers[idx] = uint16(7 + 5*idx)
		pattern = append(pattern, 0x20|byte(idx), 0x40, byte(idx+1))
	}

	pointers[len(kinds)] = uint16(7 + 5*len(kinds))
	var raw bytes.Buffer
	write := func(parts ...any) {
		t.Helper()
		for _, part := range parts {
			if err := binary.Write(&raw, binary.LittleEndian, part); err != nil {
				t.Fatal(err)
			}
		}
	}

	write(header, channels, [2]byte{0, 255}, pointers)
	write(make([]byte, 7*16-raw.Len()))
	patch := s3mfile.SCRSAdlibHeader{Volume: 64, C2Spd: s3mfile.HiLo32{Lo: 8363}, SCRI: [4]byte{'S', 'C', 'R', 'I'}}
	patch.OPL2 = s3mfile.OPL2Specs{Modulat0: 0x21, Carrier0: 0x22, Modulat2: 0xf0, Carrier2: 0xf0, Modulat3: 15, Carrier3: 15}
	for _, kind := range kinds {
		write(s3mfile.SCRSHeader{Type: s3mfile.SCRSType(kind)}, patch)
	}

	write(uint16(len(pattern)+66), pattern, [64]byte{})
	data, err := s3mLoad.S3M(bytes.NewReader(raw.Bytes()), nil)
	if err != nil {
		t.Fatal(err)
	}

	return data.(*s3mLayout.Song)
}

func TestS3MOPL2Rhythm(t *testing.T) {
	user := settings.UserSettings{OPL2Rhythm: true}
	var hits [][]mixing.StereoFrame
	for kind := byte(3); kind <= 7; kind++ {
		data := rhythmSong(t, kind)
		if patch := data.RhythmPatches[0]; patch == nil || patch.RhythmBit != 1<<(7-kind) {
			t.Fatalf("missing rhythm patch %d: %+v",
				kind,
				patch)
		}

		data.Patterns[0][1] = s3mLayout.Row{{What: s3mfile.PatternFlagNote, Note: 0xfe}}
		data.Patterns[0][3] = slices.Clone(data.Patterns[0][0].(s3mLayout.Row))
		got := renderSequenceWithSettings(t, data, 4, user)
		if fmEnergy(got[0]) == 0 || fmEnergy(got[2]) >= fmEnergy(got[0])/100 || fmEnergy(got[3]) == 0 {
			t.Fatalf("type %d attack, release, retrigger: %g %g %g",
				kind,
				fmEnergy(got[0]),
				fmEnergy(got[2]),
				fmEnergy(got[3]))
		}

		for _, prior := range hits {
			if slices.Equal(got[0], prior) {
				t.Fatalf("duplicate drum output for type %d",
					kind)
			}
		}

		hits = append(hits, got[0])
		if fmEnergy(renderSequence(t, data, 1)[0]) != 0 {
			t.Fatalf("type %d leaked into default playback",
				kind)
		}
	}

	all := rhythmSong(t, 3, 4, 5, 6, 7)
	combined := renderSequenceWithSettings(t, all, 3, user)[2]
	if fmEnergy(combined) == 0 || !slices.Equal(combined, renderSequenceWithSettings(t, all, 3, settings.UserSettings{OPL2Rhythm: true, OpenMPTOPL3: true})[2]) {
		t.Fatal("rhythm did not select the hardware chip")
	}

	var phaseMatched [][]mixing.StereoFrame
	for solo := range hits {
		release := make(s3mLayout.Row, len(hits))
		for channel := range release {
			if channel != solo {
				release[channel] = s3mChannel.Data{What: s3mfile.PatternFlagNote, Note: 0xfe}
			}
		}

		all.Patterns[0][1] = release
		held := renderSequenceWithSettings(t, all, 3, user)[2]
		if fmEnergy(held) == 0 {
			t.Fatalf("drum %d lost after releasing its neighbors",
				solo)
		}

		phaseMatched = append(phaseMatched, held)
	}

	for idx, pair := range combined {
		var sum volume.Volume
		for _, hit := range phaseMatched {
			sum += hit[idx][0]
		}

		if math.Abs(float64(pair[0]-sum)) > 1e-6 {
			t.Fatalf("simultaneous hits frame %d: got %g want %g",
				idx,
				pair[0],
				sum)
		}
	}

	for _, pair := range [][2]byte{{4, 7}, {6, 5}} {
		data := rhythmSong(t, pair[0], pair[1])
		data.Patterns[0][1] = s3mLayout.Row{{What: s3mfile.PatternFlagNote, Note: 0xfe}}
		got := renderSequenceWithSettings(t, data, 3, user)
		if fmEnergy(got[2]) == 0 || !slices.Equal(got[2], renderSequenceWithSettings(t, rhythmSong(t, pair[1]), 3, user)[2]) {
			t.Fatalf("release of %d affected %d",
				pair[0],
				pair[1])
		}
	}

	tom := rhythmSong(t, 5)
	tom.InitialTempo = 6
	plain := renderSequenceWithSettings(t, tom, 3, user)
	cell := &tom.Patterns[0][0].(s3mLayout.Row)[0]
	cell.What |= s3mfile.PatternFlagCommand
	cell.Command, cell.Info = 17, 2
	retrigger := renderSequenceWithSettings(t, tom, 3, user)
	if !slices.Equal(plain[1], retrigger[1]) || slices.Equal(plain[2], retrigger[2]) || fmEnergy(retrigger[2]) == 0 {
		t.Fatal("Q02 did not retrigger the tom at tick 2")
	}

	for _, opal := range []bool{false, true} {
		melody := rhythmSong(t, 2)
		base := renderSequenceWithSettings(t, melody, 1, settings.UserSettings{OpenMPTOPL3: opal})[0]
		optional := renderSequenceWithSettings(t, melody, 1, settings.UserSettings{OpenMPTOPL3: opal, OPL2Rhythm: true})[0]
		if fmEnergy(base) == 0 || !slices.Equal(base, optional) {
			t.Fatalf("type 2 changed, Opal=%t",
				opal)
		}
	}
}

func TestS3MFMReferencePitch(t *testing.T) {
	data := fmSequence(sequenceCell{inst: 1})
	data.Instruments[0].Inst.(*instrument.OPL2).Modulator.Volume = 0
	frames := renderSequence(t, data, 1)[0]
	crossings := 0
	for idx := 1; idx < len(frames); idx++ {
		if frames[idx-1][0] <= 0 && frames[idx][0] > 0 {
			crossings++
		}
	}

	if crossings < 5 || crossings > 6 {
		t.Fatalf("261.625 Hz in 20 ms: got %d positive crossings",
			crossings)
	}
}

func TestS3MFMFirstRender(t *testing.T) {
	first := renderSequence(t, fmSequence(sequenceCell{inst: 1}, sequenceCell{inst: 1}), 7)
	later := renderSequence(t, fmSequence(sequenceCell{}, sequenceCell{inst: 1}), 7)
	if !slices.ContainsFunc(first[0], func(frame mixing.StereoFrame) bool { return frame != first[0][0] }) {
		t.Fatal("constant first attack")
	}

	if !slices.Equal(first[0], later[6]) {
		t.Fatalf("delayed attack differs: %v vs %v",
			first[0][:4],
			later[6][:4])
	}

	replacement := fmSequence(sequenceCell{inst: 1}, sequenceCell{inst: 2})
	replacement.Instruments[1].Inst = replacement.Instruments[0].Inst
	installed := renderSequence(t, replacement, 7)
	held := renderSequence(t, fmSequence(sequenceCell{inst: 1}, sequenceCell{}), 7)
	if !slices.Equal(first[6], installed[6]) || slices.Equal(first[6], held[6]) {
		t.Fatalf("reuse %v, reinstalled %v, held %v",
			first[6][:4],
			installed[6][:4],
			held[6][:4])
	}

	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(fmSequence(sequenceCell{inst: 1}, sequenceCell{inst: 1}), user)
	if err != nil {
		t.Fatal(err)
	}

	out := pullOutput(48000)
	for tick := 0; tick < 7; tick++ {
		if tick == 6 {
			out = pullOutput(24000)
		}

		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		if err := player.Render(out); err != nil {
			t.Fatal(err)
		}
	}

	fresh, err := machine.NewMachine(fmSequence(sequenceCell{inst: 1}), user)
	if err != nil {
		t.Fatal(err)
	}

	control := pullOutput(24000)
	if err := fresh.Tick(control); err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(out.Stereo.Frames, control.Stereo.Frames) {
		t.Fatal("rate change differs from fresh 24 kHz attack")
	}
}

func fmEnergy(frames []mixing.StereoFrame) float64 {
	var sum float64
	for _, frame := range frames {
		sum += float64(frame[0])*float64(frame[0]) + float64(frame[1])*float64(frame[1])
	}

	return sum
}

func TestS3MFMReleaseAndCut(t *testing.T) {
	attack := sequenceCell{inst: 1}
	render := func(explicit, pcm bool) [][]mixing.StereoFrame {
		data := fmSequence(attack, sequenceCell{}, sequenceCell{volume: 16})
		if pcm {
			data = s3mSequence([]sequenceCell{attack, {}, {volume: 16}}, false)
		}

		off := &data.Patterns[0][1].(s3mLayout.Row)[0]
		off.What, off.Note = s3mfile.PatternFlagNote, 0xfe
		if explicit {
			off.Instrument = 1
		}

		return renderSequence(t, data, 13)
	}

	bare, explicit, pcm := render(false, false), render(true, false), render(false, true)
	for tick := 6; tick < 13; tick++ {
		if !slices.Equal(bare[tick], explicit[tick]) || fmEnergy(bare[tick]) == 0 || fmEnergy(pcm[tick]) != 0 {
			t.Fatalf("FE tick %d: %g %g %g",
				tick,
				fmEnergy(bare[tick]),
				fmEnergy(explicit[tick]),
				fmEnergy(pcm[tick]))
		}
	}

	if fmEnergy(bare[12]) >= fmEnergy(bare[11])/2 {
		t.Fatal("release ignored volume change")
	}

	cut := renderSequence(t, fmSequence(sequenceCell{inst: 1, command: 19, param: 0xc1}, attack), 7)
	if fmEnergy(cut[1]) >= fmEnergy(cut[0])/100 || fmEnergy(cut[6]) < fmEnergy(cut[0])/2 {
		t.Fatal("SC1 did not cut and rearm")
	}

	quiet := renderSequence(t, fmSequence(sequenceCell{inst: 1, volume: 16}), 1)
	if fmEnergy(quiet[0]) <= 0 || fmEnergy(quiet[0]) >= fmEnergy(cut[0])/2 {
		t.Fatal("explicit FM volume ignored")
	}
}

func TestS3MFMDualOPL2(t *testing.T) {
	for _, pan := range []byte{42, 43, 85, 86} {
		makePlayer := func() machine.MachineTicker {
			data := fmSequence(sequenceCell{inst: 1, command: 24, param: pan}, sequenceCell{})
			player, err := machine.NewMachine(data, settings.UserSettings{DualOPL2: true})
			if err != nil {
				t.Fatal(err)
			}

			return player
		}

		direct, premix := makePlayer(), makePlayer()
		for _, rate := range []int{48000, 48000, 24000} {
			out := pullOutput(rate)
			out.StereoSeparation = 1
			var pcm []byte
			mixed := sampler.NewSampler(rate, 2, 1, func(data *output.PremixData) {
				pcm = (mixing.Mixer{Channels: 2}).Flatten(data.SamplesLen, data.Data, data.MixerVolume, sampling.Format16BitLESigned)
			})
			if err := direct.Tick(out); err != nil {
				t.Fatal(err)
			}

			if err := premix.Tick(mixed); err != nil {
				t.Fatal(err)
			}

			if !bytes.Equal(pcm, out.Stereo.AppendPCM16LE(nil)) || fmEnergy(out.Stereo.Frames) == 0 {
				t.Fatalf("pan %d at %d Hz: silent or different premix",
					pan,
					rate)
			}

			for _, frame := range out.Stereo.Frames {
				if pan < 43 && frame[1] != 0 || pan > 85 && frame[0] != 0 || pan >= 43 && pan <= 85 && frame[0] != frame[1] {
					t.Fatalf("pan %d at %d Hz: %v",
						pan,
						rate,
						frame)
				}
			}
		}
	}
}

func TestProTrackerStereoSample(t *testing.T) {
	for _, width := range []float32{0, 1} {
		data := xmSequence([]sequenceCell{{inst: 1}, {}})
		sample := data.Instruments[0].Inst.(*instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning])
		sample.Sample = pcm.NewSample(bytes.Repeat([]byte{0, 64}, 509), 509, 2, pcm.SampleDataFormat8BitSigned)
		engine, err := machine.NewMachine(data, settings.UserSettings{Player: settings.PlayerPT2, Platform: settings.PlatformSB16})
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(48000)
		out.StereoSeparation = width
		if err := engine.Tick(out); err != nil {
			t.Fatal(err)
		}

		if fmEnergy(out.Stereo.Frames) == 0 {
			t.Fatalf("PT2 discarded the right sample lane at width %g",
				width)
		}

		for _, frame := range out.Stereo.Frames {
			if width == 0 && frame[0] != frame[1] || width == 1 && frame[1] != 0 {
				t.Fatalf("width %g: unexpected PT2 channel 0 output %v",
					width,
					frame)
			}
		}
	}
}

func TestS3MFMOPL3Stereo(t *testing.T) {
	for _, stereo := range []bool{false, true} {
		for _, width := range []float32{0, 0.5, 1} {
			makePlayer := func() machine.MachineTicker {
				data := fmSequence(sequenceCell{inst: 1, command: 24, param: 42}, sequenceCell{command: 24, param: 43}, sequenceCell{command: 24, param: 86})
				data.InitialTempo = 2
				if stereo {
					data.FMVolume = 26
				}

				player, err := machine.NewMachine(data, settings.UserSettings{OpenMPTOPL3: stereo})
				if err != nil {
					t.Fatal(err)
				}

				return player
			}

			direct, premix := makePlayer(), makePlayer()
			out := pullOutput(8000)
			out.StereoSeparation = width
			var pcm []byte
			mixed := sampler.NewSampler(8000, 2, width, func(data *output.PremixData) {
				pcm = (mixing.Mixer{Channels: 2}).Flatten(data.SamplesLen, data.Data, data.MixerVolume, sampling.Format16BitLESigned)
			})
			for tick := range 6 {
				if err := direct.Tick(out); err != nil {
					t.Fatal(err)
				}

				if err := premix.Tick(mixed); err != nil {
					t.Fatal(err)
				}

				if !bytes.Equal(pcm, out.Stereo.AppendPCM16LE(nil)) || fmEnergy(out.Stereo.Frames) == 0 {
					t.Fatalf("OPL3 %v width %g tick %d: silent or different premix",
						stereo,
						width,
						tick)
				}

				balance := float64(0)
				if stereo {
					balance = float64(1-tick/2) * float64(width)
				}

				for idx, frame := range out.Stereo.Frames[2:] {
					if math.Abs(float64(frame[0])*(1-balance)-float64(frame[1])*(1+balance)) > 1e-6 {
						t.Fatalf("OPL3 %v width %g tick %d frame %d: %v",
							stereo,
							width,
							tick,
							idx+2,
							frame)
					}
				}
			}
		}
	}
}

func TestS3MFMOutput(t *testing.T) {
	makeSong := func() *s3mLayout.Song {
		data := fmSequence(sequenceCell{inst: 1}, sequenceCell{inst: 2}, sequenceCell{inst: 1})
		data.Patterns[0][2].(s3mLayout.Row)[0].Note = 0x47
		return data
	}

	var user settings.UserSettings
	user.Reset()
	user.EnableNewNoteActions = false
	direct, err := machine.NewMachine(makeSong(), user)
	if err != nil {
		t.Fatal(err)
	}

	premix, err := machine.NewMachine(makeSong(), user)
	if err != nil {
		t.Fatal(err)
	}

	out := pullOutput(8000)
	var pcm []byte
	mixed := sampler.NewSampler(8000, 2, 0.5, func(data *output.PremixData) {
		pcm = (mixing.Mixer{Channels: 2}).Flatten(data.SamplesLen, data.Data, data.MixerVolume, sampling.Format16BitLESigned)
	})
	baseline := renderSequence(t, s3mSequence([]sequenceCell{{}, {inst: 2}, {}}, false), 12)
	for tick := 0; tick < 13; tick++ {
		if err := direct.Advance(); err != nil {
			t.Fatal(err)
		}

		if err := direct.Render(out); err != nil {
			t.Fatal(err)
		}

		if err := premix.Tick(mixed); err != nil {
			t.Fatal(err)
		}

		if !bytes.Equal(pcm, out.Stereo.AppendPCM16LE(nil)) {
			t.Fatalf("premix tick %d",
				tick)
		}

		if tick >= 6 && tick < 12 {
			difference := slices.Clone(out.Stereo.Frames)
			for idx := range difference {
				for side := range difference[idx] {
					difference[idx][side] -= baseline[tick][idx][side]
				}
			}

			if fmEnergy(difference) > fmEnergy(baseline[tick])/1000 {
				t.Fatalf("FM leak on tick %d",
					tick)
			}
		}

		if tick == 12 && fmEnergy(out.Stereo.Frames) == 0 {
			t.Fatal("lost FM after PCM")
		}
	}
}

func TestS3MFMPatchSwap(t *testing.T) {
	render := func(swap bool, selection, attack byte) [][]mixing.StereoFrame {
		data := fmSequence(sequenceCell{inst: 1}, sequenceCell{inst: selection}, sequenceCell{inst: 1})
		patch := *data.Instruments[0].Inst.(*instrument.OPL2)
		patch.Carrier.FrequencyMultiplier = 3
		data.Instruments[1].Inst = &patch
		data.ChannelSettings[0].Memory.Shared.OPLPatchSwap = swap
		data.Patterns[0][1].(s3mLayout.Row)[0].Note = s3mfile.EmptyNote
		data.Patterns[0][2].(s3mLayout.Row)[0].Instrument = attack
		return renderSequence(t, data, 18)
	}

	sb, gus := render(true, 2, 0), render(false, 2, 0)
	old, explicit := render(false, 1, 0), render(false, 1, 2)
	for tick := range sb {
		switch {
		case tick < 6:
			if !slices.Equal(sb[tick], old[tick]) || !slices.Equal(gus[tick], old[tick]) {
				t.Fatalf("early patch at %d", tick)
			}
		case tick < 12:
			if slices.Equal(sb[tick], old[tick]) || !slices.Equal(gus[tick], old[tick]) || fmEnergy(sb[tick]) == 0 {
				t.Fatalf("live swap tick %d", tick)
			}
		default:
			if !slices.Equal(sb[tick], explicit[tick]) || !slices.Equal(gus[tick], explicit[tick]) || slices.Equal(sb[tick], old[tick]) {
				t.Fatalf("selected patch lost tick %d", tick)
			}
		}
	}
}

func TestS3MFMOPL3Slides(t *testing.T) {
	data := fmSequence(sequenceCell{inst: 1, command: 5, param: 1}, sequenceCell{command: 5, param: 0xf1}, sequenceCell{inst: 1, command: 7, param: 2})
	data.Patterns[0][2].(s3mLayout.Row)[0].Note = 0x47
	data.InitialTempo = 2
	data.ChannelSettings[0].Category = s3mfile.ChannelCategoryOPL2Melody
	data.ChannelSettings[0].Memory.Shared.ST300Portas = true
	for _, stereo := range []bool{true, false} {
		player, err := machine.NewMachine(data, settings.UserSettings{OpenMPTOPL3: stereo})
		if err != nil {
			t.Fatal(err)
		}

		channel := player.(interface {
			GetChannelPeriod(index.Channel) (period.Amiga, error)
		})
		step := period.Amiga(2)
		if stereo {
			step = 4
		}

		out := pullOutput(8000)
		for tick, delta := range []period.Amiga{0, step, 2 * step, 2 * step, 2 * step, 0} {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			if got, err := channel.GetChannelPeriod(0); err != nil || got != 1712+delta {
				t.Fatalf("OPL3 %v tick %d: got %d (%v), want %d",
					stereo,
					tick,
					got,
					err,
					1712+delta)
			}
		}
	}
}

func TestS3MFMPortamento(t *testing.T) {
	for _, deferPitch := range []bool{false, true} {
		for _, next := range []byte{0, 7} {
			data := fmSequence(sequenceCell{inst: 1}, sequenceCell{inst: 1, command: 7, param: 2}, sequenceCell{inst: 1, command: 12, param: 1}, sequenceCell{command: next, param: 2})
			data.ChannelSettings[0].Memory.Shared.DeferOPLPorta = deferPitch
			data.Patterns[0][1].(s3mLayout.Row)[0].Note = 0x44
			data.Patterns[0][2].(s3mLayout.Row)[0].Note = 0x47
			var user settings.UserSettings
			user.Reset()
			player, err := machine.NewMachine(data, user)
			if err != nil {
				t.Fatal(err)
			}

			channel := player.(interface {
				GetChannelPeriod(index.Channel) (period.Amiga, error)
			})
			var pitches [20]period.Amiga
			out := pullOutput(8000)
			for tick := range pitches {
				if err := player.Tick(out); err != nil {
					t.Fatal(err)
				}

				pitches[tick], err = channel.GetChannelPeriod(0)
				if err != nil {
					t.Fatal(err)
				}
			}

			destination := player.(interface{ ConvertToPeriod(note.Note) period.Amiga }).ConvertToPeriod(data.Patterns[0][2].(s3mLayout.Row)[0].GetNote())
			if deferPitch {
				for _, pitch := range pitches[:18] {
					if pitch != pitches[0] {
						t.Fatalf("premature slide %v",
							pitches)
					}
				}

				if pitches[18] != destination || pitches[19] != destination {
					t.Fatalf("pending target %v want %d",
						pitches,
						destination)
				}
			} else if pitches[7] >= pitches[6] || pitches[13] >= pitches[12] || next == 7 && pitches[19] >= pitches[18] {
				t.Fatalf("normal slide %v",
					pitches)
			}
		}
	}
}

func TestS3MFMQxy(t *testing.T) {
	for _, realAttack := range []bool{false, true} {
		data := fmSequence(sequenceCell{inst: 1, command: 17, param: 0x72}, sequenceCell{command: 17, param: 0x72})
		data.ChannelSettings[0].Memory.Shared.OPLRealRetrig = realAttack
		got := renderSequence(t, data, 10)
		rows := []sequenceCell{
			{inst: 1},
			{volume: 32},
			{volume: 16},
			{volume: 8},
			{volume: 4},
		}

		if realAttack {
			for idx := range rows {
				rows[idx].inst = 1
			}
		}

		control := fmSequence(rows...)
		control.InitialTempo = 2
		want := renderSequence(t, control, 10)
		for tick := range got {
			if !slices.Equal(got[tick], want[tick]) {
				t.Fatalf("real attack %t tick %d: %v vs %v",
					realAttack,
					tick,
					got[tick][:3],
					want[tick][:3])
			}
		}
	}
}

func TestS3MFMPreamp(t *testing.T) {
	energy := func(number byte, preamp, fm s3mVolume.FineVolume) float64 {
		data := fmSequence(sequenceCell{inst: number})
		data.MixingVolume, data.FMVolume = preamp, fm
		return fmEnergy(renderSequence(t, data, 1)[0])
	}

	base := energy(1, 64, 36)
	for _, level := range []s3mVolume.FineVolume{32, 64, 96} {
		for _, factor := range []s3mVolume.FineVolume{26, 36, 64} {
			got := energy(1, level, factor) / base
			want := float64(factor) * float64(factor) / (36 * 36)
			if !(got > want-0.00001 && got < want+0.00001) {
				t.Fatalf("PCM %d FM %d: energy %g want %g",
					level,
					factor,
					got,
					want)
			}
		}
	}

	if ratio := energy(2, 64, 36) / energy(2, 32, 64); !(ratio > 3.9999 && ratio < 4.0001) {
		t.Fatalf("PCM ratio %g",
			ratio)
	}
}

func TestS3MFMOPL3Preamp(t *testing.T) {
	render := func(number byte, pcm, fm s3mVolume.FineVolume) []mixing.StereoFrame {
		t.Helper()
		data := fmSequence(sequenceCell{inst: number})
		data.MixingVolume, data.FMVolume = pcm, fm
		player, err := machine.NewMachine(data, settings.UserSettings{OpenMPTOPL3: true})
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(44100)
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		return out.Stereo.Frames
	}

	fm := render(1, 32, 26)
	if fmEnergy(fm) == 0 || !slices.Equal(fm, render(1, 96, 26)) || fmEnergy(render(1, 32, 36)) <= fmEnergy(fm) {
		t.Fatal("FM output should respond only to the FM preamp")
	}

	pcm := render(2, 64, 26)
	if ratio := fmEnergy(pcm) / fmEnergy(render(2, 32, 26)); !slices.Equal(pcm, render(2, 64, 36)) || !(ratio > 3.9999 && ratio < 4.0001) {
		t.Fatalf("PCM output should respond only to the PCM preamp, energy ratio %g",
			ratio)
	}
}

func TestS3MFMTremor(t *testing.T) {
	tremor := fmSequence(sequenceCell{inst: 1, command: 'I' - '@', param: 0x11}, sequenceCell{})
	control := fmSequence(sequenceCell{inst: 1}, sequenceCell{volume: 1}, sequenceCell{volume: 64}, sequenceCell{})
	control.InitialTempo = 2
	control.Patterns[0][1].(s3mLayout.Row)[0].Volume = 0
	want := renderSequence(t, control, 8)
	got := renderSequence(t, tremor, 8)
	if fmEnergy(want[1]) == 0 || fmEnergy(want[3]) >= fmEnergy(want[1])/100 || fmEnergy(want[5]) == 0 {
		t.Fatal("expected an audible FM note, attenuation and recovery")
	}

	for tick := range want {
		if !slices.Equal(got[tick], want[tick]) {
			t.Fatalf("tick %d: I11 energy %g, explicit volume energy %g",
				tick,
				fmEnergy(got[tick]),
				fmEnergy(want[tick]))
		}
	}
}

func TestS3MFMMute(t *testing.T) {
	var user settings.UserSettings
	user.Reset()
	data := fmSequence(sequenceCell{inst: 1}, sequenceCell{inst: 1}, sequenceCell{inst: 1})
	data.ChannelSettings[0].Category = s3mfile.ChannelCategoryOPL2Melody
	data.ChannelSettings = append(data.ChannelSettings, data.ChannelSettings[0])
	data.ChannelSettings[1].OutputChannelNum = 8
	data.NumChannels, data.ChannelOrders = 2, []index.Channel{0, 1}
	for idx, row := range data.Patterns[0] {
		other := s3mChannel.Data{}
		if idx == 0 {
			other = row.(s3mLayout.Row)[0]
			other.Note = 0x47
		}

		data.Patterns[0][idx] = append(row.(s3mLayout.Row), other)
	}

	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	control := player.(interface {
		SetChannelMute(index.Channel, bool) error
		ChannelStop(index.Channel) error
	})
	out := pullOutput(8000)
	energy := make([]float64, 13)
	for tick := range energy {
		switch tick {
		case 1, 7:
			err = control.SetChannelMute(0, tick == 1)
		case 2:
			err = control.ChannelStop(1)
		}

		if err != nil {
			t.Fatal(err)
		}

		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		energy[tick] = fmEnergy(out.Stereo.Frames)
	}
	if energy[1] == 0 || energy[12] < energy[1]/4 {
		t.Fatalf("neighbor or restart lost: %v",
			energy)
	}

	for _, value := range energy[2:12] {
		if value > energy[1]/100 {
			t.Fatalf("stale note after mute: %v",
				energy)
		}
	}
}

func renderSequence(t *testing.T, data song.Data, ticks int) [][]mixing.StereoFrame {
	t.Helper()
	var user settings.UserSettings
	user.Reset()
	user.EnableNewNoteActions = false
	return renderSequenceWithSettings(t, data, ticks, user)
}

func renderSequenceWithSettings(t *testing.T, data song.Data, ticks int, user settings.UserSettings) [][]mixing.StereoFrame {
	t.Helper()
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	out := pullOutput(8000)
	frames := make([][]mixing.StereoFrame, ticks)
	for tick := range frames {
		if err := player.Tick(out); err != nil {
			t.Fatalf("tick %d: %v", tick, err)
		}

		frames[tick] = slices.Clone(out.Stereo.Frames)
	}

	return frames
}

func checkTremorTicks(t *testing.T, format string, rows []sequenceCell, gates string) {
	t.Helper()
	plain := slices.Clone(rows)
	for idx := range plain {
		plain[idx].command, plain[idx].param = 0, 0
	}

	render := func(cells []sequenceCell) [][]mixing.StereoFrame {
		data := trackerSequence(format, cells)
		if xm, ok := data.(*xmLayout.Song[period.Linear]); ok {
			for _, inst := range xm.Instruments {
				payload := inst.Inst.(*instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning])
				payload.VolEnv = stressEnvelope[xmVolume.XmVolume](64, 18, 56, 32, 64)
			}
		}
		return renderSequence(t, data, len(gates))
	}

	got := render(rows)
	ref := render(plain)
	for tick, gate := range gates {
		if gate == '.' {
			clear(ref[tick])
		}

		if !slices.Equal(got[tick], ref[tick]) {
			t.Fatalf("%s tick %d gate %c: got %v, uninterrupted reference %v",
				format,
				tick,
				gate,
				got[tick][0],
				ref[tick][0])
		}
	}
}

func TestTremorDoesNotReviveCut(t *testing.T) {
	for _, format := range []string{"it", "xm", "s3m"} {
		player, err := machine.NewMachine(trackerSequence(format, []sequenceCell{{inst: 1}, {}}), settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		control := player.(interface {
			SetChannelNoteAction(index.Channel, note.Action, int) error
			SetChannelVolumeActive(index.Channel, bool) error
		})
		out := pullOutput(8000)
		if err := player.Tick(out); err != nil || out.Stereo.Frames[0] == (mixing.StereoFrame{}) {
			t.Fatalf("%s initial note: %v",
				format,
				err)
		}

		if err := control.SetChannelNoteAction(0, note.ActionCut, 1); err != nil {
			t.Fatal(err)
		}

		for _, active := range []bool{false, true} {
			if err := control.SetChannelVolumeActive(0, active); err != nil {
				t.Fatal(err)
			}

			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			for _, frame := range out.Stereo.Frames {
				if frame != (mixing.StereoFrame{}) {
					t.Fatalf("%s active %t: cut voice produced %v",
						format,
						active,
						frame)
				}
			}
		}
	}
}

type oscRead struct {
	oscil machine.Oscillator
	speed int
	depth float32
}

type modulationProbe[Pitch period.Period, Global, Mix, Level song.Volume, Pan song.Panning] struct {
	machine.Machine[Pitch, Global, Mix, Level, Pan]
	waves   waveformReader
	pan     []types.PanDelta
	filters [][2]byte
	midi    [][4]byte
	ticks   int
	memory  song.ChannelMemory
	tick    int
	reads   []oscRead
	phase   [machine.NumOscillators]int
	pitch   []period.Delta
	volume  []types.VolumeDelta
	level   Level
}

func (probe *modulationProbe[Pitch, Global, Mix, Level, Pan]) TicksLeftOnRow() int {
	return probe.ticks - probe.tick
}

func (probe *modulationProbe[Pitch, Global, Mix, Level, Pan]) SendChannelMIDI(_ index.Channel, message []byte) error {
	var event [4]byte
	event[0] = byte(probe.tick)
	copy(event[1:], message)
	probe.midi = append(probe.midi, event)
	return nil
}

func (probe *modulationProbe[Pitch, Global, Mix, Level, Pan]) GetChannelMemory(index.Channel) (song.ChannelMemory, error) {
	return probe.memory, nil
}

func (probe *modulationProbe[Pitch, Global, Mix, Level, Pan]) SetChannelITFilter(_ index.Channel, cutoff, resonance byte, extended bool) error {
	probe.filters = append(probe.filters, [2]byte{cutoff, resonance})
	return nil
}

func (probe *modulationProbe[Pitch, Global, Mix, Level, Pan]) GetChannelVolume(index.Channel) (Level, error) {
	return probe.level, nil
}

func (probe *modulationProbe[Pitch, Global, Mix, Level, Pan]) GetNextChannelWavetableValue(_ index.Channel, speed int, depth float32, which machine.Oscillator) (float32, error) {
	probe.reads = append(probe.reads, oscRead{which, speed, depth})
	if probe.waves != nil {
		return probe.waves.GetNextChannelWavetableValue(0, speed, depth, which)
	}

	value := float32(probe.phase[which])
	probe.phase[which] += speed
	return value, nil
}

func (probe *modulationProbe[Pitch, Global, Mix, Level, Pan]) SetChannelPeriodDelta(_ index.Channel, delta period.Delta) error {
	probe.pitch = append(probe.pitch, delta)
	return nil
}

func (probe *modulationProbe[Pitch, Global, Mix, Level, Pan]) SetChannelVolumeDelta(_ index.Channel, delta types.VolumeDelta) error {
	probe.volume = append(probe.volume, delta)
	return nil
}

func (probe *modulationProbe[Pitch, Global, Mix, Level, Pan]) SetChannelPanningDelta(_ index.Channel, delta types.PanDelta) error {
	probe.pan = append(probe.pan, delta)
	return nil
}

func (probe *modulationProbe[Pitch, Global, Mix, Level, Pan]) SlideChannelVolume(index.Channel, float32, float32) error {
	return nil
}

func (probe *modulationProbe[Pitch, Global, Mix, Level, Pan]) DoInstructionTick(ch index.Channel, effect instruction.Instruction) error {
	if current, ok := effect.(interface {
		Tick(index.Channel, machine.Machine[Pitch, Global, Mix, Level, Pan], int) error
	}); ok {
		return current.Tick(ch, probe, probe.tick)
	}

	return nil
}

type xmModulationProbe = modulationProbe[period.Linear, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning]
type s3mModulationProbe = modulationProbe[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning]

func TestAutoVibratoLifecycle(t *testing.T) {
	for _, format := range []string{"it", "xm"} {
		render := func(event string) [][]mixing.StereoFrame {
			rows := []sequenceCell{{inst: 1}, {}, {}, {}}
			if event != "none" {
				rows[1].inst = 1
			}

			if event == "glide" || event == "glide+instrument" {
				rows[1].command, rows[1].param = 7, 1
				if format == "xm" {
					rows[1].command = 3
				}
			}

			data := trackerSequence(format, rows)
			switch current := data.(type) {
			case *itLayout.Song[period.Linear]:
				auto := &current.Instruments[0].Static.AutoVibrato
				auto.Enabled, auto.Depth, auto.Sweep, auto.Rate = true, 16, 239, 11
				cell := &current.Patterns[0][1].(itLayout.Row[period.Linear])[0]
				if event == "instrument" {
					cell.What &^= itfile.ChannelDataFlagNote
				} else if event == "glide" {
					cell.What &^= itfile.ChannelDataFlagInstrument
				}

			case *xmLayout.Song[period.Linear]:
				auto := &current.Instruments[0].Static.AutoVibrato
				auto.Enabled, auto.Depth, auto.Sweep, auto.Rate = true, 16, 7, 11
				cell := &current.Patterns[0][1].(xmLayout.Row[period.Linear])[0]
				if event == "instrument" {
					cell.What &^= 1
				} else if event == "glide" {
					cell.What &^= 2
				}
			}

			return renderSequence(t, data, 12)
		}

		plain, instrumentOnly, glide, withInstrument, note := render("none"), render("instrument"), render("glide"), render("glide+instrument"), render("note")
		for tick := 6; tick < 12; tick++ {
			if !slices.Equal(glide[tick], plain[tick]) || !slices.Equal(instrumentOnly[tick], withInstrument[tick]) || !slices.Equal(note[tick], plain[tick-6]) {
				t.Fatalf("%s tick %d: glide or restarted sweep differed from its control",
					format,
					tick)
			}
		}

		if same := slices.Equal(instrumentOnly[7], plain[7]); same != (format == "it") {
			t.Fatalf("%s: instrument-only retained sweep=%t",
				format,
				same)
		}
	}
}

func TestAutoVibratoPlayback(t *testing.T) {
	t.Run("linear", testAutoVibratoPlayback[period.Linear])
	t.Run("amiga", testAutoVibratoPlayback[period.Amiga])
}

func testAutoVibratoPlayback[Pitch interface {
	period.Period
	comparable
}](t *testing.T) {
	for _, format := range []string{"it", "xm"} {
		for _, combined := range []bool{false, true} {
			render := func(enabled, scalar bool) []mixing.StereoFrame {
				var data song.Data
				pattern := make(song.Pattern, 8)
				if format == "it" {
					base := trackerSequence("it", []sequenceCell{{inst: 1}}).(*itLayout.Song[period.Linear])
					current := &itLayout.Song[Pitch]{ChannelSettings: base.ChannelSettings}
					current.System, current.MS = base.System, itSettings.GetMachineSettings[Pitch]()
					current.InitialBPM, current.InitialTempo = 125, 6
					current.GlobalVolume, current.MixingVolume = 128, 64
					current.OrderList, current.Patterns = []index.Pattern{0}, []song.Pattern{pattern}
					payload := base.Instruments[0].Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning])
					inst := &instrument.Instrument[Pitch, itVolume.FineVolume, itVolume.Volume, itPan.Panning]{Inst: payload, SampleRate: 8363}
					inst.Static.ID, inst.Static.PC, inst.Static.Volume = base.Instruments[0].Static.ID, current.MS.PeriodConverter, 32
					auto := &inst.Static.AutoVibrato
					auto.Enabled, auto.PC, auto.Rate, auto.Depth, auto.Sweep = enabled, inst.Static.PC, 8, 16, 173
					current.Instruments = append(current.Instruments, inst)
					for row := range pattern {
						var event itChannel.Data[Pitch]
						if row == 0 {
							event.What, event.Note, event.Instrument = itfile.ChannelDataFlagNote|itfile.ChannelDataFlagInstrument, 60, 1
						}

						if combined {
							event.What |= itfile.ChannelDataFlagCommand
							event.Effect, event.EffectParameter = 8, 0x43
							payload.PitchFiltEnv = stressEnvelope[int8](0, 2, -1, 3, 0)
						}

						pattern[row] = itLayout.Row[Pitch]{event}
					}

					data = current
				} else {
					base := xmSequence([]sequenceCell{{inst: 1}})
					current := &xmLayout.Song[Pitch]{ChannelSettings: base.ChannelSettings}
					current.System, current.MS = base.System, xmSettings.GetMachineSettings[Pitch]()
					current.InitialBPM, current.InitialTempo = 125, 6
					current.GlobalVolume, current.MixingVolume = 64, 64
					current.OrderList, current.Patterns = []index.Pattern{0}, []song.Pattern{pattern}
					inst := &instrument.Instrument[Pitch, xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning]{Inst: base.Instruments[0].Inst, SampleRate: 8363}
					inst.Static.ID, inst.Static.PC, inst.Static.Volume = base.Instruments[0].Static.ID, current.MS.PeriodConverter, 32
					auto := &inst.Static.AutoVibrato
					auto.Enabled, auto.PC, auto.Rate, auto.Depth, auto.Sweep = enabled, inst.Static.PC, 8, 16, 7
					current.Instruments = append(current.Instruments, inst)
					for row := range pattern {
						var event xmChannel.Data[Pitch]
						if row == 0 {
							event.What, event.Note, event.Instrument = 3, 49, 1
						}

						if combined {
							event.What |= 0x18
							event.Effect, event.EffectParameter = 4, 0x43
						}

						pattern[row] = xmLayout.Row[Pitch]{event}
					}

					data = current
				}

				player, err := machine.NewMachine(data, settings.UserSettings{})
				if err != nil {
					t.Fatal(err)
				}

				reader := player.(interface {
					GetChannelPeriod(index.Channel) (Pitch, error)
				})
				out := pullOutput(8000)
				out.Stereo.DisableBlockVoices = scalar
				var frames []mixing.StereoFrame
				var base Pitch
				for tick := range 32 {
					if err := player.Tick(out); err != nil {
						t.Fatal(err)
					}

					current, err := reader.GetChannelPeriod(0)
					if tick == 0 {
						base = current
					}

					if err != nil || base != current || current.IsInvalid() {
						t.Fatalf("%s tick %d base changed from %v to %v (%v)",
							format,
							tick,
							base,
							current,
							err)
					}

					frames = append(frames, out.Stereo.Frames...)
				}

				return frames
			}

			plain, scalar, block := render(false, true), render(true, true), render(true, false)
			if slices.Equal(plain, scalar) || !slices.Equal(scalar, block) {
				t.Fatalf("%s combined=%t: auto-vibrato audible=%t block parity=%t",
					format,
					combined,
					!slices.Equal(plain, scalar),
					slices.Equal(scalar, block))
			}
		}
	}
}

func TestITModulation(t *testing.T) {
	t.Run("linear", testITModulation[period.Linear])
	t.Run("amiga", testITModulation[period.Amiga])
}

func testITModulation[Pitch period.Period](t *testing.T) {
	for _, old := range []bool{false, true} {
		for _, param := range []byte{8, 21} {
			player, err := machine.NewMachine(trackerSequence("it", []sequenceCell{{inst: 1}, {}}), settings.UserSettings{})
			if err != nil {
				t.Fatal(err)
			}

			mem := &itChannel.Memory{Shared: &itChannel.SharedMemory{OldEffectMode: old}}
			probe := modulationProbe[Pitch, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPan.Panning]{memory: mem, waves: player.(waveformReader)}
			wave := [...]int{0, 24, 45, 59, 64, 59, 45, 24, 0, -24, -45, -59, -64}
			panWave := [...]int{0, 6, 12, 19, 24, 30, 36, 41, 45, 49, 53, 56}
			phase := 0
			for tick := range 12 {
				probe.tick = tick % 6
				pitch := itChannel.Data[Pitch]{What: itfile.ChannelDataFlagCommand, Effect: itChannel.Command(param), EffectParameter: 0x48}
				for _, effect := range []instruction.Instruction{itChannel.EffectFactory[Pitch](mem, pitch), itChannel.Tremolo[Pitch](0x48), itChannel.Panbrello[Pitch](0x48)} {
					if err := probe.DoInstructionTick(0, effect); err != nil {
						t.Fatal(err)
					}
				}

				wantVol := types.VolumeDelta(wave[phase]) / 4
				if !old || probe.tick > 0 {
					phase++
				}

				depth := 32
				if param == 21 {
					depth = 8
				}

				if old {
					depth *= -2
				}

				wantPitch := period.Delta(wave[phase] * depth / 64)
				if probe.pitch[tick] != wantPitch || probe.volume[tick] != wantVol || probe.pan[tick] != types.PanDelta(panWave[tick]) {
					t.Fatalf("old=%t cmd=%d tick=%d: pitch %d volume %v pan %v want %d %v %d",
						old,
						param,
						tick,
						probe.pitch[tick],
						probe.volume[tick],
						probe.pan[tick],
						wantPitch,
						wantVol,
						panWave[tick])
				}
			}

			for tick := 12; tick <= 48; tick++ {
				if err := itChannel.Panbrello[Pitch](0).Tick(0, &probe, tick%6); err != nil {
					t.Fatal(err)
				}
			}

			if probe.pan[48] != -63 {
				t.Fatalf("negative pan rounding = %v want -63",
					probe.pan[48])
			}
		}
	}
}

func TestITModulationResets(t *testing.T) {
	data := (itWorkload{channels: 2, speed: 3, noteRows: 64}).song()
	for idx, event := range []itChannel.Data[period.Linear]{
		{What: itfile.ChannelDataFlagCommand, Effect: 17, EffectParameter: 1},
		{What: itfile.ChannelDataFlagInstrument, Instrument: 1},
		{What: itfile.ChannelDataFlagNote | itfile.ChannelDataFlagCommand, Note: 55, Effect: 7, EffectParameter: 1},
		{What: itfile.ChannelDataFlagNote, Note: 54},
	} {
		data.Patterns[0][idx+1].(itLayout.Row[period.Linear])[0] = event
	}

	player, err := machine.NewMachine(data, settings.UserSettings{})
	if err != nil {
		t.Fatal(err)
	}

	reader := player.(waveformReader)
	for tick := range 15 {
		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		if tick%3 != 2 {
			continue
		}

		for ch := range 2 {
			for _, which := range []machine.Oscillator{machine.OscillatorVibrato, machine.OscillatorTremolo, machine.OscillatorPanbrello} {
				if tick == 2 {
					step := 4 + ch*4
					if which == machine.OscillatorPanbrello {
						step *= 4
					}

					if _, err := reader.GetNextChannelWavetableValue(index.Channel(ch), step, 64, which); err != nil {
						t.Fatal(err)
					}
				}

				want := []float32{24, 45}[ch]
				if tick == 14 && ch == 0 && which == machine.OscillatorVibrato {
					want = 0
				}

				got, err := reader.GetNextChannelWavetableValue(index.Channel(ch), 0, 64, which)
				if err != nil || got != want {
					t.Fatalf("tick %d ch %d oscillator %d: %v want %v (%v)",
						tick,
						ch,
						which,
						got,
						want,
						err)
				}
			}
		}
	}
}

func TestITWaveformSelection(t *testing.T) {
	for idx, which := range []machine.Oscillator{machine.OscillatorVibrato, machine.OscillatorTremolo, machine.OscillatorPanbrello} {
		selector := byte(3+idx) << 4
		rows := []sequenceCell{{inst: 1}, {command: 19, param: selector | 2}, {command: 19, param: selector | 14}, {command: 19, param: selector}, {}}
		data := trackerSequence("it", rows).(*itLayout.Song[period.Linear])
		data.InitialTempo = 1
		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		reader := player.(waveformReader)
		for row := range 4 {
			if err := player.Advance(); err != nil {
				t.Fatal(err)
			}

			if row != 0 {
				want := float32(24)
				if which == machine.OscillatorPanbrello {
					want = 0
				}

				if row == 1 {
					want = 64
				}

				got, err := reader.GetNextChannelWavetableValue(0, 0, 64, which)
				if err != nil || got != want {
					t.Fatalf("oscillator %d row %d: %v want %v (%v)",
						which,
						row,
						got,
						want,
						err)
				}
			}

			if which == machine.OscillatorPanbrello {
				readWave(t, reader, which, 16)
			} else if row == 0 {
				readWave(t, reader, which, 4)
			}
		}
	}
}

func TestStatefulSeekFlow(t *testing.T) {
	data := trackerSequence("it", []sequenceCell{{command: 19, param: 0xb0}, {command: 19, param: 0xb1}, {command: 2, param: 2}}).(*itLayout.Song[period.Linear])
	data.InitialTempo = 1
	data.OrderList = []index.Pattern{0, 1, 1}
	data.Patterns = append(data.Patterns, song.Pattern{itLayout.Row[period.Linear]{{}}})
	player, err := machine.NewMachine(data, settings.UserSettings{})
	if err != nil {
		t.Fatal(err)
	}

	seek := player.(machine.SeekControl)
	if frames, err := seek.FramesTo(2, 0, 8000, 5); err != nil || frames != 800 {
		t.Fatal(frames, err)
	}

	if _, err := seek.FramesTo(2, 0, 8000, 4); !errors.Is(err, machine.ErrSeekLimit) {
		t.Fatal("tick limit", err)
	}

	if err := seek.SeekTo(1, 0, 8000, 20); !errors.Is(err, machine.ErrUnreachable) {
		t.Fatal("skipped order", err)
	}
}

func TestStatefulSeek(t *testing.T) {
	data := trackerSequence("it", []sequenceCell{
		{inst: 1, command: 20, param: 150},
		{command: 5, param: 2},
		{command: 5},
		{command: 5},
		{},
	}).(*itLayout.Song[period.Linear])
	cell := &data.Patterns[0][3].(itLayout.Row[period.Linear])[0]
	cell.What |= itfile.ChannelDataFlagNote
	cell.Note = 65
	newPlayer := func() machine.MachineTicker {
		t.Helper()
		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		return player
	}

	const rate = 48000
	control, player := newPlayer(), newPlayer()
	seek, ok := player.(interface {
		SeekTo(index.Order, index.Row, int, int) error
		FramesTo(index.Order, index.Row, int, int) (int64, error)
		GetPosition() machine.Position
	})
	if !ok {
		t.Fatal("player does not support state-aware seeking")
	}

	want, got := pullOutput(rate), pullOutput(rate)
	for tick := range 25 {
		if tick == 12 || tick == 18 {
			row := index.Row(tick / 6)
			before := seek.GetPosition()
			if frames, err := seek.FramesTo(0, row, rate, 32); err != nil || frames != int64(tick*800) || seek.GetPosition() != before {
				t.Fatal(frames, err, seek.GetPosition(), before)
			}

			if err := seek.SeekTo(0, row, rate, 32); err != nil {
				t.Fatal(err)
			}
		}

		if tick == 19 && (seek.SeekTo(0, 8, rate, 2) == nil || seek.SeekTo(9, 0, rate, 32) == nil) {
			t.Fatal("accepted unreachable seek")
		}

		if err := control.Tick(want); err != nil {
			t.Fatal(err)
		}

		if tick < 12 {
			continue
		}

		if err := player.Tick(got); err != nil {
			t.Fatal(err)
		}

		if position := seek.GetPosition(); int(position.Row) != tick/6 || position.Tick != tick%6 || fmEnergy(got.Stereo.Frames) == 0 || !slices.Equal(want.Stereo.Frames, got.Stereo.Frames) {
			t.Fatalf("tick %d: seek at %+v differs from continuous playback",
				tick,
				position)
		}
	}
}

func TestXMFilterMacroAudio(t *testing.T) {
	attack := func(command byte) []mixing.StereoFrame {
		data := xmSequence([]sequenceCell{{inst: 1, command: command, param: 20}, {command: command, param: 127}, {inst: 1}, {}})
		return renderSequence(t, data, 13)[12]
	}

	if !slices.Equal(attack(0x23), attack(0)) {
		t.Error("Z7F without a note did not open the filter on the next attack")
	}

	render := func(command byte, macro string) [][]mixing.StereoFrame {
		data := xmSequence([]sequenceCell{{inst: 1, command: command, param: 20}, {inst: 1}, {}})
		if macro != "" {
			var table filter.MacroTable
			copy(table.Parameterized[0][:], macro)
			data.ChannelSettings[0].Memory.Shared.Macros = &table
		}

		return renderSequence(t, data, 8)
	}

	plain := render(0, "")
	low := render(0x23, "")
	embedded := render(0x23, "F0F000z")
	high := render(0x23, "F0F00210F0F000z")
	for _, tick := range []int{0, 6} {
		if fmEnergy(low[tick]) == 0 || slices.Equal(plain[tick], low[tick]) || !slices.Equal(low[tick], embedded[tick]) || slices.Equal(low[tick], high[tick]) {
			t.Errorf("tick %d: cutoff or mode did not reach XM audio", tick)
		}
	}
}

func TestXMMIDIMacros(t *testing.T) {
	var table filter.MacroTable
	copy(table.Parameterized[1][:], "B007z")
	copy(table.Fixed[0][:], "B00840")
	copy(table.Fixed[1][:], "F0F00020")
	load := func(writer string, embedded bool) *xmLayout.Song[period.Linear] {
		t.Helper()
		var module bytes.Buffer
		header := xmfile.ModuleHeader{VersionNumber: 0x104, HeaderSize: 276, SongLength: 1, NumChannels: 1, NumPatterns: 1, DefaultSpeed: 3, DefaultTempo: 125, Reserved1A: 26, Flags: 1}
		copy(header.IDText[:], "Extended Module: ")
		copy(header.TrackerName[:], writer)
		packed := []byte{0x98, 14, 0xf1, 0x98, 0x23, 0x7f, 0x98, 0x24, 4, 0x98, 0x23, 0x80, 0x98, 0x25, 13, 0x98, 0x24, 20, 0x98, 0x23, 0x81}
		pattern := xmfile.PatternHeader{PatternHeaderLength: 9, NumRows: 7, PackedPatternDataSize: uint16(len(packed))}
		parts := []any{header, pattern, packed}
		if embedded {
			parts = append(parts, []byte("MIDI"), uint32(9*32+binary.Size(table)), [9][32]byte{}, table, []byte("STPM..TD\x02\x00\x90\x01"))
		}

		for _, part := range parts {
			if err := binary.Write(&module, binary.LittleEndian, part); err != nil {
				t.Fatal(err)
			}
		}

		data, err := xmLoad.XM(&module, nil)
		if err != nil {
			t.Fatal(err)
		}

		return data.(*xmLayout.Song[period.Linear])
	}

	for _, writer := range []string{"OpenMPT 1.32", "BeRoTracker"} {
		data := load(writer, true)
		if data.InitialBPM != 400 {
			t.Fatal("lost properties after MIDI chunk")
		}

		memory := &data.ChannelSettings[0].Memory
		probe := xmModulationProbe{memory: memory}
		itMem := &itChannel.Memory{Shared: &itChannel.SharedMemory{Macros: &table}}
		control := modulationProbe[period.Linear, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPan.Panning]{memory: itMem}
		if err := itChannel.SetActiveMacro[period.Linear](0xf1).RowStart(0, &control); err != nil {
			t.Fatal(err)
		}

		for row, ticks := range []int{1, 3, 3, 3, 3, 1, 1} {
			cell := data.Patterns[0][row].(xmLayout.Row[period.Linear])[0]
			effect := xmChannel.EffectFactory[period.Linear](memory, cell)
			if row == 0 {
				if selector, ok := effect.(interface {
					RowStart(index.Channel, machine.Machine[period.Linear, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning]) error
				}); ok {
					if err := selector.RowStart(0, &probe); err != nil {
						t.Fatal(err)
					}
				}

				continue
			}

			var reference instruction.Instruction = itChannel.MIDIMacro[period.Linear](cell.EffectParameter)
			if cell.Effect != 0x23 {
				reference = itChannel.SmoothMIDI[period.Linear](cell.EffectParameter)
			}

			if cell.Effect == 0x25 && writer != "BeRoTracker" {
				reference = nil
			}

			probe.ticks, control.ticks = ticks, ticks
			for tick := range ticks {
				probe.tick, control.tick = tick, tick
				if err := probe.DoInstructionTick(0, effect); err != nil {
					t.Fatal(err)
				}

				if err := control.DoInstructionTick(0, reference); err != nil {
					t.Fatal(err)
				}
			}

			if !slices.Equal(probe.midi, control.midi) || !slices.Equal(probe.filters, control.filters) {
				t.Fatalf("%s row %d: XM %v %v IT %v %v",
					writer,
					row,
					probe.midi,
					probe.filters,
					control.midi,
					control.filters)
			}
		}

		want := [][4]byte{{0, 0xb0, 7, 127}, {0, 0xb0, 7, 86}, {1, 0xb0, 7, 45}, {2, 0xb0, 7, 4}, {0, 0xb0, 8, 64}}
		if writer == "BeRoTracker" {
			want = append(want, [4]byte{0, 0xb0, 7, 7}, [4]byte{1, 0xb0, 7, 10}, [4]byte{2, 0xb0, 7, 13})
		}

		want = append(want, [4]byte{0, 0xb0, 7, 20})
		if !slices.Equal(probe.midi, want) || !slices.Equal(probe.filters, [][2]byte{{0xa0, 0}}) {
			t.Fatal(probe.midi, probe.filters)
		}
	}

	plain := load("FastTracker v2.00", false)
	memory := &plain.ChannelSettings[0].Memory
	probe := xmModulationProbe{memory: memory}
	cell := plain.Patterns[0][1].(xmLayout.Row[period.Linear])[0]
	if err := probe.DoInstructionTick(0, xmChannel.EffectFactory[period.Linear](memory, cell)); err != nil || !slices.Equal(probe.filters, [][2]byte{{255, 0}}) || len(probe.midi) != 0 {
		t.Fatal(err, probe.filters, probe.midi)
	}
}

func TestS3MPixPlayAcrossPatterns(t *testing.T) {
	header := s3mfile.ModuleHeader{SCRM: [4]byte{'S', 'C', 'R', 'M'}, Type: 16, Reserved1C: 26, OrderCount: 2, PatternCount: 2, TrackerVersion: 0x1310, FileFormatInformation: 2, GlobalVolume: 64, InitialSpeed: 1, InitialTempo: 125, MixingVolume: 0xc0}
	var channels [32]s3mfile.ChannelSetting
	for number := range channels {
		channels[number] = 255
	}

	channels[0], channels[1], channels[2], channels[3] = 0, 1, 8, 9
	for _, test := range []struct {
		patterns [2][]byte
		convert  bool
	}{
		{[2][]byte{{0, 7}, {9, 15}}, true},
		{[2][]byte{{0, 7, 9, 15}, {16}}, false},
	} {
		var raw bytes.Buffer
		write := func(part any) {
			t.Helper()
			if err := binary.Write(&raw, binary.LittleEndian, part); err != nil {
				t.Fatal(err)
			}
		}

		pointers := [2]uint16{7, 13}
		write(header)
		write(channels)
		write([2]byte{0, 1})
		write(pointers)
		for number, values := range test.patterns {
			write(make([]byte, int(pointers[number])*16-raw.Len()))
			write(uint16(66 + len(values)*3))
			for _, value := range values {
				write([4]byte{0x80 | byte(number), 26, value, 0})
			}

			write(make([]byte, 64-len(values)))
		}

		loaded, err := s3mLoad.S3M(bytes.NewReader(raw.Bytes()), nil)
		if err != nil {
			t.Fatal(err)
		}

		data := loaded.(*s3mLayout.Song)
		for number, values := range test.patterns {
			for row, value := range values {
				command := byte(26)
				if test.convert {
					command, value = 19, 0x80|value
				}

				cell := data.Patterns[number][row].(s3mLayout.Row)[number]
				if byte(cell.Command) != command || byte(cell.Info) != value {
					t.Fatal(test.patterns, number, row, cell)
				}
			}
		}
	}
}

func TestS3MPixPlay(t *testing.T) {
	isMacro := func(cell s3mChannel.Data) bool {
		memory := &s3mChannel.Memory{Shared: &s3mChannel.SharedMemory{}}
		_, ok := s3mChannel.EffectFactory(memory, cell).(s3mChannel.MIDIMacro)
		return ok
	}

	load := func(writer uint16, marker string, control bool, values ...byte) *s3mLayout.Song {
		t.Helper()
		header := s3mfile.ModuleHeader{SCRM: [4]byte{'S', 'C', 'R', 'M'}, Type: 16, Reserved1C: 26, OrderCount: 2, PatternCount: 1, TrackerVersion: writer, FileFormatInformation: 2, GlobalVolume: 64, InitialSpeed: 1, InitialTempo: 125, MixingVolume: 0xc0}
		copy(header.Reserved34[:], marker)
		var channels [32]s3mfile.ChannelSetting
		for number := range channels {
			channels[number] = 255
		}

		channels[0], channels[1], channels[2], channels[3] = 0, 1, 8, 9
		var packed []byte
		for _, value := range values {
			command := byte(26)
			if control {
				command, value = 19, 0x80|value
			}

			packed = append(packed, 0xa0, 0x40, 1, command, value, 0)
		}

		packed = append(packed, 0x80, 28, 0x77)
		packed = append(packed, make([]byte, 64-len(values))...)
		var raw bytes.Buffer
		for _, part := range []any{header, channels, [2]byte{0, 255}, uint16(7), [12]byte{}, uint16(len(packed) + 2), packed} {
			if err := binary.Write(&raw, binary.LittleEndian, part); err != nil {
				t.Fatal(err)
			}
		}

		loaded, err := s3mLoad.S3M(bytes.NewReader(raw.Bytes()), nil)
		if err != nil {
			t.Fatal(err)
		}

		data := loaded.(*s3mLayout.Song)
		data.Instruments = s3mSequence([]sequenceCell{{inst: 1}}, false).Instruments
		alternate := data.Patterns[0][len(values)].(s3mLayout.Row)[0]
		if data.NumChannels != 4 || alternate.Command != 28 || !isMacro(alternate) {
			t.Fatal("wrong channel count or command 28 changed", data.NumChannels)
		}

		return data
	}

	const early = 0x131f
	for name, test := range map[string]struct {
		writer uint16
		values []byte
	}{
		"three off-center events below four channels": {early, []byte{0, 8, 9, 15}},
		"only left":                         {early, []byte{7, 0, 2, 1}},
		"only right":                        {early, []byte{9, 14, 15, 13}},
		"excess right equals channel count": {early, []byte{7, 9, 10, 11, 12, 15}},
		"one value above 15":                {early, []byte{7, 0, 9, 15, 16}},
		"ST3.20":                            {0x1320, []byte{7, 0, 9, 15}},
		"other writer":                      {0x2310, []byte{7, 0, 9, 15}},
	} {
		data := load(test.writer, "", false, test.values...)
		for row, value := range test.values {
			cell := data.Patterns[0][row].(s3mLayout.Row)[0]
			if cell.Command != 26 || byte(cell.Info) != value || !isMacro(cell) {
				t.Error(name, row, cell)
			}
		}
	}

	for name, values := range map[string][]byte{
		"right excess one below channel count": {7, 9, 10, 11, 15},
		"left excess equal to channel count":   {0, 1, 2, 3, 7, 9},
	} {
		data := load(early, "", false, values...)
		for row, value := range values {
			cell := data.Patterns[0][row].(s3mLayout.Row)[0]
			if cell.Command != 19 || byte(cell.Info) != 0x80|value || isMacro(cell) {
				t.Error(name, row, cell)
			}
		}
	}

	values := []byte{0, 15, 8, 7, 9}
	other := load(early, "SCLUB2.0", false, values...)
	for row := range values {
		if !isMacro(other.Patterns[0][row].(s3mLayout.Row)[0]) {
			t.Fatal("Sound Club is not a Scream Tracker writer", row)
		}
	}

	data, control := load(early, "", false, values...), load(early, "", true, values...)
	got, want := renderSequence(t, data, len(values)), renderSequence(t, control, len(values))
	for row, value := range values {
		cell := data.Patterns[0][row].(s3mLayout.Row)[0]
		if cell.Command != 19 || byte(cell.Info) != 0x80|value || isMacro(cell) || fmEnergy(want[row]) == 0 || !slices.Equal(got[row], want[row]) {
			t.Errorf("Z%02X did not become S8x before macro dispatch: %+v",
				value,
				cell)
		}
	}

	if slices.Equal(want[0], want[1]) {
		t.Fatal("left and right S8x controls are identical")
	}
}

func TestS3MMIDIMacros(t *testing.T) {
	for _, ticks := range []int{1, 3} {
		for _, command := range []byte{26, 28} {
			for _, value := range []byte{0x7f, 0x80} {
				mem := &s3mChannel.Memory{Shared: &s3mChannel.SharedMemory{}}
				probe := s3mModulationProbe{memory: mem}
				cell := s3mChannel.Data{What: s3mfile.PatternFlagCommand, Command: command, Info: s3mChannel.DataEffect(value)}
				effect := s3mChannel.EffectFactory(mem, cell)
				itMem := &itChannel.Memory{Shared: &itChannel.SharedMemory{}}
				itProbe := modulationProbe[period.Linear, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPan.Panning]{memory: itMem}
				itData := trackerSequence("it", []sequenceCell{{command: command, param: value}}).(*itLayout.Song[period.Linear])
				itEffect := itChannel.EffectFactory[period.Linear](itMem, itData.Patterns[0][0].(itLayout.Row[period.Linear])[0])
				for tick := range ticks {
					probe.tick, itProbe.tick = tick, tick
					if err := probe.DoInstructionTick(0, effect); err != nil {
						t.Fatal(err)
					}

					if err := itProbe.DoInstructionTick(0, itEffect); err != nil {
						t.Fatal(err)
					}
				}

				want := [2]byte{255, 0}
				if value == 0x80 {
					want = [2]byte{0, 128}
				}

				count := 1
				if command == 28 {
					count = ticks
				}

				if !slices.Equal(probe.filters, [][2]byte{want}) || !slices.Equal(itProbe.filters, slices.Repeat([][2]byte{want}, count)) {
					t.Fatalf("command %d param %02x: S3M %v IT %v",
						command,
						value,
						probe.filters,
						itProbe.filters)
				}
			}
		}
	}

	render := func(selector, command, param byte) []mixing.StereoFrame {
		data := s3mSequence([]sequenceCell{{inst: 1, command: 19, param: selector}, {command: command, param: param}, {}}, false)
		return renderSequence(t, data, 8)[7]
	}

	plain, filtered := render(0xf0, 0, 0), render(0xf0, 26, 20)
	if slices.Equal(plain, filtered) || !slices.Equal(plain, render(0xf1, 26, 20)) || !slices.Equal(filtered, render(0xf0, 28, 20)) {
		t.Fatal("selected filter macro or alternate S3M command did not reach the PCM voice")
	}
}

func TestXMExtendedCommands(t *testing.T) {
	for _, restricted := range []bool{false, true} {
		data := xmSequence([]sequenceCell{{inst: 1, command: 0x21, param: 0x62}, {}})
		data.InitialTempo = 1
		data.ChannelSettings[0].Memory.Shared.RestrictXCommand = restricted
		positions := []machine.Position{{}, {Tick: 1}, {Tick: 2}, {Row: 1}}
		if restricted {
			positions = []machine.Position{{}, {Row: 1}}
		}

		checkOrders(t, data, settings.UserSettings{}, positions...)
	}

	render := func(param byte) [][]mixing.StereoFrame {
		data := xmSequence([]sequenceCell{{inst: 1}, {command: 0x21, param: param}, {command: 0x21, param: 0x90}, {}})
		data.InitialTempo = 1
		payload := data.Instruments[0].Inst.(*instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning])
		payload.PanEnv = envelope.Envelope[xmPan.Panning]{Enabled: true, Length: 8, Values: []envelope.Point[xmPan.Panning]{{Length: 8, Y: 192}, {Pos: 8, Y: 192}}}
		return renderSequence(t, data, 3)
	}

	plain := render(0)
	for _, param := range []byte{0x79, 0x91, 0x9f} {
		got := render(param)
		if slices.Equal(got[1], plain[1]) || param == 0x91 && !slices.Equal(got[2], plain[2]) {
			t.Fatalf("X%02x did not affect envelope, surround or direction as expected",
				param)
		}
	}

	data := xmSequence([]sequenceCell{{inst: 1, command: 0x21, param: 0xa1}, {inst: 1, command: 9, param: 1}, {inst: 1, command: 9}, {}})
	data.InitialTempo = 1
	payload := data.Instruments[0].Inst.(*instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning])
	raw := make([]byte, 67000)
	for frame := 65536; frame < len(raw); frame++ {
		raw[frame] = 32
		if frame >= 65792 {
			raw[frame] = 64
		}
	}

	payload.Sample, payload.Loop = pcm.NewSample(raw, len(raw), 1, pcm.SampleDataFormat8BitSigned), nil
	frames := renderSequence(t, data, 3)
	if fmEnergy(frames[0]) == 0 || fmEnergy(frames[1]) <= fmEnergy(frames[0]) || !slices.Equal(frames[1], frames[2]) {
		t.Fatal("XA1, 901 and 900 failed to retain the high and low sample offsets")
	}
}

func TestNonITPanbrello(t *testing.T) {
	for _, tracker := range []string{"s3m", "xm"} {
		waveform, panbrello := byte(19), byte(25)
		if tracker == "xm" {
			waveform, panbrello = 0x21, 0x22
		}

		for _, selector := range []byte{0x50, 0x52, 0x5a} {
			for _, base := range []byte{128, 240} {
				rows := []sequenceCell{{inst: 1, command: waveform, param: selector}, {command: panbrello, param: 0x47}, {command: panbrello, param: 3}, {command: panbrello}, {}, {}}
				render := func(rows []sequenceCell, pan byte) [][]mixing.StereoFrame {
					if tracker == "xm" {
						data := xmSequence(rows)
						data.InitialTempo = 1
						data.ChannelSettings[0].Memory.Shared.ModPlugExtensions = true
						data.ChannelSettings[0].InitialPanning = xmPan.Panning(pan)
						return renderSequence(t, data, 5)
					}

					data := s3mSequence(rows, false)
					data.InitialTempo = 1
					data.ChannelSettings[0].InitialPanning = s3mPan.FromMOD(pan)
					return renderSequence(t, data, 5)
				}

				got := render(rows, base)
				deltas := []int{0, 43, 22, 26, 0}
				if selector&7 == 2 {
					deltas = []int{0, 111, 47, 47, 0}
				}

				for tick, delta := range deltas {
					pan := byte(min(255, int(base)+delta))
					want := render([]sequenceCell{{inst: 1}, {}, {}, {}, {}, {}}, pan)
					if !slices.Equal(got[tick], want[tick]) {
						t.Fatalf("%s selector %02x base %d tick %d: expected pan %d",
							tracker,
							selector,
							base,
							tick,
							pan)
					}
				}
			}
		}
	}
}

func TestITPanbrelloNote(t *testing.T) {
	for _, command := range []byte{0, 7} {
		render := func(panbrello bool) [][]mixing.StereoFrame {
			rows := []sequenceCell{
				{inst: 1},
				{command: 7, param: 1},
				{inst: 1, command: command, param: 1},
				{},
				{},
			}

			if panbrello {
				rows[0].command, rows[0].param = 25, 0x48
			}

			data := trackerSequence("it", rows).(*itLayout.Song[period.Linear])
			data.ChannelSettings[0].InitialPanning = 128
			data.Patterns[0][2].(itLayout.Row[period.Linear])[0].Note = 64
			return renderSequence(t, data, 24)
		}

		got, plain := render(true), render(false)
		for tick := 6; tick < len(got); tick++ {
			if same := slices.Equal(got[tick], plain[tick]); same != (tick >= 12) {
				t.Fatalf("command %d tick %d: held pan matches base = %t",
					command,
					tick,
					same)
			}
		}
	}
}

func TestITPanbrelloHold(t *testing.T) {
	for _, old := range []bool{false, true} {
		render := func(rows []sequenceCell) [][]mixing.StereoFrame {
			data := trackerSequence("it", rows).(*itLayout.Song[period.Linear])
			data.ChannelSettings[0].Memory.Shared.OldEffectMode = old
			data.ChannelSettings[0].InitialPanning = 128
			return renderSequence(t, data, 30)
		}

		rows := []sequenceCell{
			{inst: 1, command: 25, param: 0x48},
			{},
			{command: 24, param: 128},
			{},
			{inst: 1},
			{},
		}

		got := render(rows)
		rows[0].command, rows[0].param = 0, 0
		rows[1] = sequenceCell{command: 24, param: 158}
		want := render(rows)
		for tick := 6; tick < len(got); tick++ {
			if !slices.Equal(got[tick], want[tick]) {
				t.Fatalf("old=%t tick %d: held or explicitly cleared pan mismatch",
					old,
					tick)
			}
		}
	}
}

func TestITTremoloLevels(t *testing.T) {
	for _, old := range []bool{false, true} {
		for _, base := range []byte{0, 32, 64} {
			render := func(level byte, command byte) [][]mixing.StereoFrame {
				data := trackerSequence("it", []sequenceCell{{inst: 1, command: command, param: 0x48}, {command: command}, {}}).(*itLayout.Song[period.Linear])
				data.ChannelSettings[0].Memory.Shared.OldEffectMode = old
				data.Instruments[0].Static.Volume = itVolume.Volume(level)
				return renderSequence(t, data, 12)
			}

			got, full := render(base, 18), render(64, 0)
			phase := 0
			for tick := range got {
				wave := [...]int{0, 24, 45, 59, 64, 59, 45, 24, 0, -24, -45, -59}[phase]
				want := float32(min(max(int(base)*4+wave, 0), 256))
				level := float32(got[tick][0][0]) * 256 / float32(full[tick][0][0])
				if full[tick][0][0] == 0 || level < want-0.001 || level > want+0.001 {
					t.Fatalf("old=%t base %d tick %d: %v want %v",
						old,
						base,
						tick,
						level,
						want)
				}

				if !old || tick%6 != 0 {
					phase++
				}
			}
		}
	}
}

func TestITVibratoRecall(t *testing.T) {
	mem := &itChannel.Memory{Shared: &itChannel.SharedMemory{}}
	probe := modulationProbe[period.Linear, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPan.Panning]{memory: mem, tick: 1}
	for _, step := range []struct {
		cmd, param, column byte
		speed              int
		depth              float32
	}{
		{'H', 0x48, 0, 4, 32},
		{'U', 0, 0, 4, 32},
		{'U', 0x48, 0, 4, 8},
		{'H', 0, 0, 4, 8},
		{'H', 0x10, 0, 1, 8},
		{'K', 1, 0, 1, 8},
		{'@', 0, 0xcb, 1, 8},
		{'@', 0, 0xce, 1, 12},
		{'U', 0x20, 0xcf, 2, 16},
		{'H', 0, 0, 2, 16},
	} {
		cell := itChannel.Data[period.Linear]{Effect: itChannel.Command(step.cmd - '@'), EffectParameter: itChannel.DataEffect(step.param), VolPan: step.column}
		if step.column != 0 {
			cell.What |= itfile.ChannelDataFlagVolPan
		}

		if step.cmd != '@' {
			cell.What |= itfile.ChannelDataFlagCommand
		}

		probe.reads = nil
		if err := probe.DoInstructionTick(0, itChannel.EffectFactory[period.Linear](mem, cell)); err != nil {
			t.Fatal(err)
		}

		if len(probe.reads) != 1 || probe.reads[0] != (oscRead{machine.OscillatorVibrato, step.speed, step.depth}) {
			t.Fatalf("%+v reads %v",
				step,
				probe.reads)
		}
	}
}

func TestXMColumnVibrato(t *testing.T) {
	mem := &xmChannel.Memory{Shared: &xmChannel.SharedMemory{}}
	probe := xmModulationProbe{memory: mem, level: 32}
	probe.phase[machine.OscillatorVibrato] = 11
	for _, row := range []struct {
		column, effect, param byte
		speed                 int
		depth                 float32
	}{
		{0xa6, 0, 0, 0, 0},
		{0, 4, 3, 6, 12},
		{0, 4, 0x74, 7, 16},
		{0xb3, 0, 0, 7, 12},
		{0xa0, 0, 0, 0, 0},
		{0xb0, 0, 0, 7, 12},
		{0, 6, 4, 7, 12},
		{0xb5, 4, 0x20, 2, 20},
		{0xb0, 7, 0x47, 2, 20},
	} {
		cell := xmChannel.Data[period.Linear]{Volume: xmVolume.VolEffect(row.column), Effect: xmChannel.Command(row.effect), EffectParameter: xmChannel.DataEffect(row.param)}
		if row.column != 0 {
			cell.What |= 4
		}

		if row.effect != 0 {
			cell.What |= 0x18
		}

		effect := xmChannel.EffectFactory[period.Linear](mem, cell)
		for tick := range 2 {
			probe.tick, probe.reads = tick, nil
			if err := probe.DoInstructionTick(0, effect); err != nil {
				t.Fatal(err)
			}

			var want []oscRead
			if row.speed != 0 {
				want = append(want, oscRead{machine.OscillatorVibrato, tick * row.speed, row.depth})
			}

			if row.effect == 7 {
				want = append(want, oscRead{machine.OscillatorTremolo, tick * 4, 127})
			}

			if !slices.Equal(probe.reads, want) {
				t.Fatalf("%+v tick %d: %v want %v",
					row,
					tick,
					probe.reads,
					want)
			}
		}
	}
}

func TestS3MVibratoDepth(t *testing.T) {
	for _, st3 := range []bool{false, true} {
		for _, st2 := range []bool{false, true} {
			mem := &s3mChannel.Memory{Shared: &s3mChannel.SharedMemory{ST3: st3, ST2Vibrato: st2}}
			probe := s3mModulationProbe{memory: mem, tick: 1}
			probe.phase[machine.OscillatorVibrato] = 64
			for step, effect := range []instruction.Instruction{
				s3mChannel.Vibrato(0x48),
				s3mChannel.FineVibrato(0),
				s3mChannel.Vibrato(0),
				s3mChannel.FineVibrato(0x48),
				s3mChannel.Vibrato(0),
				s3mChannel.Vibrato(0x10),
				s3mChannel.NewVibratoVolumeSlide(mem, 'K'-'@', 4),
			} {
				phase := probe.phase[machine.OscillatorVibrato]
				if err := probe.DoInstructionTick(0, effect); err != nil {
					t.Fatal(err)
				}

				depth := []int{32, 32, 32, 8, 8, 8, 8}[step]
				if st3 {
					depth = []int{32, 8, 32, 8, 32, 32, 32}[step]
				}

				if st2 {
					depth *= 2
				}

				want := period.Delta(-phase * depth / 64)
				speed := 4
				if step >= 5 {
					speed = 1
				}

				if probe.pitch[step] != want || probe.phase[machine.OscillatorVibrato] != phase+speed {
					t.Fatalf("ST3=%v ST2=%v step %d: pitch %v want %v, phase %v",
						st3,
						st2,
						step,
						probe.pitch[step],
						want,
						probe.phase)
				}
			}
		}
	}
}

func TestS3MModulationClock(t *testing.T) {
	for _, shared := range []*s3mChannel.SharedMemory{{ST3: true}, {ModCompatibility: true}, {ModCompatibility: true, ProTracker: true}} {
		mem := &s3mChannel.Memory{Shared: shared}
		probe := s3mModulationProbe{memory: mem, level: 32}
		probe.phase[machine.OscillatorVibrato], probe.phase[machine.OscillatorTremolo] = 9, 15
		for _, effect := range []instruction.Instruction{s3mChannel.Vibrato(0x48), s3mChannel.FineVibrato(0x48), s3mChannel.Tremolo(0x48), s3mChannel.NewVibratoVolumeSlide(mem, 'K'-'@', 4)} {
			which := machine.OscillatorVibrato
			if _, ok := effect.(s3mChannel.Tremolo); ok {
				which = machine.OscillatorTremolo
			}

			for _, tick := range []int{0, 0, 1, 2, 0} {
				before := probe.phase
				probe.tick, probe.reads = tick, nil
				probe.pitch, probe.volume = nil, nil
				if err := probe.DoInstructionTick(0, effect); err != nil {
					t.Fatal(err)
				}

				reads := 1
				if tick == 0 && shared.ProTracker {
					reads = 0
				}

				if tick > 0 {
					before[which] += 4
				}

				if probe.phase != before || len(probe.reads) != reads || len(probe.pitch)+len(probe.volume) != reads || reads != 0 && probe.reads[0].oscil != which {
					t.Fatalf("%+v %T tick %d: reads %v phase %v want %v",
						shared,
						effect,
						tick,
						probe.reads,
						probe.phase,
						before)
				}
			}
		}
	}
}

type waveformReader interface {
	GetNextChannelWavetableValue(index.Channel, int, float32, machine.Oscillator) (float32, error)
}

func readWave(t *testing.T, player waveformReader, which machine.Oscillator, step int) int {
	t.Helper()
	value, err := player.GetNextChannelWavetableValue(0, step, 127, which)
	if err != nil {
		t.Fatal(err)
	}

	return int(value)
}

func TestTrackerWaveforms(t *testing.T) {
	for _, format := range []string{"xm", "mod", "s3m"} {
		var data song.Data
		switch format {
		case "xm":
			data = xmSequence([]sequenceCell{{command: 14, param: 0x4d}, {command: 14, param: 0x7c}, {inst: 1}, {inst: 1}, {}})
		case "mod":
			data = loadedMOD(t, 4, []modfile.Channel{{0, 0, 14, 0x4d}, {0, 0, 14, 0x7c}, {1, 0xac, 0x10, 0}, {1, 0xac, 0x10, 0}}, 0)
		default:
			data = s3mSequence([]sequenceCell{{command: 19, param: 0x3d}, {command: 19, param: 0x4c}, {inst: 1}, {inst: 1}, {}}, false)
		}

		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		reader := player.(waveformReader)
		for tick := range 19 {
			if err := player.Advance(); err != nil {
				t.Fatal(err)
			}

			if tick == 12 {
				readWave(t, reader, machine.OscillatorVibrato, 31)
				readWave(t, reader, machine.OscillatorTremolo, 16)
				want := 124
				if format == "s3m" {
					want = -124
				}

				if value := readWave(t, reader, machine.OscillatorVibrato, 0); value != want {
					t.Fatalf("%s ramp at 31: %d want %d",
						format,
						value,
						want)
				}
			}
		}

		vib := readWave(t, reader, machine.OscillatorVibrato, 0)
		trem := readWave(t, reader, machine.OscillatorTremolo, 0)
		if format == "s3m" && (vib != 0 || trem != 0) || format != "s3m" && (vib != 124 || trem != 127) {
			t.Fatalf("%s after second note: vibrato %d tremolo %d",
				format,
				vib,
				trem)
		}
	}
}

func TestXMFT2RampOrder(t *testing.T) {
	render := func(tremolo bool) [2]float32 {
		rows := []sequenceCell{{inst: 1, volume: 32, command: 14, param: 0x71}, {}, {}, {}}
		if tremolo {
			rows[2] = sequenceCell{command: 7, param: 0x14}
		}

		data := xmSequence(rows)
		setXMColumn(data, 1, 0xa1)
		setXMColumn(data, 2, 0xb1)
		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(8000)
		var result [2]float32
		for tick := range 14 {
			if tick == 12 {
				readWave(t, player.(waveformReader), machine.OscillatorVibrato, 31)
				readWave(t, player.(waveformReader), machine.OscillatorTremolo, 31)
			}

			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			if tick >= 12 {
				result[tick-12] = float32(out.Stereo.Frames[0][0])
			}
		}

		return result
	}

	got, base := render(true), render(false)
	for tick, want := range []float32{47.5, 32.25} {
		if level := got[tick] * 32 / base[tick]; base[tick] == 0 || level < want-0.0001 || level > want+0.0001 {
			t.Fatalf("ramp tick %d: level %v want %v",
				tick,
				level,
				want)
		}
	}
}

func TestMODModulationFirstTick(t *testing.T) {
	for _, channels := range []int{4, 8} {
		for _, command := range []byte{4, 6, 7} {
			events := []modfile.Channel{{0, 0, 14, 0x4e}, {0, 0, 14, 0x7e}, {1, 0xac, 0x14, 0x18}, {0, 0, 12, 32}, {0, 0, command, 0x18}, {}}
			if command == 6 {
				events[4][3] = 1
			}

			data := loadedMOD(t, channels, events, 0)
			data.InitialTempo = 1
			got := renderSequence(t, data, 5)
			events[4] = modfile.Channel{}
			control := loadedMOD(t, channels, events, 0)
			control.InitialTempo = 1
			base := renderSequence(t, control, 5)
			if same := slices.Equal(got[4], base[4]); same != (channels == 4) {
				t.Fatalf("%d channels %X: first tick matched unmodulated row: %v",
					channels,
					command,
					same)
			}
		}
	}
}

func TestTremoloPeaks(t *testing.T) {
	for _, level := range []byte{0, 1, 32, 63} {
		for _, wave := range []int{-127, 127} {
			for _, format := range []string{"xm", "mod", "s3m"} {
				var delta types.VolumeDelta
				if format == "xm" {
					probe := xmModulationProbe{memory: &xmChannel.Memory{}, level: xmVolume.XmVolume(level)}
					probe.phase[machine.OscillatorTremolo] = wave
					if err := xmChannel.Tremolo[period.Linear](0x4f).Tick(0, &probe, 1); err != nil {
						t.Fatal(err)
					}

					delta = probe.volume[0]
				} else {
					probe := s3mModulationProbe{memory: &s3mChannel.Memory{Shared: &s3mChannel.SharedMemory{ModCompatibility: format == "mod"}}, level: s3mVolume.Volume(level)}
					probe.phase[machine.OscillatorTremolo] = wave
					if err := s3mChannel.Tremolo(0x4f).Tick(0, &probe, 1); err != nil {
						t.Fatal(err)
					}

					delta = probe.volume[0]
				}

				want := types.VolumeDelta(59.5)
				if format == "s3m" {
					want = 29.75
				}

				if wave < 0 {
					want = -want
				}

				if level == 0 {
					want = 0
				}

				if delta != want {
					t.Fatalf("%s base %d wave %d: %v want %v",
						format,
						level,
						wave,
						delta,
						want)
				}
			}
		}
	}
}

func TestTremoloClipping(t *testing.T) {
	for _, format := range []string{"xm", "s3m", "mod"} {
		selector, tremolo, square := byte(19), byte(18), byte(0x42)
		if format == "xm" {
			selector, tremolo, square = 14, 7, 0x72
		}

		for _, level := range []byte{1, 63} {
			rows := []sequenceCell{{inst: 1, volume: level, command: selector, param: square}, {command: tremolo, param: 0x8f}, {}}
			got := renderSequence(t, trackerSequence(format, rows), 12)
			rows[0].volume, rows[1] = 64, sequenceCell{}
			full := renderSequence(t, trackerSequence(format, rows), 12)
			if level == 63 && !slices.Equal(got[6], full[6]) {
				t.Fatalf("%s: positive square did not clamp to full gain",
					format)
			}
			if level == 1 {
				for _, frame := range got[11] {
					if frame != (mixing.StereoFrame{}) {
						t.Fatalf("%s: negative square did not clamp to silence: %v",
							format,
							frame)
					}
				}
			}
		}
	}
}

func TestTremoloRecall(t *testing.T) {
	for _, format := range []string{"xm", "s3m", "mod", "it"} {
		command, slide := byte(18), byte(4)
		if format == "xm" {
			command, slide = 7, 10
		}

		rows := []sequenceCell{
			{inst: 1, volume: 32},
			{command: command, param: 0x43},
			{},
			{command: slide, param: 3},
			{command: command},
			{},
			{},
		}
		play := func(rows []sequenceCell) [][]mixing.StereoFrame {
			data := trackerSequence(format, rows)
			if format == "it" {
				data.(*itLayout.Song[period.Linear]).Instruments[0].Static.Volume = 32
			}

			return renderSequence(t, data, 36)
		}

		got := play(rows)
		rows[4].param = 0x43
		explicit := play(rows)
		rows[1], rows[4] = sequenceCell{}, sequenceCell{}
		base := play(rows)
		rows[4] = sequenceCell{command: command, param: 0x43}
		fresh := play(rows)
		phaseRetained := false
		for tick := range got {
			if !slices.Equal(got[tick], explicit[tick]) {
				t.Fatalf("%s tick %d: recall changed depth or speed",
					format,
					tick)
			}

			if tick == 11 && slices.Equal(got[tick], base[tick]) {
				t.Fatalf("%s: ending tick had no gain delta",
					format)
			}

			if tick/6 == 4 {
				phaseRetained = phaseRetained || !slices.Equal(got[tick], fresh[tick])
			} else if tick/6 != 1 && !slices.Equal(got[tick], base[tick]) {
				t.Fatalf("%s tick %d: stale gain after tremolo",
					format,
					tick)
			}
		}

		if !phaseRetained {
			t.Fatalf("%s: recalled tremolo restarted at phase zero",
				format)
		}
	}
}

func TestTremoloIsolation(t *testing.T) {
	for _, format := range []string{"xm", "s3m", "mod", "it"} {
		vibrato, tremolo := byte('H'-'@'), byte('R'-'@')
		if format == "xm" {
			vibrato, tremolo = 4, 7
		}

		rows := []sequenceCell{
			{inst: 1, volume: 32},
			{command: vibrato, param: 0x45},
			{command: tremolo, param: 0x47},
			{},
			{command: vibrato},
			{command: tremolo},
			{},
			{},
		}

		plain := slices.Clone(rows)
		plain[2], plain[5] = sequenceCell{}, sequenceCell{}
		got := renderSequence(t, trackerSequence(format, rows), 42)
		ref := renderSequence(t, trackerSequence(format, plain), 42)
		changed := false
		for tick := range got {
			same := slices.Equal(got[tick], ref[tick])
			if tick/6 == 2 || tick/6 == 5 {
				changed = changed || !same
			} else if !same {
				t.Fatalf("%s tick %d: tremolo changed vibrato phase or left a volume offset",
					format,
					tick)
			}
		}

		if !changed {
			t.Fatalf("%s: tremolo produced no gain change",
				format)
		}
	}
}

func TestXMInstrumentOnlyTremor(t *testing.T) {
	render := func(command byte) [][]mixing.StereoFrame {
		data := xmSequence([]sequenceCell{
			{inst: 1, command: command, param: 0x12},
			{},
			{inst: 1},
			{command: command},
			{},
		})
		data.Patterns[0][2].(xmLayout.Row[period.Linear])[0].What = 2
		return renderSequence(t, data, 24)
	}

	got, plain := render(0x1d), render(0)
	for tick, gate := range "+++..." + "......" + "++++++" + "+++..." {
		if gate == '.' {
			clear(plain[tick])
		}
		if !slices.Equal(got[tick], plain[tick]) || gate == '+' && got[tick][0] == (mixing.StereoFrame{}) {
			t.Fatalf("tick %d: instrument-only tremor gate %c",
				tick,
				gate)
		}
	}
}

func TestXMTremorTicks(t *testing.T) {
	const tremor = 0x1d
	checkTremorTicks(t, "xm", []sequenceCell{
		{inst: 1, command: tremor, param: 0x12}, {}, {command: tremor}, {inst: 2}, {},
	}, "+++..."+"......"+".++..."+"++++++")
	checkTremorTicks(t, "xm", []sequenceCell{
		{inst: 1}, {command: tremor, param: 0x12}, {command: tremor}, {inst: 1, command: tremor}, {},
	}, "++++++"+"+++..."+".++..."+"+++...")
}

func TestS3MTremorTicks(t *testing.T) {
	const tremor = 'I' - '@'
	checkTremorTicks(t, "s3m", []sequenceCell{
		{inst: 1, command: tremor, param: 0x12}, {command: tremor}, {command: tremor, param: 0x21}, {}, {},
	}, "++...+"+"+...++"+"+..+++"+"++++++")
	checkTremorTicks(t, "s3m", []sequenceCell{
		{inst: 1, command: tremor, param: 0x14}, {}, {command: tremor}, {},
	}, "++...."+"++++++"+".++...")
}

func setXMColumn(data *xmLayout.Song[period.Linear], row int, value byte) {
	event := &data.Patterns[0][row].(xmLayout.Row[period.Linear])[0]
	event.What |= 4
	event.Volume = xmVolume.VolEffect(value)
}

func checkXMLevels(t *testing.T, data *xmLayout.Song[period.Linear], command byte, values []byte) {
	t.Helper()
	rows := make([]sequenceCell, len(values)+1)
	for tick, value := range values {
		rows[tick] = sequenceCell{command: command, param: value}
	}

	rows[0].inst = 1
	control := xmSequence(rows)
	control.InitialTempo = 1
	want := renderSequence(t, control, len(values))
	for tick, block := range renderSequence(t, data, len(values)) {
		if !slices.Equal(block, want[tick]) {
			t.Fatalf("tick %d: expected %02X%02X, got %v want %v",
				tick,
				command,
				values[tick],
				block[0],
				want[tick][0])
		}
	}
}

func TestTrackerGlissando(t *testing.T) {
	rows := []sequenceCell{
		{inst: 1, command: 19, param: 0x11},
		{inst: 1, command: 7, param: 3},
		{command: 7},
		{command: 19, param: 0x10},
		{command: 7},
	}

	it := trackerSequence("it", rows).(*itLayout.Song[period.Linear])
	it.ChannelSettings = append(it.ChannelSettings, it.ChannelSettings[0])
	it.Patterns[0][1].(itLayout.Row[period.Linear])[0].Note = 67
	s3m := s3mSequence(rows, false)
	s3m.ChannelSettings = append(s3m.ChannelSettings, s3m.ChannelSettings[0])
	s3m.NumChannels, s3m.ChannelOrders = 2, []index.Channel{0, 1}
	s3m.Patterns[0][1].(s3mLayout.Row)[0].Note = 0x47
	for row := range rows {
		itRow := it.Patterns[0][row].(itLayout.Row[period.Linear])
		s3mRow := s3m.Patterns[0][row].(s3mLayout.Row)
		itRow = append(itRow, itRow[0])
		s3mRow = append(s3mRow, s3mRow[0])
		if row == 0 {
			itRow[1].EffectParameter, s3mRow[1].Info = 0x10, 0x10
		}

		it.Patterns[0][row], s3m.Patterns[0][row] = itRow, s3mRow
	}

	t.Run("it", func(t *testing.T) {
		checkGlissando(t, it, it.MS.PeriodConverter, []period.Linear{{Finetune: 60 * 64}, {Finetune: 61 * 64}, {Finetune: 62 * 64}})
	})
	t.Run("s3m", func(t *testing.T) {
		checkGlissando(t, s3m, s3m.MS.PeriodConverter, []period.Amiga{1712, 1616, 1524})
	})
}

func checkGlissando[Pitch period.Period](t *testing.T, data song.Data, pc period.PeriodConverter[Pitch], grid []Pitch) {
	t.Helper()
	player, err := machine.NewMachine(data, settings.UserSettings{})
	if err != nil {
		t.Fatal(err)
	}

	channels := player.(interface {
		GetChannelPeriod(index.Channel) (Pitch, error)
	})
	var previous Pitch
	var held, stepped, smooth int
	for tick := range 30 {
		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		got, err := channels.GetChannelPeriod(0)
		if err != nil {
			t.Fatal(err)
		}

		control, err := channels.GetChannelPeriod(1)
		if err != nil {
			t.Fatal(err)
		}

		want := control
		if tick >= 6 && tick < 18 {
			for _, pitch := range grid {
				want = pitch
				if pc.GetFrequency(want) >= pc.GetFrequency(control) {
					break
				}
			}

			if any(previous) == any(got) {
				held++
			} else {
				stepped++
			}
		} else if tick > 24 && any(previous) != any(got) {
			smooth++
		}

		if any(got) != any(want) {
			t.Fatalf("tick %d: got %v want %v (control %v)",
				tick,
				got,
				want,
				control)
		}

		previous = got
	}

	if held == 0 || stepped < 2 || smooth != 5 {
		t.Fatalf("held %d, steps %d, smooth %d",
			held,
			stepped,
			smooth)
	}
}

func TestITPortaDestination(t *testing.T) {
	for _, test := range []struct {
		command, speed byte
		legacy, fresh  bool
		want           int
	}{
		{7, 0, false, false, 0},
		{12, 0, false, false, 448},
		{12, 0, true, false, 0},
		{12, 1, false, false, 8},
		{12, 0, false, true, 0},
	} {
		rows := []sequenceCell{{inst: 1}, {inst: 1, command: 7, param: test.speed}, {command: test.command}, {}}
		if test.fresh {
			rows[2], rows[3] = sequenceCell{inst: 1}, rows[2]
			rows = append(rows, sequenceCell{})
		}

		data := trackerSequence("it", rows).(*itLayout.Song[period.Linear])
		data.InitialTempo = 2
		data.ChannelSettings[0].Memory.Shared.LegacyCombinedPorta = test.legacy
		data.Patterns[0][1].(itLayout.Row[period.Linear])[0].Note = 67
		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		for range (len(rows) - 1) * 2 {
			if err := player.Advance(); err != nil {
				t.Fatal(err)
			}
		}

		channel := player.(interface {
			GetChannelPeriod(index.Channel) (period.Linear, error)
		})
		got, err := channel.GetChannelPeriod(0)
		if err != nil || int(got.Finetune) != 60*64+test.want {
			t.Fatalf("%+v got %v",
				test,
				got)
		}
	}
}

func TestXMPortaDestination(t *testing.T) {
	data := xmSequence([]sequenceCell{
		{inst: 1},
		{inst: 1, command: 3, param: 32},
		{inst: 1},
		{command: 3, param: 1},
		{inst: 1, command: 3, param: 1},
		{},
	})
	data.InitialTempo = 2
	data.Patterns[0][1].(xmLayout.Row[period.Linear])[0].Note = 50
	data.Patterns[0][4].(xmLayout.Row[period.Linear])[0].Note = 53
	player, err := machine.NewMachine(data, settings.UserSettings{})
	if err != nil {
		t.Fatal(err)
	}

	channel := player.(interface {
		GetChannelPeriod(index.Channel) (period.Linear, error)
	})
	for tick, want := range []int{0, 0, 0, 64, 0, 0, 0, 64, 64, 68} {
		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		got, err := channel.GetChannelPeriod(0)
		if err != nil || int(got.Finetune) != 48*64+want {
			t.Fatalf("tick %d: %v want +%d",
				tick,
				got,
				want)
		}
	}
}

func TestITPortaSample(t *testing.T) {
	for _, split := range []bool{false, true} {
		for _, mode := range []string{"compatible", "swap", "restart", "ended", "changed", "unmapped"} {
			data := trackerSequence("it", []sequenceCell{{inst: 1}, {inst: 2, command: 7, param: 1}, {inst: 1}, {}}).(*itLayout.Song[period.Linear])
			mem := data.ChannelSettings[0].Memory.Shared
			mem.CompatibleGxx, mem.RestartPortaSample = mode != "swap" && mode != "restart", mode == "restart"
			mem.EFGLinkMode = split
			for idx, inst := range data.Instruments[:2] {
				inst.Static.Volume = itVolume.Volume(28 + idx*24)
				payload := inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning])
				payload.Panning.Set(itPan.Panning(48 + idx*128))
				if mode == "ended" && idx == 0 {
					payload.Loop = nil
					inst.SampleRate = 3000
				}
			}
			glide := &data.Patterns[0][1].(itLayout.Row[period.Linear])[0]
			glide.Note = 67
			defaults := &data.Patterns[0][2].(itLayout.Row[period.Linear])[0]
			defaults.What = itfile.ChannelDataFlagInstrument
			if split {
				data.InstrumentNoteMap = map[uint8]itLayout.SemitoneSamples{
					1: {60: itLayout.NewSemitoneSample(0, 60), 67: itLayout.NewSemitoneSample(1, 67)},
					2: {67: itLayout.NewSemitoneSample(1, 67)},
					3: {60: itLayout.NewSemitoneSample(0, 60)},
				}

				glide.What &^= itfile.ChannelDataFlagInstrument
				if mode == "changed" {
					defaults.Instrument = 2
				}

				if mode == "unmapped" {
					defaults.Instrument = 3
				}
			} else {
				defaults.Instrument = 2
			}

			player, err := machine.NewMachine(data, settings.UserSettings{})
			if err != nil {
				t.Fatal(err)
			}

			channel := player.(machine.Machine[period.Linear, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPan.Panning])
			out := pullOutput(8000)
			for tick := range 13 {
				if err := player.Tick(out); err != nil {
					t.Fatal(err)
				}

				pitch, _ := channel.GetChannelPeriod(0)
				if tick == 6 || tick == 7 {
					want := 60*64 + (tick-6)*4
					if mode == "restart" {
						want = 67 * 64
					}

					if int(pitch.Finetune) != want || (out.Stereo.Frames[0][0] < 0) != (mode == "swap" || mode == "restart") {
						t.Fatalf("%s split %t tick %d: got %v %v want pitch %d",
							mode,
							split,
							tick,
							pitch,
							out.Stereo.Frames[0],
							want)
					}
				}
			}

			if split {
				level, _ := channel.GetChannelVolume(0)
				pan, _ := channel.GetChannelPan(0)
				playing, _ := channel.GetChannelInstrument(0)
				want := 1
				if mode == "compatible" || mode == "unmapped" {
					want = 0
				}

				if playing != data.Instruments[want] || (mode != "unmapped" && (level != 52 || pan != 176)) || (mode == "unmapped" && level != 28) {
					t.Fatalf("%s: wanted sample %d, got first=%t level=%d pan=%d",
						mode,
						want,
						playing == data.Instruments[0],
						level,
						pan)
				}
			}
		}
	}
}

func TestXMPortaInstrument(t *testing.T) {
	for _, split := range []bool{false, true} {
		data := xmSequence([]sequenceCell{
			{inst: 1},
			{inst: 2, command: 3, param: 4},
			{inst: 1},
			{},
		})
		for idx, inst := range data.Instruments {
			inst.Static.Volume = xmVolume.XmVolume(24 + idx*32)
			inst.Inst.(*instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning]).Panning.Set(xmPan.Panning(32 + idx*160))
		}

		glide := &data.Patterns[0][1].(xmLayout.Row[period.Linear])[0]
		glide.Note = 56
		if split {
			glide.Instrument = 1
			data.InstrumentNoteMap = map[uint8]xmLayout.SemitoneSamples{0: {55: 1}}
		}

		data.Patterns[0][2].(xmLayout.Row[period.Linear])[0].What = 1
		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		channel := player.(machine.Machine[period.Linear, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning])
		out := pullOutput(8000)
		for tick := range 13 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			if tick == 5 {
				channel.SetChannelVolume(0, 12)
				channel.SetChannelPan(0, 128)
			}

			if tick < 6 {
				continue
			}

			level, _ := channel.GetChannelVolume(0)
			pan, _ := channel.GetChannelPan(0)
			playing, _ := channel.GetChannelInstrument(0)
			if playing != data.Instruments[0] || level != 24 || pan != 32 || out.Stereo.Frames[0][0] <= 0 {
				t.Fatalf("split %t tick %d: old sample %t level %v pan %v audio %v",
					split,
					tick,
					playing == data.Instruments[0],
					level,
					pan,
					out.Stereo.Frames[0])
			}
		}
	}
}

func TestMODPortaInstrument(t *testing.T) {
	for _, delayed := range []bool{false, true} {
		for _, pro := range []bool{false, true} {
			render := func(rate int, level s3mVolume.Volume, empty bool) [][]mixing.StereoFrame {
				event := sequenceCell{inst: 2, command: 7, param: 4}
				if delayed {
					event.command, event.param = 19, 0xd2
				}

				if empty {
					event.inst = 3
				}

				data := s3mSequence([]sequenceCell{{inst: 1}, event, {}, {}}, true)
				data.ChannelSettings[0].Memory.Shared.ProTracker = pro
				data.Instruments[1].SampleRate = frequency.Frequency(rate)
				data.Instruments[1].Static.Volume = level
				return renderSequence(t, data, 9)
			}

			plain, tuned, empty := render(8363, 32, false), render(16726, 32, false), render(8363, 32, true)
			full := render(8363, 64, false)
			if same := slices.Equal(plain[6], tuned[6]); same == pro || tuned[6][0][0] <= 0 || empty[6][0][0] <= 0 {
				t.Fatalf("delay %t PT %t same %t: %v %v",
					delayed,
					pro,
					same,
					tuned[6][0],
					empty[6][0])
			}

			if delayed && tuned[8][0][0] >= 0 {
				t.Fatalf("delay: missing new onset %v",
					tuned[8][0])
			}

			if !delayed || pro {
				if plain[6][0][0]*2 != full[6][0][0] {
					t.Fatalf("incoming volume not applied delay=%t PT=%t: %v %v",
						delayed,
						pro,
						plain[6][0],
						full[6][0])
				}
			}
		}
	}
}

func TestXMColumnPorta(t *testing.T) {
	play := func(column, command, param byte) [][]mixing.StereoFrame {
		data := xmSequence([]sequenceCell{{inst: 1}, {inst: 1, command: command, param: param}, {command: 3}, {}})
		data.Patterns[0][1].(xmLayout.Row[period.Linear])[0].Note = 89
		if column != 0 {
			setXMColumn(data, 1, column)
		}

		return renderSequence(t, data, 18)
	}

	for _, test := range []struct{ effect, param, want byte }{
		{0, 0, 0x20},
		{3, 0x07, 0x40},
	} {
		got := play(0xf2, test.effect, test.param)
		want := play(0, 3, test.want)
		for tick := range got {
			if !slices.Equal(got[tick], want[tick]) {
				t.Fatalf("F2 + %X%02X tick %d differs from 3%02X",
					test.effect,
					test.param,
					tick,
					test.want)
			}
		}
	}

	if slices.Equal(play(0xf8, 3, 1)[7], play(0, 3, 0)[7]) {
		t.Fatal("doubled F8 speed wrapped to zero")
	}

	delayed := func(column, speed byte) [][]mixing.StereoFrame {
		data := xmSequence([]sequenceCell{{inst: 1}, {inst: 1, command: 3, param: 4}, {inst: 2, command: 14, param: 0xd2}, {inst: 2, command: 3, param: speed}, {}})
		for _, row := range []int{1, 3} {
			data.Patterns[0][row].(xmLayout.Row[period.Linear])[0].Note = 73
		}

		setXMColumn(data, 2, column)
		return renderSequence(t, data, 24)
	}

	got, want := delayed(0xf2, 0), delayed(0xf0, 4)
	if got[13][0][0] <= 0 || got[14][0][0] >= 0 {
		t.Fatal("ED2 did not trigger the second instrument at tick 2")
	}

	for tick := range got {
		if !slices.Equal(got[tick], want[tick]) {
			t.Fatalf("delayed porta changed speed memory at tick %d",
				tick)
		}
	}
}

func TestXMColumnSlides(t *testing.T) {
	data := xmSequence([]sequenceCell{{inst: 1, command: 0x19, param: 0x23}, {}, {command: 0x19}, {}, {}, {}, {command: 0x19, param: 3}, {}})
	setXMColumn(data, 1, 0xd1)
	setXMColumn(data, 3, 0xe2)
	setXMColumn(data, 4, 0xe0)
	setXMColumn(data, 5, 0xd0)
	checkXMLevels(t, data, 8, []byte{
		128, 130, 132, 134, 136, 138, 138, 137, 136, 135, 134, 133, 133, 135, 137, 139, 141, 143,
		143, 145, 147, 149, 151, 153, 153, 153, 153, 153, 153, 153, 153, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	})
	for _, test := range []struct {
		column, command, param, repeat byte
		delta                          int
	}{
		{0x60, 10, 2, 0, -1},
		{0x70, 10, 0x20, 0, 1},
		{0x80, 14, 0xb2, 0xb0, -1},
		{0x90, 14, 0xa2, 0xa0, 1},
	} {
		data := xmSequence([]sequenceCell{{inst: 1, volume: 32, command: test.command, param: test.param}, {}, {}, {command: test.command, param: test.repeat}, {}})
		setXMColumn(data, 1, test.column+1)
		setXMColumn(data, 2, test.column)
		var levels []byte
		level := 32
		for _, amount := range []int{2, 1, 0, 2} {
			for tick := range 6 {
				if (tick == 0) == (test.command == 14) {
					level += test.delta * amount
				}

				levels = append(levels, byte(level))
			}
		}

		checkXMLevels(t, data, 12, levels)
	}
}

func TestXMGlobalVolume(t *testing.T) {
	control := renderSequence(t, xmSequence([]sequenceCell{{inst: 1}, {}}), 6)
	if control[0][0] == (mixing.StereoFrame{}) {
		t.Fatal("silent reference")
	}
	for _, param := range []byte{0, 32, 64, 65, 255} {
		got := renderSequence(t, xmSequence([]sequenceCell{{inst: 1, command: 0x10, param: param}, {}}), 6)
		gain := float32(min(param, 64)) / 64
		for tick, block := range got {
			for frame, stereo := range block {
				for side, value := range stereo {
					if float32(value) != float32(control[tick][frame][side])*gain {
						t.Fatalf("G%02X tick %d frame %d: %v, reference %v",
							param,
							tick,
							frame,
							stereo,
							control[tick][frame])
					}
				}
			}
		}
	}
}

func TestTrackerNoteSequencing(t *testing.T) {
	for _, format := range []string{"it", "xm", "mod", "s3m"} {
		t.Run(format, func(t *testing.T) {
			render := func(first byte, second sequenceCell, third sequenceCell) [][]mixing.StereoFrame {
				rows := []sequenceCell{{inst: first}, second, third, {}}
				return renderSequence(t, trackerSequence(format, rows), 18)
			}

			special := byte('S' - '@')
			if format == "xm" {
				special = 0xe
			}

			blank := sequenceCell{}
			first := render(1, blank, blank)
			second := render(2, blank, blank)
			if first[0][0][0] <= 0 || second[0][0][0] >= 0 {
				t.Fatal("sample controls are not distinguishable")
			}

			for _, delay := range []byte{0, 1, 2, 6, 7} {
				for _, initial := range []byte{0, 1} {
					got := render(initial, sequenceCell{inst: 2, command: special, param: 0xd0 | delay}, blank)
					for tick := 6; tick < 18; tick++ {
						want := first[tick]
						if initial == 0 {
							want = make([]mixing.StereoFrame, len(want))
						}

						onset := 6 + int(delay)
						if format == "it" && delay == 0 {
							onset++
						}

						if delay < 6 && !(format == "s3m" && delay == 0) && tick >= onset {
							want = second[tick-onset]
						}

						if !slices.Equal(got[tick], want) {
							t.Fatalf("initial %d delay %d tick %d: first frame %v want %v",
								initial,
								delay,
								tick,
								got[tick][0],
								want[0])
						}
					}
				}
			}

			if format == "s3m" || format == "it" {
				return
			}

			for _, cut := range []byte{0, 2} {
				got := render(1, sequenceCell{inst: 2, command: special, param: 0xc0 | cut}, sequenceCell{volume: 64})
				for tick := 6; tick < 18; tick++ {
					want := second[tick-6]
					if tick >= 6+int(cut) && tick < 12 {
						want = make([]mixing.StereoFrame, len(want))
					}

					if !slices.Equal(got[tick], want) {
						t.Fatalf("cut %d tick %d: first frame %v want %v",
							cut,
							tick,
							got[tick][0],
							want[0])
					}
				}
			}
		})
	}
}

func checkOscillatorRecall[Param ~uint8](t *testing.T, slide func(Param) (Param, Param), effects ...func(Param) (Param, Param)) {
	t.Helper()
	for idx, effect := range effects {
		for step, param := range []Param{0x47, 0x03, 0x50, 0} {
			speed, depth := effect(param)
			if got, want := speed<<4|depth, []Param{0x47, 0x43, 0x53, 0x53}[step]; got != want {
				t.Fatalf("oscillator %d input %02X: got %02X want %02X",
					idx,
					param,
					got,
					want)
			}
		}
	}

	slide(0x47)
	slide(0x03)
	if high, low := slide(0); high != 0 || low != 3 {
		t.Fatalf("slide recalled %X%X, want 03",
			high,
			low)
	}
}

func TestTrackerOscillatorRecall(t *testing.T) {
	var it itChannel.Memory
	checkOscillatorRecall(t, it.VolumeSlide, it.Vibrato, it.Tremolo, it.Panbrello)
	var xm xmChannel.Memory
	checkOscillatorRecall(t, xm.VolumeSlide, xm.Vibrato, xm.Tremolo)
}

func checkArpeggio[Pitch comparable](t *testing.T, data song.Data, root note.Normal, carry bool) {
	t.Helper()
	player, err := machine.NewMachine(data, settings.UserSettings{})
	if err != nil {
		t.Fatal(err)
	}

	channel := player.(interface {
		ConvertToPeriod(note.Note) Pitch
		GetChannelPeriod(index.Channel) (Pitch, error)
	})
	for tick, offset := range []note.Normal{0, 3, 7, 0, 3, 5, 8, 12, 5, 8, 5} {
		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		if tick == 10 && carry {
			offset = 8
		}

		want := channel.ConvertToPeriod(root + offset)
		if got, err := channel.GetChannelPeriod(0); err != nil || got != want {
			t.Fatalf("tick %d: period %v, want %v, error %v",
				tick,
				got,
				want,
				err)
		}
	}
}

func TestITArpeggioDelay(t *testing.T) {
	data := (itWorkload{channels: 3, speed: 5, noteRows: 64}).song()
	row := data.Patterns[0][0].(itLayout.Row[period.Linear])
	row[0].What |= itfile.ChannelDataFlagCommand
	row[0].Effect, row[0].EffectParameter = 10, 0x37
	row[1] = itChannel.Data[period.Linear]{What: itfile.ChannelDataFlagCommand, Effect: 19, EffectParameter: 0x62}
	row[2] = itChannel.Data[period.Linear]{What: itfile.ChannelDataFlagCommand, Effect: 19, EffectParameter: 0xe1}
	player, err := machine.NewMachine(data, settings.UserSettings{})
	if err != nil {
		t.Fatal(err)
	}

	channel := player.(interface {
		GetChannelPeriod(index.Channel) (period.Linear, error)
	})
	var root period.Linear
	for tick, shift := range []int{0, 3, 7, 0, 3, 7, 0, 0, 3, 7, 0, 3, 7, 0} {
		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		got, err := channel.GetChannelPeriod(0)
		if tick == 0 {
			root = got
		}

		if err != nil || int(got.Finetune-root.Finetune) != shift*64 {
			t.Fatalf("tick %d: %v want +%d from %v",
				tick,
				got,
				shift,
				root)
		}
	}
}

func TestXMArpeggioClock(t *testing.T) {
	for _, test := range []struct {
		speed        int
		conventional bool
		offsets      []int
	}{
		{5, false, []int{0, 3, 0, 7, 3}},
		{6, false, []int{0, 7, 3, 0, 7, 3}},
		{17, false, []int{0, 0, 0, 7, 3, 0, 7, 3, 0, 7, 3, 0, 7, 3, 0, 7, 3}},
		{20, false, []int{0, 7, 7, 7, 0, 0, 7, 3, 0, 7, 3, 0, 7, 3, 0, 7, 3, 0, 7, 3}},
		{6, true, []int{0, 3, 7, 0, 3, 7}},
	} {
		data := xmSequence([]sequenceCell{{inst: 1}, {}, {}})
		data.InitialTempo = test.speed
		data.ChannelSettings[0].Memory.Shared = &xmChannel.SharedMemory{ConventionalArpeggio: test.conventional}
		row := data.Patterns[0][0].(xmLayout.Row[period.Linear])
		row[0].What |= 0x18
		row[0].EffectParameter = 0x37
		data.Patterns[0][0] = append(row, xmChannel.Data[period.Linear]{What: 0x18, Effect: 14, EffectParameter: 0xe1})
		data.ChannelSettings = append(data.ChannelSettings, data.ChannelSettings[0])
		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		channel := player.(interface {
			GetChannelPeriod(index.Channel) (period.Linear, error)
		})
		var root period.Linear
		for tick := range test.speed * 2 {
			if err := player.Advance(); err != nil {
				t.Fatal(err)
			}

			got, err := channel.GetChannelPeriod(0)
			if tick == 0 {
				root = got
			}

			want := test.offsets[tick%test.speed]
			if tick == test.speed && test.speed != 6 {
				want = 7
			}

			if err != nil || root.IsInvalid() || int(got.Finetune)-int(root.Finetune) != want*64 {
				t.Fatalf("speed %d conventional %t tick %d: %v from %v want +%d (%v)",
					test.speed,
					test.conventional,
					tick,
					got,
					root,
					want,
					err)
			}
		}
	}
}

func TestTrackerArpeggio(t *testing.T) {
	rows := []sequenceCell{{inst: 1, command: 'J' - '@', param: 0x37}, {command: 'J' - '@', param: 0x37}, {}, {}}
	for _, command := range []byte{0, 'E' - '@', 'F' - '@'} {
		rows[2] = sequenceCell{command: command, param: 1}
		data := s3mSequence(rows, false)
		data.InitialTempo = 5
		second := &data.Patterns[0][1].(s3mLayout.Row)[0]
		second.What |= s3mfile.PatternFlagNote
		second.Note = 0x45
		root := data.Patterns[0][0].(s3mLayout.Row)[0].GetNote().(note.Normal)
		checkArpeggio[period.Amiga](t, data, root, command != 0)
	}

	rows[2] = sequenceCell{}
	it := trackerSequence("it", rows).(*itLayout.Song[period.Linear])
	it.InitialTempo = 5
	second := &it.Patterns[0][1].(itLayout.Row[period.Linear])[0]
	second.What |= itfile.ChannelDataFlagNote
	second.Note = 65
	root := it.Patterns[0][0].(itLayout.Row[period.Linear])[0].GetNote().(note.Normal)
	checkArpeggio[period.Linear](t, it, root, false)
	payload := it.Instruments[0].Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning])
	payload.PitchPan.Enabled, payload.PitchPan.Center, payload.PitchPan.Separation = true, note.Semitone(root), 12
	it.ChannelSettings[0].InitialPanning = 128
	got := renderSequence(t, it, 11)
	second.What |= itfile.ChannelDataFlagInstrument
	second.Instrument = 1
	want := renderSequence(t, it, 11)
	if got[5][0][1] <= got[5][0][0] || !slices.Equal(got[5], want[5]) {
		t.Fatalf("note-only pitch pan %v, explicit %v",
			got[5][0],
			want[5][0])
	}
}

func checkOrders(t *testing.T, data song.Data, user settings.UserSettings, positions ...machine.Position) {
	t.Helper()
	player, err := machine.NewMachine(data, user)
	if err != nil {
		if len(positions) == 0 && errors.Is(err, song.ErrStopSong) {
			return
		}

		t.Fatal(err)
	}

	for tick, want := range positions {
		if err := player.Advance(); err != nil {
			t.Fatalf("tick %d: %v, want %+v",
				tick,
				err,
				want)
		}

		if got := player.(interface{ GetPosition() machine.Position }).GetPosition(); got != want {
			t.Fatalf("tick %d: got %+v want %+v",
				tick,
				got,
				want)
		}
	}

	if err := player.Advance(); !errors.Is(err, song.ErrStopSong) {
		t.Fatalf("after %d ticks got %v, want stop",
			len(positions),
			err)
	}
}

func TestXMExtendedZeroSpeed(t *testing.T) {
	for _, inst := range []byte{0, 1} {
		data := xmSequence([]sequenceCell{
			{inst: inst},
			{command: 15},
			{command: 15, param: 2},
			{},
		})
		data.InitialTempo = 2
		var user settings.UserSettings
		user.Reset()
		user.PlayUntil.Row.Set(3)
		player, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		position := player.(interface{ GetPosition() machine.Position })
		out := pullOutput(44100)
		for row, length := range []int{2, 65536, 2} {
			for tick := range length {
				if tick < 12 || tick == length-1 {
					if err := player.Tick(out); err != nil {
						t.Fatal(err)
					}

					audible := slices.ContainsFunc(out.Stereo.Frames, func(frame mixing.StereoFrame) bool { return frame[0] != 0 || frame[1] != 0 })
					if audible != (inst != 0) {
						t.Fatalf("instrument %d row %d tick %d: audible %t",
							inst,
							row,
							tick,
							audible)
					}
				} else if err := player.Advance(); err != nil {
					t.Fatal(err)
				}

				if pos := position.GetPosition(); pos.Row != index.Row(row) || pos.Tick != tick {
					t.Fatalf("instrument %d: got %+v, want row %d tick %d",
						inst,
						pos,
						row,
						tick)
				}
			}
		}

		if err := player.Tick(out); !errors.Is(err, song.ErrStopSong) {
			t.Fatalf("PlayUntil after F02: %v", err)
		}

		user.PlayUntil.Row.Set(1)
		checkOrders(t, data, user, machine.Position{}, machine.Position{Tick: 1})
		user.PlayUntil.Row.Set(2)
		user.Quirks.Profile.Set(string(quirks.ProfileST321))
		checkOrders(t, data, user, machine.Position{}, machine.Position{Tick: 1}, machine.Position{Row: 1}, machine.Position{Row: 1, Tick: 1})
	}
}

func timingXM(t *testing.T) []byte {
	var module bytes.Buffer
	header := xmfile.ModuleHeader{VersionNumber: 0x104, HeaderSize: 276, SongLength: 1, NumChannels: 1, NumPatterns: 1, NumInstruments: 1, DefaultSpeed: 2, DefaultTempo: 125, Reserved1A: 26}
	copy(header.IDText[:], "Extended Module: ")
	copy(header.TrackerName[:], "OpenMPT 1.32.00.11")
	packed := []byte{0x83, 49, 1, 0x83, 49, 1, 0x9b, 49, 1, 15, 150, 0x83, 49, 1}
	pattern := xmfile.PatternHeader{PatternHeaderLength: 9, NumRows: 4, PackedPatternDataSize: uint16(len(packed))}
	var inst [263]byte
	binary.LittleEndian.PutUint32(inst[:], 263)
	inst[27], inst[29] = 1, 40
	var sample [40]byte
	sample[0], sample[12], sample[15] = 8, 64, 128
	for _, part := range []any{header, pattern, packed, inst, sample, [8]byte{64}} {
		if err := binary.Write(&module, binary.LittleEndian, part); err != nil {
			t.Fatal(err)
		}
	}

	return module.Bytes()
}

func timingIT(t *testing.T, command byte) []byte {
	var module bytes.Buffer
	header := itfile.ModuleHeader{OrderCount: 1, SampleCount: 1, PatternCount: 1, TrackerVersion: 0x214, TrackerCompatVersion: 0x214, Flags: 9, InitialSpeed: 2, InitialTempo: 125, GlobalVolume: 128, MixingVolume: 128, PanningSeparation: 128}
	copy(header.IMPM[:], "IMPM")
	header.ChannelPan[0], header.ChannelVol[0] = 32, 64
	packed := []byte{0x81, 3, 60, 1, 0, 1, 60, 1, 0, 0x81, 11, 60, 1, 20, command, 0, 0x81, 3, 60, 1, 0}
	var sample [80]byte
	copy(sample[:], "IMPS")
	sample[17], sample[18], sample[19], sample[46], sample[48] = 64, 1, 64, 1, 8
	binary.LittleEndian.PutUint32(sample[60:], 8363)
	sampleOffset := uint32(binary.Size(header) + 1 + 8)
	patternOffset := sampleOffset + uint32(len(sample))
	binary.LittleEndian.PutUint32(sample[72:], patternOffset+8+uint32(len(packed)))
	for _, part := range []any{header, byte(0), sampleOffset, patternOffset, sample, uint16(len(packed)), uint16(4), uint32(0), packed, [8]byte{64, 64, 64, 64, 64, 64, 64, 64}} {
		if err := binary.Write(&module, binary.LittleEndian, part); err != nil {
			t.Fatal(err)
		}
	}

	return module.Bytes()
}

func TestExtendedTempoOverrides(t *testing.T) {
	for _, test := range []struct {
		initial byte
		slide   byte
		extra   string
		frames  int
	}{
		{255, 0x11, "", 78},
		{125, 0x11, "STPM..TD\x02\x00\x90\x01", 49},
		{250, 0x1f, "STPM..MT\x01\x00\x02", 226},
		{250, 0x1f, "STPM..MT\x01\x00\x01", 30},
	} {
		module := timingIT(t, test.slide)
		module[51] = test.initial
		data, _, err := format.LoadFromReader("it", bytes.NewReader(append(module, test.extra...)))
		if err != nil {
			t.Fatal(err)
		}

		if got := len(renderSequence(t, data, 6)[5]); got != test.frames {
			t.Errorf("T%02X at %d BPM: got %d frames, want %d",
				test.slide,
				data.GetInitialBPM(),
				got,
				test.frames)
		}
	}

	data, err := xmLoad.XM(bytes.NewReader(append(timingXM(t), "STPM..MT\x01\x00\x02"...)), nil)
	if err != nil {
		t.Fatal(err)
	}

	user := settings.UserSettings{Player: settings.PlayerFT209}
	if got := len(renderSequenceWithSettings(t, data, 1, user)[0]); got != 160 {
		t.Errorf("FT2.09: got %d frames, want 160", got)
	}
}

func TestExtendedTempoChanges(t *testing.T) {
	timing := song.Timing{Mode: song.TempoModern, RowsPerBeat: 4}
	var clock song.TickClock
	var frames int
	for row := range 128 {
		bpm := 127
		if row == 1 {
			bpm = 120
		}

		for range 7 {
			frames += timing.TickFrames(48000, bpm, 7, row, &clock)
		}
	}

	if frames != 726000 {
		t.Fatalf("got %d frames after tempo changes, want 726000", frames)
	}
}

func TestExtendedTempoIntegralBeat(t *testing.T) {
	const modern = "STPM..MT\x01\x00\x02.BPR\x02\x00"
	const uneven = "SWNG\x0e\x00\x03\x00\x00\x00\x00\x01\x00\x00\x00\x01\x00\x00\x00\x03"
	for rows, extra := range map[int]string{4: "\x04\x00", 3: "\x03\x00" + uneven} {
		data, err := xmLoad.XM(bytes.NewReader(append(timingXM(t), modern+extra...)), nil)
		if err != nil {
			t.Fatal(err)
		}

		timing := data.(interface{ GetTiming() song.Timing }).GetTiming()
		var clock song.TickClock
		for beat := range 100 {
			var frames int
			for tick := range rows * 7 {
				frames += timing.TickFrames(48000, 120, 7, tick/7, &clock)
			}

			if frames != 24000 {
				t.Fatalf("%d rows: beat %d got %d frames, want 24000",
					rows,
					beat,
					frames)
			}
		}
	}
}

func TestExtendedTempo(t *testing.T) {
	const modern = "STPM..MT\x01\x00\x02.BPR\x02\x00\x02\x00DTFR\x02\x00\x88\x13"
	const swing = "SWNG\x0a\x00\x02\x00\x00\x00\x40\x01\x00\x00\xc0\x00"
	const neutral = "SWNG\x0a\x00\x02\x00\x00\x00\x00\x01\x00\x00\x00\x01"
	for kind, module := range map[string][]byte{"it": timingIT(t, 150), "xm": timingXM(t)} {
		t.Run(kind, func(t *testing.T) {
			load := func(extra string) song.Data {
				t.Helper()
				data, _, err := format.LoadFromReader(kind, bytes.NewReader(append(module, extra...)))
				if err != nil {
					t.Fatal(err)
				}

				return data
			}

			for extra, want := range map[string]int{
				"": 160, "STPM" + swing: 160, "STPM..MT\x01\x00\x01": 64,
				"STPMDTFR\x02\x00\x88\x13": 159, modern: 956, modern + neutral: 956,
				modern + "SWNG\x02\x00\xff\xff": 956, "STPM..TD\x02\x00\x90\x01": 50,
			} {
				if got := len(renderSequence(t, load(extra), 1)[0]); got != want {
					t.Errorf("%q: got %d frames, want %d",
						extra,
						got,
						want)
				}
			}

			data := load(modern + swing)
			for _, rate := range []int{44100, 48000} {
				firstBeat := float64(rate) * 60 / 125.5
				secondBeat := float64(rate) * 60 / 150
				total := int(firstBeat + secondBeat)
				render := func(size int) []mixing.StereoFrame {
					t.Helper()
					var user settings.UserSettings
					user.Reset()
					player, err := machine.NewMachine(data, user)
					if err != nil {
						t.Fatal(err)
					}

					out := pullRenderer(t, player, rate)
					frames := make([]mixing.StereoFrame, total)
					for start := 0; start < total; start += size {
						block := frames[start:min(start+size, total)]
						if count, err := out.Render(block); err != nil || count != len(block) {
							t.Fatal(start, count, err)
						}
					}

					return frames
				}

				frames := render(total)
				if !slices.Equal(frames, render(257)) {
					t.Fatalf("%d Hz: split render changed PCM", rate)
				}

				for row, offset := range []int{0, int(firstBeat * 5 / 8), int(firstBeat), int(firstBeat + secondBeat*5/8)} {
					if offset > 0 && fmEnergy(frames[offset-32:offset]) != 0 || fmEnergy(frames[offset:offset+1]) == 0 {
						t.Errorf("%d Hz: row %d missing click at frame %d",
							rate,
							row,
							offset)
					}
				}
			}
		})
	}
}

func TestXMPluginOnlyInstrument(t *testing.T) {
	var module bytes.Buffer
	header := xmfile.ModuleHeader{VersionNumber: 0x104, HeaderSize: 276, SongLength: 1, NumChannels: 1, NumPatterns: 1, NumInstruments: 2, DefaultSpeed: 1, DefaultTempo: 125, Reserved1A: 26, Flags: 1}
	copy(header.IDText[:], "Extended Module: ")
	pattern := xmfile.PatternHeader{PatternHeaderLength: 9, NumRows: 1, PackedPatternDataSize: 3}
	var empty [29]byte
	empty[0] = byte(len(empty))
	for _, part := range []any{header, pattern, []byte{0x83, 49, 1}, empty, empty} {
		if err := binary.Write(&module, binary.LittleEndian, part); err != nil {
			t.Fatal(err)
		}
	}

	module.WriteString("XTPM.PiM\x01\x00\x05\x00STPM")
	data, err := xmLoad.XM(&module, nil)
	if err != nil {
		t.Fatal(err)
	}

	loaded := data.(*xmLayout.Song[period.Linear])
	first := loaded.Instruments[0]
	if first == nil || first.Static.PluginSlot != 5 || first.InstrumentNumber() != 1 || loaded.Instruments[1] != nil {
		t.Fatal("expected only instrument 1 to own slot 5")
	}

	if _, ok := first.Inst.(instrument.Plugin); !ok || fmEnergy(renderSequence(t, data, 1)[0]) != 0 {
		t.Fatal("missing plugin-only slot must not start a PCM voice")
	}
}

func TestXMPluginSlots(t *testing.T) {
	var module, slots bytes.Buffer
	write := func(out *bytes.Buffer, parts ...any) {
		t.Helper()
		for _, part := range parts {
			if err := binary.Write(out, binary.LittleEndian, part); err != nil {
				t.Fatal(err)
			}
		}
	}

	header := xmfile.ModuleHeader{VersionNumber: 0x104, HeaderSize: 276, SongLength: 1, NumChannels: 2, NumPatterns: 1, NumInstruments: 2, DefaultSpeed: 1, DefaultTempo: 125, Reserved1A: 26, Flags: 1}
	copy(header.IDText[:], "Extended Module: ")
	copy(header.TrackerName[:], "OpenMPT 1.32.00.11")
	packed := append([]byte{0x83, 49, 1, 0x83, 49, 2}, bytes.Repeat([]byte{0x80}, 14)...)
	write(&module, header, xmfile.PatternHeader{PatternHeaderLength: 9, NumRows: 8, PackedPatternDataSize: uint16(len(packed))}, packed)
	for _, pan := range []byte{0, 255} {
		var inst [263]byte
		binary.LittleEndian.PutUint32(inst[:], 263)
		inst[27], inst[29] = 1, 40
		var sample [40]byte
		sample[0], sample[12], sample[15] = 64, 64, pan
		write(&module, inst, sample, [64]byte{64, 0, 0, 0, 192})
	}

	write(&slots, []byte("CHFX"), uint32(12), [3]uint32{2, 0, 5})
	for index, tag := range []string{"FX01", "FX04"} {
		var route [120]byte
		if index == 0 {
			route[4] = 0x84
		}

		delay := []float32{39.05 / 1999, 59.05 / 1999}[index]
		write(&slots, []byte(tag), uint32(168), []byte("OMXD"), uint32(0xef3e932c), route, uint32(24), [6]float32{0, 1, 0.5, delay, delay, 1}, uint32(8), []byte("PROG"), int32(3))
	}

	var it bytes.Buffer
	head := itfile.ModuleHeader{TrackerVersion: 0x214, TrackerCompatVersion: 0x214}
	copy(head.IMPM[:], "IMPM")
	write(&it, head, slots.Bytes())
	control, _, err := format.LoadFromReader("it", bytes.NewReader(it.Bytes()))
	if err != nil {
		t.Fatal(err)
	}

	type provider interface {
		GetFilterPlugins() (map[int]filter.Info, []uint32)
	}

	load := func(extra []byte) *xmLayout.Song[period.Linear] {
		t.Helper()
		data, err := xmLoad.XM(io.MultiReader(bytes.NewReader(module.Bytes()), bytes.NewReader(extra)), nil)
		if err != nil {
			t.Fatal(err)
		}

		return data.(*xmLayout.Song[period.Linear])
	}

	const metadata = "text\x04\x00\x00\x00STPM"
	const properties = "XTPM.PiM\x01\x00\x02\x00...R\x01\x00\x04\x00STPMRSMP\x01\x00\x03...C\x02\x00\x09\x00"
	extra := append([]byte(metadata), slots.Bytes()...)
	data := load(append(extra, properties...))
	routes, ok := any(data).(provider)
	if !ok {
		t.Fatal("XM did not expose its plugin slots")
	}

	plugins, channels := routes.GetFilterPlugins()
	if data.GetNumChannels() != 2 || !slices.Equal(channels, []uint32{2, 0}) || len(plugins) != 2 || plugins[1].Slot.Output != 0x84 || plugins[4].Saved == nil || plugins[4].Saved.Program != 3 {
		t.Fatal(data.GetNumChannels(), channels, plugins)
	}

	if data.Instruments[0].Static.PluginSlot != 2 || data.Instruments[0].Static.Resampler.Mode() != sampling.SINC8 || data.Resampler.Mode() != sampling.SINC8LP {
		t.Fatal("lost following instrument or song properties")
	}

	plain := load(nil)
	dry := renderSequence(t, plain, 7)
	wet := renderSequence(t, data, 7)
	if fmEnergy(wet[0]) == 0 || fmEnergy(dry[5]) != 0 {
		t.Fatal("expected immediate dry channel", wet[0][0], dry[0][0], dry[5][0])
	}

	if fmEnergy(wet[5]) == 0 || fmEnergy(wet[2]) != 0 || fmEnergy(wet[3]) != 0 {
		t.Fatal("expected 100 ms two-slot return", wet[0][0], wet[2][0], wet[3][0], wet[5][0], plugins)
	}

	itPlugins, itRoutes := control.(provider).GetFilterPlugins()
	if !slices.Equal(channels, itRoutes[:2]) || len(itPlugins) != len(plugins) {
		t.Fatal(itRoutes, itPlugins)
	}

	for number, info := range itPlugins {
		plugins[number] = info
	}

	for tick, frames := range renderSequence(t, data, 7) {
		if !slices.Equal(wet[tick], frames) {
			t.Fatalf("XM and IT slot chains differ at tick %d", tick)
		}
	}

	missing := bytes.ReplaceAll(extra, []byte("OMXD"), []byte("????"))
	for tick, frames := range renderSequence(t, load(missing), 7) {
		if !slices.Equal(dry[tick], frames) {
			t.Fatalf("unavailable slot changed dry tick %d", tick)
		}
	}
}

func TestXMResamplingOverrides(t *testing.T) {
	var module bytes.Buffer
	header := xmfile.ModuleHeader{VersionNumber: 0x104, HeaderSize: 276, SongLength: 1, NumChannels: 1, NumPatterns: 1, NumInstruments: 4, DefaultSpeed: 1, DefaultTempo: 125, Reserved1A: 26}
	copy(header.IDText[:], "Extended Module: ")
	copy(header.TrackerName[:], "OpenMPT 1.32.00.11")
	packed := []byte{0x83, 49, 1, 0x83, 49, 2, 0x83, 49, 3, 0x83, 49, 4, 0x83, 50, 1, 0x80}
	pattern := xmfile.PatternHeader{PatternHeaderLength: 9, NumRows: 6, PackedPatternDataSize: uint16(len(packed))}
	for _, part := range []any{header, pattern, packed} {
		if err := binary.Write(&module, binary.LittleEndian, part); err != nil {
			t.Fatal(err)
		}
	}

	for index := range 4 {
		var inst [263]byte
		binary.LittleEndian.PutUint32(inst[:], 263)
		inst[27], inst[29] = 1, 40
		if index == 0 {
			inst[27], inst[33+49] = 2, 1
		}

		module.Write(inst[:])
		for range inst[27] {
			var sample [40]byte
			binary.LittleEndian.PutUint32(sample[:], 256)
			sample[12], sample[15] = 64, 128
			module.Write(sample[:])
		}

		module.Write(bytes.Repeat([]byte{64, 128, 64, 0}, 64*int(inst[27])))
	}

	module.WriteString("text\x04\x00\x00\x00XTPMFX00\x04\x00\x00\x00STPM")
	render := func(extra string, global sampling.Mode) [][]mixing.StereoFrame {
		data, err := xmLoad.XM(io.MultiReader(bytes.NewReader(module.Bytes()), strings.NewReader(extra)), nil)
		if err != nil {
			t.Fatal(err)
		}

		return renderSequenceWithSettings(t, data, 5, settings.UserSettings{Resampler: sampling.NewResampler(global)})
	}

	const instruments = "XTPM...R\x02\x00\x00\x00\x04\x00\x05\x00\x00\x01"
	attack := render("XTPM..RV\x02\x00\x65\x00\x00\x00\x00\x00\x00\x00", sampling.Linear)
	got := render(instruments+"STPMRSMP\x04\x00\x03\x00\x00\x00", sampling.Linear)
	plain := render("", sampling.Linear)
	if slices.Equal(attack[0], plain[0]) || slices.Equal(attack[4], plain[4]) || !slices.Equal(attack[2], plain[2]) {
		t.Fatal("XM instrument attack must affect both mapped samples and leave other instruments unchanged")
	}

	for tick, mode := range []sampling.Mode{sampling.Nearest, sampling.SINC8, sampling.SINC8LP, sampling.SINC8LP, sampling.Nearest} {
		want := render("", mode)[tick]
		if slices.Equal(want, plain[tick]) || !slices.Equal(got[tick], want) {
			t.Fatalf("XM row %d did not select mode %d",
				tick,
				mode)
		}
	}

	for _, invalid := range []string{"", "STPMRSMP\x04\x00\x05\x00\x00\x00", "STPMRSMP\x04\x00\x04\x00\x01\x00"} {
		fallback := render(instruments+invalid, sampling.Linear)
		if !slices.Equal(fallback[2], plain[2]) || !slices.Equal(fallback[3], plain[3]) {
			t.Fatal("missing, inherited or invalid song setting overrode the global mode")
		}
	}
}

func TestXMExtendedLimits(t *testing.T) {
	for _, test := range []struct{ channels, patterns, instruments uint16 }{
		{33, 1, 1},
		{1, 1, 129},
		{1, 256, 1},
		{1, 257, 1},
		{192, 4001, 256},
		{193, 1, 1},
	} {
		header := xmfile.ModuleHeader{VersionNumber: 0x104, HeaderSize: 276, SongLength: 1, NumChannels: test.channels, NumPatterns: test.patterns, NumInstruments: test.instruments, DefaultSpeed: 6, DefaultTempo: 125, Reserved1A: 26}
		copy(header.IDText[:], "Extended Module: ")
		var raw bytes.Buffer
		if err := binary.Write(&raw, binary.LittleEndian, header); err != nil {
			t.Fatal(err)
		}

		last := byte(min(test.instruments, 255))
		for idx := range test.patterns {
			var packed []byte
			if idx == 0 || idx == 256 || idx == 4000 {
				packed = bytes.Repeat([]byte{0x80}, int(test.channels)-1)
				note := byte(49)
				if idx != 0 {
					note = 61
				}

				packed = append(packed, 0x83, note, last)
			}

			if err := binary.Write(&raw, binary.LittleEndian, xmfile.PatternHeader{PatternHeaderLength: 9, NumRows: 1, PackedPatternDataSize: uint16(len(packed))}); err != nil {
				t.Fatal(err)
			}

			raw.Write(packed)
		}

		for idx := range test.instruments {
			if idx+1 != uint16(last) {
				raw.Write(append([]byte{29}, make([]byte, 28)...))
				continue
			}

			inst := make([]byte, 263+40+128)
			binary.LittleEndian.PutUint32(inst, 263)
			inst[27], inst[29] = 1, 40
			inst[263], inst[275], inst[278], inst[303] = 128, 64, 128, 80
			raw.Write(inst)
		}

		loaded, err := xmLoad.XM(&raw, nil)
		if test.channels > 192 {
			if err == nil {
				t.Fatal("accepted 193 channels")
			}

			continue
		}

		if err != nil {
			t.Fatalf("%+v: %v",
				test,
				err)
		}

		data := loaded.(*xmLayout.Song[period.Amiga])
		if len(data.Patterns) != min(int(test.patterns), 4000) || len(data.Instruments) != int(last) || len(data.ChannelSettings) != int(test.channels) || data.OrderList[0] != 0 {
			t.Fatalf("%+v: incorrect dimensions or order",
				test)
		}

		if data.Patterns[0][0].(xmLayout.Row[period.Amiga])[test.channels-1].Note != 49 || fmEnergy(renderSequence(t, data, 1)[0]) == 0 {
			t.Fatalf("%+v: pattern zero overwritten or final instrument inaudible",
				test)
		}
	}
}

func TestHeaderRestartOrders(t *testing.T) {
	first, second, third := machine.Position{}, machine.Position{Order: 1}, machine.Position{Order: 2}
	for _, restart := range []byte{1, 3, 0x78, 0x7f} {
		var raw bytes.Buffer
		header := xmfile.ModuleHeader{VersionNumber: 0x104, HeaderSize: 276, SongLength: 3, RestartPosition: uint16(restart), NumChannels: 1, NumPatterns: 1, DefaultSpeed: 1, DefaultTempo: 125, Reserved1A: 26}
		copy(header.IDText[:], "Extended Module: ")
		if err := binary.Write(&raw, binary.LittleEndian, header); err != nil {
			t.Fatal(err)
		}

		raw.Write([]byte{9, 0, 0, 0, 0, 1, 0, 0, 0})
		xm, err := xmLoad.XM(&raw, nil)
		if err != nil {
			t.Fatal(err)
		}

		raw.Reset()
		modHeader := modfile.ModuleHeader{SongLen: 3, RestartPos: restart, Sig: [4]byte{'M', '.', 'K', '.'}}
		if err := binary.Write(&raw, binary.LittleEndian, modHeader); err != nil {
			t.Fatal(err)
		}

		raw.Write(make([]byte, 1024))
		mod, err := s3mLoad.MOD(&raw, nil)
		if err != nil {
			t.Fatal(err)
		}

		converted := mod.(*s3mLayout.Song)
		converted.InitialTempo = 1
		converted.Patterns[0] = converted.Patterns[0][:1]
		for _, data := range []song.Data{xm, mod} {
			var user settings.UserSettings
			user.Reset()
			checkOrders(t, data, user, first, second, third)
			user.SongLoopCount = 1
			if restart == 1 {
				checkOrders(t, data, user, first, second, third, second, third)
			} else {
				checkOrders(t, data, user, first, second, third, first, second, third)
			}
		}
	}

	for _, target := range []byte{3, 17, 255} {
		data := xmSequence([]sequenceCell{{}, {command: 11, param: target}})
		data.InitialTempo, data.RestartOrder = 1, 1
		data.OrderList = []index.Pattern{0, 0, 0}
		var user settings.UserSettings
		user.Reset()
		user.SongLoopCount = 1
		checkOrders(t, data, user, first, machine.Position{Row: 1}, second, machine.Position{Order: 1, Row: 1})
	}
}

func TestITSubsongReturn(t *testing.T) {
	var user settings.UserSettings
	user.Reset()
	user.Start.Order.Set(2)
	data := trackerSequence("it", []sequenceCell{{command: 2}, {command: 2}}).(*itLayout.Song[period.Linear])
	data.InitialTempo = 1
	data.OrderList = []index.Pattern{0, index.NextPattern, 1}
	data.Patterns = append(data.Patterns, song.Pattern{itLayout.Row[period.Linear]{{What: itfile.ChannelDataFlagCommand, Effect: 2}}})
	checkOrders(t, data, settings.UserSettings{}, machine.Position{})
	checkOrders(t, data, settings.UserSettings{ITAllSubsongs: true}, machine.Position{}, machine.Position{Order: 2})
	checkOrders(t, data, user, machine.Position{Order: 2})
	user.Start.Order.Set(1)
	checkOrders(t, data, user, machine.Position{Order: 2})

	data.ChannelSettings = append(data.ChannelSettings, data.ChannelSettings[0])
	data.Patterns[1][0] = append(data.Patterns[1][0].(itLayout.Row[period.Linear]), itChannel.Data[period.Linear]{What: itfile.ChannelDataFlagCommand, Effect: 3, EffectParameter: 1})
	checkOrders(t, data, user, machine.Position{Order: 2}, machine.Position{Row: 1})

	data.Patterns = append(data.Patterns, nil)
	data.OrderList = []index.Pattern{0, index.InvalidPattern, 2, 3, index.NextPattern, 1}
	user.Reset()
	user.ITAllSubsongs = true
	checkOrders(t, data, user, machine.Position{}, machine.Position{Order: 5}, machine.Position{Row: 1})
	user.PlayUntil.Order.Set(5)
	checkOrders(t, data, user, machine.Position{})
	user.Reset()
	checkOrders(t, data, user, machine.Position{})
}

func TestSongRepeatBoundaries(t *testing.T) {
	var user settings.UserSettings
	user.Reset()
	first, second := machine.Position{}, machine.Position{Order: 1}
	data := xmSequence([]sequenceCell{{}})
	data.InitialTempo = 1
	for _, orders := range [][]index.Pattern{{0, 0}, {0, 0, index.InvalidPattern, 0}} {
		data.OrderList = orders
		user.SongLoopCount = 0
		checkOrders(t, data, user, first, second)
		user.SongLoopCount = 1
		checkOrders(t, data, user, first, second, first, second)
	}

	data.OrderList = []index.Pattern{0, index.InvalidPattern, 0, 0, index.InvalidPattern}
	user.Start.Order.Set(2)
	checkOrders(t, data, user, machine.Position{Order: 2}, machine.Position{Order: 3}, machine.Position{Order: 2}, machine.Position{Order: 3})
	user.Reset()
	user.SongLoopCount = -1
	data.OrderList = []index.Pattern{index.NextPattern, index.NextPattern}
	checkOrders(t, data, user)
	data.OrderList = []index.Pattern{0, 0, 0}
	user.Start.Order.Set(2)
	user.PlayUntil.Order.Set(1)
	checkOrders(t, data, user, machine.Position{Order: 2}, first)
	user.Reset()
	back := xmSequence([]sequenceCell{{}, {command: 11}})
	back.InitialTempo = 1
	checkOrders(t, back, user, first, machine.Position{Row: 1})
	back.Patterns[0][0] = xmLayout.Row[period.Linear]{{What: 0x18, Effect: 11, EffectParameter: 1}}
	back.Patterns = append(back.Patterns, song.Pattern{xmLayout.Row[period.Linear]{{What: 0x18, Effect: 11}, {What: 0x18, Effect: 13, EffectParameter: 1}}})
	back.OrderList = []index.Pattern{0, 1}
	back.ChannelSettings = append(back.ChannelSettings, back.ChannelSettings[0])
	back.Patterns[0][0] = append(back.Patterns[0][0].(xmLayout.Row[period.Linear]), xmChannel.Data[period.Linear]{})
	back.Patterns[0][1] = append(back.Patterns[0][1].(xmLayout.Row[period.Linear]), xmChannel.Data[period.Linear]{})
	checkOrders(t, back, user, first, second, machine.Position{Row: 1})
}

func checkRows(t *testing.T, data song.Data, expected ...index.Row) {
	t.Helper()
	player, err := machine.NewMachine(data, settings.UserSettings{})
	if err != nil {
		t.Fatal(err)
	}

	for tick, want := range expected {
		if err := player.Advance(); err != nil {
			t.Fatalf("tick %d: %v",
				tick,
				err)
		}

		pos := player.(interface{ GetPosition() machine.Position }).GetPosition()
		if pos.Row != want {
			t.Fatalf("tick %d: %+v, want row %d",
				tick,
				pos,
				want)
		}
	}
}

func TestXMEnvelopePosition(t *testing.T) {
	for _, sustain := range []bool{false, true} {
		data := xmSequence([]sequenceCell{{inst: 1, command: 0x15, param: 8}, {}})
		payload := data.Instruments[0].Inst.(*instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning])
		payload.VolEnv = envelope.Envelope[xmVolume.XmVolume]{Enabled: true, Length: 8, Values: []envelope.Point[xmVolume.XmVolume]{{Length: 8, Y: 64}, {Pos: 8, Y: 32}}}
		payload.PanEnv = envelope.Envelope[xmPan.Panning]{Enabled: true, Length: 8, Values: []envelope.Point[xmPan.Panning]{{Length: 8, Y: 128}, {Pos: 8, Y: 192}}}
		pan := byte(128)
		if sustain {
			payload.VolEnv.Sustain = &loop.Normal{Settings: loop.Settings{Begin: 0, End: 1}}
			pan = 192
		}

		got := renderSequence(t, data, 1)[0]
		want := renderSequence(t, xmSequence([]sequenceCell{{inst: 1, volume: 32, command: 8, param: pan}, {}}), 1)[0]
		if !slices.Equal(got, want) {
			t.Fatalf("L08 sustain %v: got %v want %v",
				sustain,
				got[0],
				want[0])
		}
	}
}

func TestTrackerRelativePan(t *testing.T) {
	for _, format := range []string{"it", "xm"} {
		build := func(pan, value int) song.Data {
			data := trackerSequence(format, []sequenceCell{{inst: 1}, {}})
			switch typed := data.(type) {
			case *itLayout.Song[period.Linear]:
				typed.ChannelSettings[0].InitialPanning = itPan.Panning(pan)
				payload := typed.Instruments[0].Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning])
				payload.PanEnv = envelope.Envelope[itPan.Panning]{Enabled: value >= 0, Values: []envelope.Point[itPan.Panning]{{Y: itPan.Panning(value)}}}
			case *xmLayout.Song[period.Linear]:
				typed.ChannelSettings[0].InitialPanning = xmPan.Panning(pan)
				payload := typed.Instruments[0].Inst.(*instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning])
				payload.PanEnv = envelope.Envelope[xmPan.Panning]{Enabled: value >= 0, Values: []envelope.Point[xmPan.Panning]{{Y: xmPan.Panning(value)}}}
			}

			return data
		}
		for _, test := range [][3]int{
			{16, 128, 16},
			{240, 128, 240},
			{16, 64, 8},
			{16, 192, 24},
			{240, 64, 232},
			{240, 192, 248},
		} {
			got := renderSequence(t, build(test[0], test[1]), 2)
			want := renderSequence(t, build(test[2], -1), 2)
			if got[0][0][0] == got[0][0][1] || !slices.Equal(got[0], want[0]) || !slices.Equal(got[1], want[1]) {
				t.Fatalf("%s pan %d envelope %d: %v, want %d (%v)",
					format,
					test[0],
					test[1],
					got[0][0],
					test[2],
					want[0][0])
			}
		}
	}
}

func TestTrackerTempo(t *testing.T) {
	for _, format := range []string{"it", "s3m", "mod"} {
		t.Run(format, func(t *testing.T) {
			data := trackerSequence(format, []sequenceCell{{command: 1, param: 3}, {command: 1}, {}, {}})
			checkRows(t, data, 0, 0, 0, 1, 1, 1, 2, 2, 2, 3)
			if format == "mod" {
				return
			}

			var rows, reference []sequenceCell
			for _, param := range []byte{40, 0x03, 0, 247, 0x13, 0, 125, 0} {
				rows = append(rows, sequenceCell{command: 'T' - '@', param: param})
			}

			for _, bpm := range []byte{40, 40, 40, 40, 37, 34, 34, 32, 32, 247, 247, 247, 247, 250, 253, 253, 255, 255, 125, 125, 125, 125, 125, 125} {
				reference = append(reference, sequenceCell{command: 'T' - '@', param: bpm})
			}

			makeSong := func(cells []sequenceCell, speed int) song.Data {
				data := trackerSequence(format, append(cells, sequenceCell{}))
				switch typed := data.(type) {
				case *itLayout.Song[period.Linear]:
					typed.InitialTempo = speed
				case *s3mLayout.Song:
					typed.InitialTempo = speed
				}

				return data
			}

			got := renderSequence(t, makeSong(rows, 3), len(reference))
			want := renderSequence(t, makeSong(reference, 1), len(reference))
			for tick := range got {
				if len(got[tick]) != len(want[tick]) {
					t.Fatalf("tick %d: got %d frames, want %d at %d BPM",
						tick,
						len(got[tick]),
						len(want[tick]),
						reference[tick].param)
				}
			}
		})
	}
}

type transitionEvent struct {
	pattern, row, channel int
	command, param        byte
}

func transitionSong(format string, lengths []int, orders []index.Pattern, events ...transitionEvent) song.Data {
	patterns := make([]song.Pattern, len(lengths))
	for idx, length := range lengths {
		patterns[idx] = make(song.Pattern, length)
		for row := range length {
			switch format {
			case "xm":
				patterns[idx][row] = make(xmLayout.Row[period.Linear], 2)
			case "it":
				patterns[idx][row] = make(itLayout.Row[period.Linear], 2)
			default:
				patterns[idx][row] = make(s3mLayout.Row, 2)
			}
		}
	}

	for _, event := range events {
		row := patterns[event.pattern][event.row]
		command, param := event.command-'@', event.param
		if format == "xm" {
			switch event.command {
			case 'B':
				command = 11
			case 'C':
				command = 13
			case 'S':
				command = 14
				if param>>4 == 11 {
					param = 0x60 | param&15
				}
			}
		}

		switch data := row.(type) {
		case xmLayout.Row[period.Linear]:
			data[event.channel] = xmChannel.Data[period.Linear]{What: 0x18, Effect: xmChannel.Command(command), EffectParameter: xmChannel.DataEffect(param)}
		case itLayout.Row[period.Linear]:
			data[event.channel] = itChannel.Data[period.Linear]{What: itfile.ChannelDataFlagCommand, Effect: itChannel.Command(command), EffectParameter: itChannel.DataEffect(param)}
		case s3mLayout.Row:
			data[event.channel] = s3mChannel.Data{What: s3mfile.PatternFlagCommand | s3mfile.PatternFlags(event.channel), Command: command, Info: s3mChannel.DataEffect(param)}
		}
	}

	switch format {
	case "xm":
		data := xmSequence(nil)
		data.InitialTempo, data.Patterns, data.OrderList = 1, patterns, orders
		data.ChannelSettings = append(data.ChannelSettings, data.ChannelSettings[0])
		return data
	case "it":
		data := (itWorkload{channels: 2, speed: 1, noteRows: 64}).song()
		data.Patterns, data.OrderList = patterns, orders
		return data
	default:
		data := s3mSequence(nil, format == "mod")
		data.InitialTempo, data.Patterns, data.OrderList = 1, patterns, orders
		data.NumChannels, data.ChannelOrders = 2, []index.Channel{0, 1}
		data.ChannelSettings = append(data.ChannelSettings, data.ChannelSettings[0])
		return data
	}
}

func TestPatternTransitions(t *testing.T) {
	check := func(data song.Data, tick int, order index.Order, row index.Row) {
		t.Helper()
		var user settings.UserSettings
		user.Reset()
		player, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		for idx := range tick + 1 {
			if err := player.Advance(); err != nil {
				t.Fatalf("tick %d: %v", idx, err)
			}
		}

		got := player.(interface{ GetPosition() machine.Position }).GetPosition()
		if got.Order != order || got.Row != row || got.Tick != 0 {
			t.Fatalf("tick %d: got %+v want %d:%d", tick, got, order, row)
		}
	}

	orders := []index.Pattern{0, 1, 2}
	for _, test := range []struct {
		format            string
		other, param      byte
		loopChannel, tick int
		order             index.Order
		row               index.Row
	}{
		{"it", 'B', 2, 0, 3, 2, 0},
		{"it", 'B', 2, 1, 3, 0, 1},
		{"it", 'C', 3, 0, 3, 0, 1},
		{"it", 'C', 3, 1, 3, 0, 1},
		{"xm", 'C', 3, 0, 3, 1, 3},
		{"xm", 'C', 3, 1, 3, 1, 1},
		{"s3m", 'B', 2, 0, 3, 0, 1},
		{"s3m", 'B', 2, 1, 3, 0, 1},
		{"mod", 'B', 2, 0, 3, 0, 1},
		{"mod", 'B', 2, 1, 3, 0, 1},
		{"xm", 'S', 0xe2, 0, 5, 0, 2},
		{"mod", 'S', 0xe2, 0, 5, 0, 2},
		{"it", 'S', 0xe2, 0, 5, 0, 1},
		{"s3m", 'S', 0xe2, 0, 5, 0, 1},
	} {
		data := transitionSong(test.format, []int{4, 4, 4}, orders, transitionEvent{0, 1, test.loopChannel, 'S', 0xb0}, transitionEvent{0, 2, test.loopChannel, 'S', 0xb1}, transitionEvent{0, 2, 1 - test.loopChannel, test.other, test.param})
		check(data, test.tick, test.order, test.row)
	}

	for _, format := range []string{"xm", "mod"} {
		for jump := range 2 {
			data := transitionSong(format, []int{1, 1, 16}, orders, transitionEvent{0, 0, jump, 'B', 2}, transitionEvent{0, 0, 1 - jump, 'C', 0x12})
			check(data, 1, 2, index.Row(12*(1-jump)))
		}
	}

	check(transitionSong("mod", []int{1, 8, 1}, orders, transitionEvent{0, 0, 0, 'C', 3}, transitionEvent{0, 0, 1, 'S', 0xe2}), 3, 1, 4)
	check(transitionSong("s3m", []int{2, 1, 1}, orders, transitionEvent{0, 0, 0, 'C', 0x64}), 1, 0, 1)
	for _, format := range []string{"it", "xm"} {
		for _, list := range [][]index.Pattern{orders, {0, index.NextPattern, 1, 2}} {
			check(transitionSong(format, []int{1, 2, 1}, list, transitionEvent{0, 0, 0, 'C', 7}), 1, index.Order(len(list)-2), 0)
		}
	}

	marker := transitionSong("xm", []int{3, 3, 3}, orders, transitionEvent{0, 1, 0, 'S', 0xb0})
	check(marker, 3, 1, 1)
	check(marker, 5, 2, 0)
	for _, command := range []byte{'B', 'C'} {
		check(transitionSong("s3m", []int{4, 4, 4}, orders, transitionEvent{0, 1, 0, 'S', 0xb0}, transitionEvent{0, 2, 0, command, 1}, transitionEvent{1, 2, 1, 'S', 0xb1}), map[byte]int{'B': 6, 'C': 5}[command], 1, 0)
	}
}

func TestST3BreakBackIntoSameOrder(t *testing.T) {
	var user settings.UserSettings
	user.Reset()
	data := transitionSong("s3m", []int{4}, []index.Pattern{0, index.InvalidPattern},
		transitionEvent{0, 0, 0, 'C', 3}, transitionEvent{0, 1, 0, 'S', 0xb1},
		transitionEvent{0, 2, 0, 'S', 0xb0}, transitionEvent{0, 3, 0, 'C', 1})
	checkOrders(t, data, user, machine.Position{}, machine.Position{Row: 3}, machine.Position{Row: 1},
		machine.Position{}, machine.Position{Row: 3}, machine.Position{Row: 1}, machine.Position{Row: 2})
}

func TestPatternLoopCountAcrossBreak(t *testing.T) {
	for _, format := range []string{"it", "xm", "mod", "s3m"} {
		var user settings.UserSettings
		user.Reset()
		user.Start.Row.Set(2)
		want := []machine.Position{{Row: 2}, {}, {Order: 1}}
		if format == "s3m" {
			want = append(want, machine.Position{Order: 1})
		}

		for _, change := range []transitionEvent{{0, 0, 0, 'C', 0}, {0, 0, 0, 'B', 1}} {
			t.Run(format+"/"+string(change.command), func(t *testing.T) {
				data := transitionSong(format, []int{3, 2}, []index.Pattern{0, 1},
					transitionEvent{0, 2, 0, 'S', 0xb1}, change, transitionEvent{1, 0, 0, 'S', 0xb1})
				checkOrders(t, data, user, append(want, machine.Position{Order: 1, Row: 1})...)
			})
		}
	}
}

func TestTrackerPatternLoop(t *testing.T) {
	it := (itWorkload{channels: 2, speed: 1, noteRows: 64}).song()
	st3 := s3mSequence(make([]sequenceCell, 7), false)
	st3.InitialTempo, st3.NumChannels = 1, 2
	st3.ChannelSettings = append(st3.ChannelSettings, st3.ChannelSettings[0])
	st3.ChannelOrders = []index.Channel{0, 1}
	for row := range 7 {
		it.Patterns[0][row] = make(itLayout.Row[period.Linear], 2)
		st3.Patterns[0][row] = make(s3mLayout.Row, 2)
	}

	for _, event := range []struct {
		row, ch int
		param   byte
	}{
		{1, 0, 0xb0},
		{2, 1, 0xb1},
		{4, 1, 0xb1},
	} {
		it.Patterns[0][event.row].(itLayout.Row[period.Linear])[event.ch] = itChannel.Data[period.Linear]{What: itfile.ChannelDataFlagCommand, Effect: 'S' - '@', EffectParameter: itChannel.DataEffect(event.param)}
		st3.Patterns[0][event.row].(s3mLayout.Row)[event.ch] = s3mChannel.Data{What: s3mfile.PatternFlagCommand, Command: 'S' - '@', Info: s3mChannel.DataEffect(event.param)}
	}

	checkRows(t, it, 0, 1, 2, 0, 1, 2, 3, 4, 3, 4, 5)
	checkRows(t, st3, 0, 1, 2, 1, 2, 3, 4, 3, 4, 5)
}

func TestTrackerPatternDelay(t *testing.T) {
	for _, test := range []struct {
		format   string
		param    byte
		duration int
	}{
		{"it", 0xe2, 18},
		{"xm", 0xe2, 18},
		{"s3m", 0xe2, 18},
		{"mod", 0xe2, 18},
		{"it", 0x62, 8},
		{"s3m", 0x62, 8},
	} {
		t.Run(test.format, func(t *testing.T) {
			command := byte('S' - '@')
			if test.format == "xm" {
				command = 14
			}

			rows := []sequenceCell{{inst: 1, command: command, param: test.param}, {inst: 2}, {}, {}, {}}
			got := renderSequence(t, trackerSequence(test.format, rows), test.duration+1)
			rows[0], rows[1] = sequenceCell{inst: 1}, sequenceCell{}
			control := renderSequence(t, trackerSequence(test.format, rows), test.duration)
			for tick, want := range control {
				if !slices.Equal(got[tick], want) {
					t.Fatalf("%02X changed note at tick %d",
						test.param,
						tick)
				}
			}

			if got[test.duration][0][0] >= 0 {
				t.Fatalf("%02X did not advance after %d ticks",
					test.param,
					test.duration)
			}
		})
	}

	data := (itWorkload{channels: 3, speed: 6, noteRows: 64}).song()
	row := data.Patterns[0][0].(itLayout.Row[period.Linear])
	for idx, param := range []itChannel.DataEffect{0xe2, 0x62, 0x01} {
		row[idx].What |= itfile.ChannelDataFlagCommand
		row[idx].Effect, row[idx].EffectParameter = 'S'-'@', param
	}

	row[2].Effect = 'D' - '@'
	data.Instruments[2].Static.Volume = 64
	player, err := machine.NewMachine(data, settings.UserSettings{})
	if err != nil {
		t.Fatal(err)
	}

	state := player.(interface {
		GetPosition() machine.Position
		GetChannelVolume(index.Channel) (itVolume.Volume, error)
	})
	for tick := range 25 {
		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		pos := state.GetPosition()
		gain, err := state.GetChannelVolume(2)
		if err != nil || int(pos.Row) != tick/24 || pos.Tick != tick%24 || int(gain) != 64-tick+tick/8 {
			t.Fatalf("combined delays tick %d: position %+v gain %d, %v",
				tick,
				pos,
				gain,
				err)
		}
	}
}

func TestPreviousNoteOffset(t *testing.T) {
	for _, test := range []struct {
		mod, proTracker, st3 bool
		want                 []int
	}{
		{true, true, false, []int{2, 4, 5, 7, 1, 0, 0}},
		{true, false, false, []int{2, 0, 1, 1, 1, 0, 0}},
		{false, false, true, []int{2, 2, 1, 1, 1, 0, 0}},
		{false, false, false, []int{2, 0, 1, 1, 1, 0, 0}},
	} {
		rows := []sequenceCell{{inst: 1, command: 15, param: 2}, {inst: 1}, {inst: 1, command: 15, param: 1}, {inst: 1, command: 15}, {inst: 1, command: 15}, {inst: 1}, {inst: 1}, {}}
		data := s3mSequence(rows, test.mod)
		profile := data.ChannelSettings[0].Memory.Shared
		profile.ProTracker, profile.ST3 = test.proTracker, test.st3
		for _, idx := range []int{1, 2, 3, 6} {
			data.Patterns[0][idx].(s3mLayout.Row)[0].Instrument = 0
		}

		raw := make([]byte, 4096)
		for frame := range raw {
			raw[frame] = byte(4 * (1 + frame/256))
		}

		data.Instruments[0].Inst = &instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning]{Sample: pcm.NewSample(raw, len(raw), 1, pcm.SampleDataFormat8BitSigned)}
		blocks := renderSequence(t, data, 37)
		unit := blocks[30][0][0]
		for row, want := range test.want {
			got := blocks[row*6][0][0]
			if delta := got - unit*volume.Volume(1+want); unit <= 0 || delta < -1e-6 || delta > 1e-6 {
				t.Fatalf("%+v row %d: got %v want %v",
					test,
					row,
					got,
					unit*volume.Volume(1+want))
			}
		}
	}
}

func TestITSampleDirection(t *testing.T) {
	const samplesPerTick = 160
	raw := make([]byte, 4*samplesPerTick)
	for frame := range raw {
		raw[frame] = byte(1 + frame%113)
	}

	makeSong := func(sample []byte, rows []sequenceCell) *itLayout.Song[period.Linear] {
		data := trackerSequence("it", rows).(*itLayout.Song[period.Linear])
		data.InitialTempo = 1
		data.Instruments[0].SampleRate = 8000
		data.Instruments[0].Inst = &instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning]{Sample: pcm.NewSample(sample, len(sample), 1, pcm.SampleDataFormat8BitSigned)}
		return data
	}

	forward := []sequenceCell{{inst: 1}, {}, {}, {}, {}, {}}
	plain := renderSequence(t, makeSong(raw, forward), 6)
	reversed := slices.Clone(raw)
	slices.Reverse(reversed)
	want := renderSequence(t, makeSong(reversed, forward), 6)
	if plain[0][0] == want[0][0] || len(plain[0]) != samplesPerTick {
		t.Fatal("asymmetric sample or tick length", plain[0][0], want[0][0], len(plain[0]))
	}

	backward := slices.Clone(forward)
	backward[0] = sequenceCell{inst: 1, command: 19, param: 0x9f}
	got := renderSequence(t, makeSong(raw, backward), 6)
	for tick := range want {
		if !slices.Equal(got[tick], want[tick]) {
			t.Fatal("reverse onset or boundary", tick, got[tick][0], want[tick][0])
		}
	}

	turn := slices.Clone(forward)
	turn[1] = sequenceCell{command: 19, param: 0x9f}
	turn[2] = sequenceCell{command: 19, param: 0x9e}
	got = renderSequence(t, makeSong(raw, turn), 4)
	for tick, block := range got {
		for frame, actual := range block {
			cursor := tick*samplesPerTick + frame
			if tick == 1 {
				cursor = samplesPerTick - frame
			} else if tick >= 2 {
				cursor -= 2 * samplesPerTick
			}

			if expected := plain[cursor/samplesPerTick][cursor%samplesPerTick]; actual != expected {
				t.Fatal("live direction", tick, frame, actual, expected)
			}
		}
	}
}

func TestITDirectionAttack(t *testing.T) {
	play := func(instrumentOnly, glide bool) []mixing.StereoFrame {
		rows := []sequenceCell{{inst: 1}, {command: 19, param: 0x9f}, {inst: 2, command: 19, param: 0x9f}, {}}
		data := trackerSequence("it", rows).(*itLayout.Song[period.Linear])
		data.InitialTempo = 1
		for _, inst := range data.Instruments[:2] {
			inst.SampleRate = 8000
			inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning]).Loop = nil
		}

		cell := &data.Patterns[0][2].(itLayout.Row[period.Linear])[0]
		if instrumentOnly {
			cell.What &^= itfile.ChannelDataFlagNote
		}
		if glide {
			cell.What &^= itfile.ChannelDataFlagInstrument
			cell.Instrument = 0
			cell.What |= itfile.ChannelDataFlagVolPan
			cell.VolPan = 0xc2
		}

		return renderSequence(t, data, 3)[2]
	}

	if !slices.Equal(play(true, false), play(false, false)) {
		t.Error("instrument-only retrigger did not start at sample end")
	}
	if !slices.Equal(play(false, true), play(true, true)) {
		t.Error("glide moved the live cursor away from zero")
	}
}

func TestITSampleDirectionLoop(t *testing.T) {
	const begin, end, framesPerTick, total = 2, 9, 160, 640
	raw := []byte{9, 13, 20, 47, 84, 31, 99, 54, 16, 34, 58}
	control := make([]byte, total+1)
	cursor := end - 1
	for frame := range total {
		control[frame] = raw[cursor]
		if frame/framesPerTick == 1 {
			cursor++
		} else {
			cursor--
		}

		if cursor < begin {
			cursor = end - 1
		} else if cursor >= end {
			cursor = begin
		}
	}

	render := func(shared bool, blockSize int) []mixing.StereoFrame {
		t.Helper()
		rows := []sequenceCell{{inst: 1}, {}, {}, {}, {}}
		if shared {
			rows[0].command, rows[0].param = 19, 0x9f
			rows[1] = sequenceCell{command: 19, param: 0x9e}
			rows[2] = sequenceCell{command: 19, param: 0x9f}
		}

		data := trackerSequence("it", rows).(*itLayout.Song[period.Linear])
		data.InitialTempo = 1
		data.ChannelSettings = append(data.ChannelSettings, data.ChannelSettings[0])
		data.ChannelSettings[1].OutputChannelNum = 1
		data.ChannelSettings[0].InitialPanning, data.ChannelSettings[1].InitialPanning = 0, 255
		second := itChannel.Data[period.Linear]{What: itfile.ChannelDataFlagNote | itfile.ChannelDataFlagInstrument, Note: 60, Instrument: 1}
		if !shared {
			second.Instrument = 2
		}
		data.Patterns[0][0] = append(data.Patterns[0][0].(itLayout.Row[period.Linear]), second)
		for number, inst := range data.Instruments[:2] {
			inst.SampleRate = 8000
			sample := raw
			var active loop.Loop = &loop.Normal{Settings: loop.Settings{Begin: begin, End: end}}
			if !shared && number == 0 {
				sample, active = control, nil
			}
			inst.Inst = &instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning]{Sample: pcm.NewSample(sample, len(sample), 1, pcm.SampleDataFormat8BitSigned), Loop: active}
		}

		var user settings.UserSettings
		user.Reset()
		player, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		out := pullRenderer(t, player, 8000)
		frames := make([]mixing.StereoFrame, total)
		for start := 0; start < total; start += blockSize {
			block := frames[start:min(start+blockSize, total)]
			if count, err := out.Render(block); err != nil || count != len(block) {
				t.Fatal(start, count, err)
			}
		}

		return frames
	}

	want := render(false, total)
	for _, size := range []int{total, 37} {
		for frame, got := range render(true, size) {
			if got != want[frame] {
				t.Fatal("shared loop direction", size, frame, got, want[frame])
			}
		}
	}
}

func TestExtendedParameterMemory(t *testing.T) {
	for _, format := range []string{"it", "xm"} {
		offset, extra := byte(15), byte(0x1b)
		if format == "xm" {
			offset, extra = 9, 0x26
		}

		rows := []sequenceCell{{inst: 1, command: offset, param: 2}, {inst: 1, command: offset, param: 1}, {command: extra, param: 0x23}, {inst: 1, command: offset}, {}}
		got := renderSequence(t, trackerSequence(format, rows), 19)[18]
		rows[3].param = 1
		want := renderSequence(t, trackerSequence(format, rows), 19)[18]
		if fmEnergy(want) == 0 || !slices.Equal(got, want) {
			t.Error(format, "ordinary zero offset did not recall 01")
		}
	}

	for _, test := range []struct {
		high, low byte
		noSlides  bool
		frames    int
	}{
		{0, 0, false, 625},
		{0, 1, false, 625},
		{1, 0x90, true, 50},
		{1, 0x90, false, 50},
		{0xff, 0xff, false, 20},
	} {
		data := trackerSequence("it", []sequenceCell{{command: 20, param: test.high}, {command: 0x1b, param: test.low}, {command: 20}, {}}).(*itLayout.Song[period.Linear])
		data.ChannelSettings[0].Memory.Shared.NoTempoSlides = test.noSlides
		for tick, block := range renderSequence(t, data, 18) {
			if len(block) != test.frames {
				t.Error(test, tick, len(block))
				break
			}
		}
	}
}

func TestExtendedTempoAndFlow(t *testing.T) {
	for _, format := range []string{"it", "xm"} {
		tempo, high, jump, stop, extra := byte(20), byte(1), byte(2), byte(3), byte(0x1b)
		if format == "xm" {
			tempo, high, jump, stop, extra = 15, 0x21, 11, 13, 0x26
		}

		data := trackerSequence(format, []sequenceCell{{command: tempo, param: high}, {inst: 1, command: extra, param: 0x90}, {inst: 2, command: extra, param: 3}, {}})
		frames := renderSequence(t, data, 18)
		for tick, block := range frames {
			if len(block) != 50 || (fmEnergy(block) > 0) != (tick >= 6) {
				t.Error(format, "400 BPM or note onset", tick, len(block), fmEnergy(block))
				break
			}
		}

		for _, command := range []byte{jump, stop} {
			for _, upper := range []byte{0, 1} {
				data := trackerSequence(format, []sequenceCell{{command: command, param: upper}, {command: extra, param: 2}, {}, {}})
				destination := song.Pattern{nil, nil, nil}
				switch current := data.(type) {
				case *itLayout.Song[period.Linear]:
					current.InitialTempo = 1
					current.OrderList = []index.Pattern{0, 1, 1}
					for row := range destination {
						destination[row] = itLayout.Row[period.Linear]{{}}
					}
					current.Patterns = []song.Pattern{current.Patterns[0], destination}
				case *xmLayout.Song[period.Linear]:
					current.InitialTempo = 1
					current.OrderList = []index.Pattern{0, 1, 1}
					for row := range destination {
						destination[row] = xmLayout.Row[period.Linear]{{}}
					}
					current.Patterns = []song.Pattern{current.Patterns[0], destination}
				}

				var user settings.UserSettings
				user.Reset()
				player, err := machine.NewMachine(data, user)
				if err != nil {
					t.Fatal(err)
				}

				for range 2 {
					if err := player.Advance(); err != nil {
						t.Fatal(err)
					}
				}

				want := machine.Position{Order: 2}
				if upper != 0 {
					want = machine.Position{Row: 1}
				} else if command == stop {
					want = machine.Position{Order: 1, Row: 2}
				}

				if got := player.(interface{ GetPosition() machine.Position }).GetPosition(); got != want {
					t.Error(format, command, upper, got, want)
				}
			}
		}
	}
}

func TestContinuationBoundaries(t *testing.T) {
	for _, format := range []string{"it", "xm"} {
		tempo, extra := byte(20), byte(0x1b)
		if format == "xm" {
			tempo, extra = 15, 0x26
		}

		for _, split := range []bool{false, true} {
			data := trackerSequence(format, []sequenceCell{{command: tempo, param: 125}, {command: extra, param: 1}, {}})
			switch current := data.(type) {
			case *itLayout.Song[period.Linear]:
				pattern := current.Patterns[0]
				if split {
					current.OrderList = []index.Pattern{0, 1}
					current.Patterns = []song.Pattern{pattern[:1], pattern[1:]}
				} else {
					pattern[1] = append(itLayout.Row[period.Linear]{{}}, pattern[1].(itLayout.Row[period.Linear])...)
				}
			case *xmLayout.Song[period.Linear]:
				pattern := current.Patterns[0]
				if split {
					current.OrderList = []index.Pattern{0, 1}
					current.Patterns = []song.Pattern{pattern[:1], pattern[1:]}
				} else {
					pattern[1] = append(xmLayout.Row[period.Linear]{{}}, pattern[1].(xmLayout.Row[period.Linear])...)
				}
			}

			for tick, block := range renderSequence(t, data, 12) {
				if len(block) != 160 {
					t.Fatal(format, split, tick, len(block))
				}
			}
		}
	}
}

func TestStandaloneITFinetune(t *testing.T) {
	render := func(command, high, next byte) [][]mixing.StereoFrame {
		return renderSequence(t, trackerSequence("it", []sequenceCell{{inst: 1, command: command, param: high}, {command: next}, {}}), 12)
	}

	firstStep := render(0x1e, 0x81, 0)
	immediate := render(0x1e, 0x86, 0)
	smooth := render(0x1f, 0x86, 0)
	if !slices.Equal(smooth[0], firstStep[0]) || slices.Equal(immediate[0], firstStep[0]) {
		t.Fatal("smooth finetune should apply one sixth of the target on tick zero")
	}

	for command, standalone := range map[byte][][]mixing.StereoFrame{0x1e: immediate, 0x1f: smooth} {
		extended := render(command, 0x86, 0x1b)
		for tick := range standalone {
			if !slices.Equal(standalone[tick], extended[tick]) {
				t.Fatal("missing low byte must be zero", command, tick)
			}
		}
	}
}

func TestExtendedFinetune(t *testing.T) {
	render := func(command, low byte, instrumentMode bool, depth uint8) [][]mixing.StereoFrame {
		data := trackerSequence("it", []sequenceCell{{inst: 1, command: command, param: 0x80}, {command: 0x1b, param: low}, {}}).(*itLayout.Song[period.Linear])
		shared := data.ChannelSettings[0].Memory.Shared
		shared.InstrumentMode, shared.PitchWheelDepth = instrumentMode, depth
		return renderSequence(t, data, 12)
	}

	plain, center := render(0, 0, false, 0), render(0x1e, 0, false, 0)
	tuned, smooth := render(0x1e, 0xff, false, 0), render(0x1f, 0xff, false, 0)
	for tick := range plain {
		if !slices.Equal(plain[tick], center[tick]) {
			t.Fatal("neutral finetune changed pitch", tick)
		}
	}

	if slices.Equal(plain[5], tuned[5]) || slices.Equal(smooth[5], tuned[5]) || slices.Equal(smooth[5], plain[5]) {
		t.Fatal("low finetune byte or smoothing did not affect PCM")
	}

	for _, command := range []byte{0x1e, 0x1f} {
		zero := render(command, 120, true, 0)
		doubled := render(command, 120, true, 2)
		want := render(command, 240, false, 0)
		if slices.Equal(want[5], plain[5]) {
			t.Fatal("pitch control is neutral", command)
		}

		for tick := range plain {
			if !slices.Equal(zero[tick], plain[tick]) || !slices.Equal(doubled[tick], want[tick]) {
				t.Fatal("instrument pitch-wheel depth", command, tick)
			}
		}
	}
}

func TestExtendedOffset(t *testing.T) {
	for _, format := range []string{"it", "xm"} {
		offset, continuation, special := byte(15), byte(0x1b), byte(19)
		if format == "xm" {
			offset, continuation, special = 9, 0x26, 0x21
		}

		for _, position := range []int{0x123, 0x10223} {
			rows := []sequenceCell{{command: special, param: 0xa2}, {inst: 1, command: offset, param: 1}}
			if position > 0xffff {
				rows = append(rows, sequenceCell{command: continuation, param: 2})
			}

			rows = append(rows, sequenceCell{command: continuation, param: 0x23}, sequenceCell{})
			data := trackerSequence(format, rows)
			raw := make([]byte, position+512)
			raw[position] = 64
			sample := pcm.NewSample(raw, len(raw), 1, pcm.SampleDataFormat8BitSigned)
			switch current := data.(type) {
			case *itLayout.Song[period.Linear]:
				current.Instruments[0].Inst = &instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning]{Sample: sample}
			case *xmLayout.Song[period.Linear]:
				current.Instruments[0].Inst = &instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning]{Sample: sample}
			}

			frames := renderSequence(t, data, 7)[6]
			if frames[0][0] <= 0 {
				t.Errorf("%s missed first sample at %#x: %v",
					format,
					position,
					frames[0])
			}
		}
	}
}

func TestTrackerOffsetBounds(t *testing.T) {
	for _, param := range []byte{1, 2, 3} {
		for _, format := range []string{"xm", "s3m", "mod", "it"} {
			for _, looping := range []bool{false, true} {
				for _, old := range []bool{false, true} {
					if old && format != "it" {
						continue
					}

					cmd := byte(15)
					if format == "xm" {
						cmd = 9
					}

					data := trackerSequence(format, []sequenceCell{{inst: 1}, {inst: 1, command: cmd, param: param}, {inst: 1}, {}})
					var active loop.Loop
					if looping {
						active = &loop.Normal{Settings: loop.Settings{Begin: 64, End: 256}}
					}

					raw := bytes.Repeat([]byte{16}, 256)
					raw[64], raw[128], raw[192] = 32, 48, 64
					sample := pcm.NewSample(raw, len(raw), 1, pcm.SampleDataFormat8BitSigned)
					switch current := data.(type) {
					case *itLayout.Song[period.Linear]:
						current.ChannelSettings[0].Memory.Shared.OldEffectMode = old
						current.Instruments[0].Inst = &instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning]{Sample: sample, Loop: active}
					case *xmLayout.Song[period.Linear]:
						current.Instruments[0].Inst = &instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning]{Sample: sample, Loop: active}
					case *s3mLayout.Song:
						current.Instruments[0].Inst = &instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning]{Sample: sample, SustainLoop: active}
					}

					blocks := renderSequence(t, data, 13)
					unit := blocks[0][0][0]
					var want volume.Volume
					switch {
					case format == "it" && !old:
						want = unit
					case looping && format == "s3m":
						want = unit * volume.Volume(1+param)
					case looping && (format == "mod" || format == "it"):
						want = 2 * unit
					}

					if delta := blocks[6][0][0] - want; unit <= 0 || delta < -1e-6 || delta > 1e-6 || blocks[12][0][0] != unit {
						t.Fatalf("%s old=%t loop=%t param=%d got %v want %v restart %v unit %v",
							format,
							old,
							looping,
							param,
							blocks[6][0],
							want,
							blocks[12][0],
							unit)
					}
				}
			}
		}
	}
}

func TestTrackerOffsetRecall(t *testing.T) {
	xm := xmSequence([]sequenceCell{{inst: 1, command: 9, param: 1}, {command: 9, param: 2}, {inst: 1, command: 9, param: 2}, {inst: 1, command: 9}, {}})
	porta := &xm.Patterns[0][2].(xmLayout.Row[period.Linear])[0]
	porta.What |= 4
	porta.Volume = 0xf1
	control := xmSequence([]sequenceCell{{inst: 1, command: 9, param: 1}, {}, {}, {}, {}})
	got, want := renderSequence(t, xm, 19), renderSequence(t, control, 19)
	plain := renderSequence(t, xmSequence([]sequenceCell{{inst: 1}, {}}), 1)
	if delta := got[0][0][0] - plain[0][0][0]*1.5; plain[0][0][0] <= 0 || delta < -1e-7 || delta > 1e-7 {
		t.Fatalf("XM 901 first frame %v, want frame 256 (1.5 times %v)",
			got[0][0],
			plain[0][0])
	}
	for tick := range 18 {
		if !slices.Equal(got[tick], want[tick]) {
			t.Fatalf("XM 902 changed the live sample on tick %d",
				tick)
		}
	}

	if !slices.Equal(got[18], want[0]) {
		t.Fatal("XM 900 did not recall 901 after empty and portamento rows")
	}

	it := trackerSequence("it", []sequenceCell{{inst: 1}, {inst: 1, command: 'O' - '@', param: 1}, {inst: 1, command: 'O' - '@', param: 2}, {inst: 1, command: 'O' - '@'}, {}}).(*itLayout.Song[period.Linear])
	it.InstrumentNoteMap = map[uint8]itLayout.SemitoneSamples{1: {60: itLayout.NewSemitoneSample(0, 60)}}
	it.Patterns[0][1].(itLayout.Row[period.Linear])[0].What = itfile.ChannelDataFlagInstrument | itfile.ChannelDataFlagCommand
	it.Patterns[0][2].(itLayout.Row[period.Linear])[0].Note = 61
	got = renderSequence(t, it, 19)
	want = renderSequence(t, trackerSequence("it", []sequenceCell{{inst: 1, command: 'O' - '@', param: 1}, {}, {}}), 12)
	for tick := range 13 {
		if !slices.Equal(got[tick+6], want[tick%12]) {
			t.Fatalf("IT instrument-only offset, unmapped note or recall changed the cursor at tick %d", tick+6)
		}
	}
}

func TestChannelFinetune(t *testing.T) {
	compare := func(format string, param byte, tuned, control song.Data) {
		t.Helper()
		want := renderSequence(t, control, 12)
		for tick, got := range renderSequence(t, tuned, 12) {
			if !slices.Equal(got, want[tick]) {
				t.Fatalf("%s %02X tick %d: got %v want %v",
					format,
					param,
					tick,
					got[1],
					want[tick][1])
			}
		}
	}

	for _, nibble := range []byte{0, 7, 8, 15} {
		xm := func(control bool) song.Data {
			data := xmSequence([]sequenceCell{{inst: 1, command: 14, param: 0x50 | nibble}, {inst: 1}, {}})
			data.ChannelSettings = append(data.ChannelSettings, data.ChannelSettings[0])
			data.Instruments[0].SampleRate = 9000
			data.Instruments[1].Inst = data.Instruments[0].Inst
			data.Instruments[1].SampleRate = xmPeriod.CalcFinetuneC4SampleRate(8363, xmSystem.C4Note, (note.Finetune(nibble)-8)*16)
			for idx, row := range data.Patterns[0] {
				event := row.(xmLayout.Row[period.Linear])[0]
				other := event
				other.What, other.Effect, other.EffectParameter = 3, 0, 0
				if idx == 0 && control {
					event = other
					event.Instrument = 2
				}

				data.Patterns[0][idx] = xmLayout.Row[period.Linear]{event, other}
			}

			return data
		}

		compare("xm", nibble, xm(false), xm(true))
		s3m := func(control bool) song.Data {
			data := s3mSequence([]sequenceCell{{inst: 1, command: 'S' - '@', param: 0x20 | nibble}, {inst: 1}, {}}, false)
			data.NumChannels, data.ChannelOrders = 2, []index.Channel{0, 1}
			data.ChannelSettings = append(data.ChannelSettings, data.ChannelSettings[0])
			data.Instruments[0].SampleRate = 9000
			data.Instruments[1].Inst = data.Instruments[0].Inst
			data.Instruments[1].SampleRate = map[byte]frequency.Frequency{0: 7895, 7: 8280, 8: 8363, 15: 8757}[nibble]
			for idx, row := range data.Patterns[0] {
				event := row.(s3mLayout.Row)[0]
				other := event
				other.What, other.Command, other.Info = s3mfile.PatternFlagNote|1, 0, 0
				if idx == 0 && control {
					event = other
					event.What = s3mfile.PatternFlagNote
					event.Instrument = 2
				}

				data.Patterns[0][idx] = s3mLayout.Row{event, other}
			}

			return data
		}

		compare("s3m", nibble, s3m(false), s3m(true))
		tuned := loadedMOD(t, 4, []modfile.Channel{{1, 0xac, 0x1e, 0x50 | nibble}}, 0)
		control := loadedMODWithTuning(t, 4, []modfile.Channel{{1, 0xac, 0x10, 0}}, 0, nibble)
		neighbor := control.Patterns[0][0].(s3mLayout.Row)[0]
		neighbor.What = s3mfile.PatternFlagNote | 1
		tuned.Patterns[0][0] = s3mLayout.Row{tuned.Patterns[0][0].(s3mLayout.Row)[0], neighbor}
		untuned := *tuned.Instruments[0]
		untuned.Static.ID = s3mChannel.InstID(2)
		control.Instruments = append(control.Instruments[:1], &untuned)
		neighbor.Instrument = 2
		control.Patterns[0][0] = s3mLayout.Row{control.Patterns[0][0].(s3mLayout.Row)[0], neighbor}
		compare("mod", nibble, tuned, control)
	}
}

func TestCombinedSlideTrace(t *testing.T) {
	check := func(effect interface {
		String() string
		TraceData() string
	}, want string) {
		t.Helper()
		if effect.String() != want || effect.TraceData() != want {
			t.Fatalf("got %q trace %q, want %q",
				effect.String(),
				effect.TraceData(),
				want)
		}
	}

	itMem := &itChannel.Memory{Shared: &itChannel.SharedMemory{}}
	s3mMem := &s3mChannel.Memory{Shared: &s3mChannel.SharedMemory{ST3: true}}
	for _, param := range []byte{4, 0, 0x2f, 0xf2, 0x23} {
		vibrato, porta := fmt.Sprintf("K%02x", param), fmt.Sprintf("L%02x", param)
		check(itChannel.NewVibratoVolumeSlide[period.Linear](itMem, 'K'-'@', itChannel.DataEffect(param)), vibrato)
		check(itChannel.NewPortaVolumeSlide[period.Linear](itMem, 'L'-'@', itChannel.DataEffect(param)), porta)
		check(s3mChannel.NewVibratoVolumeSlide(s3mMem, 'K'-'@', s3mChannel.DataEffect(param)), vibrato)
		check(s3mChannel.NewPortaVolumeSlide(s3mMem, 'L'-'@', s3mChannel.DataEffect(param)), porta)
	}

	check(xmChannel.NewVibratoVolumeSlide[period.Linear](4), "604")
	check(xmChannel.NewPortaVolumeSlide[period.Linear](4), "504")
}

func TestS3MSlideTiming(t *testing.T) {
	for _, st3 := range []bool{false, true} {
		for _, fast := range []bool{false, true} {
			for _, code := range []byte{'D', 'K', 'L'} {
				for _, test := range []struct {
					param byte
					step  int
					fine  bool
				}{
					{0x20, 2, false},
					{2, -2, false},
					{0x2f, 2, true},
					{0xf2, -2, true},
					{0xf0, 15, false},
					{0x0f, -15, false},
				} {
					data := s3mSequence([]sequenceCell{{inst: 1, volume: 32, command: code - '@', param: test.param}, {}}, false)
					shared := data.ChannelSettings[0].Memory.Shared
					shared.ST3, shared.VolSlideEveryTick = st3, fast
					initial := (test.fine || fast || test.step == 15 || test.step == -15) && !(st3 && code != 'D')
					var levels []int
					want := 32
					for tick := range 6 {
						if tick == 0 && initial || tick != 0 && !test.fine {
							want = min(64, max(0, want+test.step))
						}

						levels = append(levels, want)
					}

					checkS3MVolumes(t, data, fmt.Sprintf("st3=%v fast=%v %c%02X", st3, fast, code, test.param), levels...)
				}
			}
		}
	}
}

func checkS3MVolumes(t *testing.T, data *s3mLayout.Song, name string, levels ...int) {
	t.Helper()
	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	reader := player.(interface {
		GetChannelVolume(index.Channel) (s3mVolume.Volume, error)
	})
	for tick, want := range levels {
		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		got, err := reader.GetChannelVolume(0)
		if err != nil || int(got) != want {
			t.Fatalf("%s tick %d: %d, %v want %d",
				name,
				tick,
				got,
				err,
				want)
		}
	}
}

func TestS3MOffsetWithoutInstrument(t *testing.T) {
	for _, remember := range []bool{false, true} {
		data := s3mSequence([]sequenceCell{{inst: 1, command: 'O' - '@', param: 1}, {inst: 1}, {inst: 1}}, false)
		data.ChannelSettings[0].Memory.Shared.OffsetWithoutInstrument = remember
		data.Patterns[0][1].(s3mLayout.Row)[0].Instrument = 0
		frames := renderSequence(t, data, 13)
		if slices.Equal(frames[0], frames[12]) || slices.Equal(frames[0], frames[6]) != remember || slices.Equal(frames[6], frames[12]) == remember {
			t.Fatalf("remember=%v: offset did not follow instrument selection",
				remember)
		}
	}
}

func TestS3MIdlePortamento(t *testing.T) {
	data := s3mSequence([]sequenceCell{{inst: 1, command: 'G' - '@', param: 4}, {}}, false)
	data.SampleMix = &song.SampleMix{PreAmp: 0.5}
	frames := renderSequence(t, data, 1)
	if fmEnergy(frames[0]) == 0 {
		t.Fatal("portamento on an idle PCM channel did not start the note")
	}
}

func TestS3MOffsetRecall(t *testing.T) {
	for _, early := range []bool{false, true} {
		for _, inst := range []byte{0, 1} {
			sequence := func(param byte) *s3mLayout.Song {
				data := s3mSequence([]sequenceCell{{inst: 1, command: 'O' - '@', param: 1}, {inst: 1, command: 'O' - '@', param: param}, {}}, false)
				data.ChannelSettings[0].Memory.Shared.IgnoreOffsetRecall = early
				event := &data.Patterns[0][1].(s3mLayout.Row)[0]
				event.Instrument = inst
				if param == 255 {
					event.What &^= s3mfile.PatternFlagCommand
				}

				return data
			}

			control := byte(1)
			if early {
				control = 255
			}

			got, want := renderSequence(t, sequence(0), 12), renderSequence(t, sequence(control), 12)
			for tick := 6; tick < 12; tick++ {
				if !slices.Equal(got[tick], want[tick]) || got[tick][0][0] == 0 {
					t.Fatalf("early=%v instrument=%d tick=%d: got %v want %v",
						early,
						inst,
						tick,
						got[tick][0],
						want[tick][0])
				}
			}
		}
	}
}

func TestS3MMixSlides(t *testing.T) {
	for _, slide := range []byte{'N', 'W'} {
		set := byte('M')
		if slide == 'W' {
			set = 'V'
		}

		rows := []sequenceCell{{inst: 1, volume: 32, command: set - '@'}, {command: set - '@', param: 64}, {command: set - '@', param: 32}}
		for _, param := range []byte{0x30, 0, 0x02, 0xf4, 0, 0x2f, 0} {
			rows = append(rows, sequenceCell{command: slide - '@', param: param})
		}

		data := s3mSequence(rows, false)
		plain := make([]sequenceCell, len(rows))
		plain[0] = sequenceCell{inst: 1, volume: 32}
		control := s3mSequence(plain, false)
		data.InitialTempo, control.InitialTempo = 3, 3
		levels := []int{0, 0, 0, 64, 64, 64, 32, 32, 32, 32, 35, 38, 38, 41, 44, 44, 42, 40, 36, 36, 36, 32, 32, 32, 34, 34, 34, 36, 36, 36}
		got, want := renderSequence(t, data, len(levels)), renderSequence(t, control, len(levels))
		for tick, level := range levels {
			last := len(got[tick]) - 1
			ref := want[tick][last][0]
			if ref == 0 || math.Abs(float64(got[tick][last][0]-ref*volume.Volume(level)/64)) > 1e-6 {
				t.Fatalf("%c tick %d: got %v, want %d/64 of %v",
					slide,
					tick,
					got[tick][last][0],
					level,
					ref)
			}
		}
	}
}

func TestS3MPanSlides(t *testing.T) {
	for _, test := range []struct {
		tracker              string
		command, param, want byte
	}{
		{"it", 16, 0x12, 128},
		{"xm", 0x19, 0x12, 129},
		{"xm", 0x19, 0x02, 126},
	} {
		render := func(param, pan byte) []mixing.StereoFrame {
			data := trackerSequence(test.tracker, []sequenceCell{{inst: 1}, {command: test.command, param: param}, {}})
			switch source := data.(type) {
			case *itLayout.Song[period.Linear]:
				source.ChannelSettings[0].InitialPanning = itPan.Panning(pan)
			case *xmLayout.Song[period.Linear]:
				source.ChannelSettings[0].InitialPanning = xmPan.Panning(pan)
			}

			return renderSequence(t, data, 8)[7]
		}

		if !slices.Equal(render(test.param, 128), render(0, test.want)) {
			t.Fatalf("%s P%02x expected pan %d",
				test.tracker,
				test.param,
				test.want)
		}
	}

	data := s3mSequence([]sequenceCell{
		{inst: 1},
		{command: 'P' - '@', param: 0x10},
		{command: 'P' - '@'},
		{command: 'P' - '@', param: 0x12},
		{command: 'P' - '@', param: 0x1f},
		{command: 'P' - '@', param: 0xf2},
	}, false)
	data.InitialTempo = 2
	data.ChannelSettings[0].InitialPanning = s3mPan.FromColumn(160)
	player, err := machine.NewMachine(data, settings.UserSettings{})
	if err != nil {
		t.Fatal(err)
	}

	for tick, want := range []byte{160, 160, 160, 159, 159, 158, 158, 160, 159, 159, 161, 161} {
		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		pan, err := player.(interface {
			GetChannelPan(index.Channel) (s3mPan.Panning, error)
		}).GetChannelPan(0)
		if err != nil || pan != s3mPan.FromColumn(want) {
			t.Fatalf("tick %d: pan %d want %d (%v)",
				tick,
				pan,
				s3mPan.FromColumn(want),
				err)
		}
	}

	if s3mPan.Panning(0).Fine().AddDelta(-4) != s3mPan.FromColumn(128) || s3mPan.MaxPanning.Fine().AddDelta(4) != s3mPan.FromColumn(192) {
		t.Fatal("slide escaped stereo bounds")
	}
}

func TestS3MStereoPan(t *testing.T) {
	rows := []sequenceCell{
		{inst: 1, command: 24},
		{command: 24, param: 0x40},
		{command: 24, param: 0x80},
		{command: 24, param: 0x81},
		{command: 24, param: 0xa4},
		{},
		{command: 24, param: 0x40},
		{command: 19, param: 0x91},
		{command: 19, param: 0x90},
	}

	data := s3mSequence(rows, false)
	data.InitialTempo = 2
	for tick, frames := range renderSequence(t, data, 2*len(rows)) {
		frame := frames[len(frames)-1]
		left, right := frame[0], frame[1]
		var ok bool
		switch tick / 2 {
		case 0:
			ok = left != 0 && math.Abs(float64(left-3*right)) < 1e-6
		case 2, 3:
			ok = right != 0 && math.Abs(float64(right-3*left)) < 1e-6
		case 4, 5, 7:
			ok = left != 0 && left == -right
		default:
			ok = left != 0 && left == right
		}

		if !ok {
			t.Fatalf("tick %d: unexpected stereo %v",
				tick,
				frame)
		}
	}
}

func TestS3MLegacyStereo(t *testing.T) {
	for _, base := range []s3mPan.Panning{0, 3, 12} {
		for param := range byte(16) {
			data := s3mSequence([]sequenceCell{{inst: 1, command: 'S' - '@', param: 0xa0 | param}, {}}, false)
			data.ChannelSettings[0].Memory.LegacyStereoPan = base
			data.ChannelSettings[0].InitialPanning = 1
			control := s3mSequence([]sequenceCell{{inst: 1}, {}}, false)
			want := s3mPan.Panning(1)
			if base != 0 && param < 8 {
				want = []s3mPan.Panning{base, 15 - base, base, 15 - base, 8, 8, 8, 8}[param]
			}

			control.ChannelSettings[0].InitialPanning = want
			if !slices.Equal(renderSequence(t, data, 1)[0], renderSequence(t, control, 1)[0]) {
				t.Fatalf("SA%X base %d want pan %d", param, base, want)
			}
		}
	}
}

func TestS3MColumnPan(t *testing.T) {
	for _, pan := range []byte{128, 160, 192} {
		data := s3mSequence([]sequenceCell{{inst: 1, volume: pan, command: 'V' - '@', param: 32}, {}}, false)
		control := s3mSequence([]sequenceCell{{inst: 1}, {}}, false)
		control.GlobalVolume = 32
		control.ChannelSettings[0].InitialPanning = s3mPan.FromColumn(pan)
		got, want := renderSequence(t, data, 7), renderSequence(t, control, 7)
		for tick, block := range got {
			left, right := block[0][0], block[0][1]
			if !slices.Equal(block, want[tick]) || left == 0 && right == 0 || pan == 128 && left <= right || pan == 192 && right <= left || pan == 160 && left != right {
				t.Fatalf("pan %d tick %d: got %v want %v",
					pan,
					tick,
					block[0],
					want[tick][0])
			}
		}
	}
}

func TestS3MMidNoteFinetune(t *testing.T) {
	tuned := s3mSequence([]sequenceCell{{inst: 1}, {command: 'S' - '@', param: 0x2f}, {inst: 1}, {}}, false)
	control := s3mSequence([]sequenceCell{{inst: 1}, {}, {inst: 1}, {}}, false)
	got, want := renderSequence(t, tuned, 18), renderSequence(t, control, 18)
	if got[6][0] != want[6][0] || slices.Equal(got[6], want[6]) {
		t.Fatal("S2F must change the increment without moving the current sample position")
	}

	for tick := range got {
		if (tick < 6 || tick >= 12) && !slices.Equal(got[tick], want[tick]) {
			t.Fatalf("S2F changed the original tuning at tick %d",
				tick)
		}
	}
}

func loadedMOD(t *testing.T, channels int, events []modfile.Channel, active int) *s3mLayout.Song {
	return loadedMODWithTuning(t, channels, events, active, 0)
}

func loadedMODWithTuning(t *testing.T, channels int, events []modfile.Channel, active int, tuning byte) *s3mLayout.Song {
	t.Helper()
	header := modfile.ModuleHeader{SongLen: 1, Sig: [4]byte{'M', '.', 'K', '.'}}
	if channels == 8 {
		header.Sig = [4]byte{'8', 'C', 'H', 'N'}
	}

	header.Instrument[0] = modfile.InstrumentHeader{Len: 0x0480, Volume: 64, LoopStart: 0xff7f, LoopEnd: 0x0400}
	var raw bytes.Buffer
	header.Instrument[0].FineTune = tuning
	if err := binary.Write(&raw, binary.LittleEndian, header); err != nil {
		t.Fatal(err)
	}

	pattern := modfile.NewPattern(channels)
	for row, event := range events {
		pattern[row][active] = event
	}

	for _, row := range pattern {
		if err := binary.Write(&raw, binary.LittleEndian, row); err != nil {
			t.Fatal(err)
		}
	}

	for frame := range 65544 {
		raw.WriteByte(byte(32 + frame%80))
	}

	data, err := s3mLoad.MOD(&raw, nil)
	if err != nil {
		t.Fatal(err)
	}

	return data.(*s3mLayout.Song)
}

func TestSoundtrackerPlayback(t *testing.T) {
	const (
		headerSize  = 600
		rowSize     = 16
		patternSize = 64 * rowSize
		speed       = 6
		secondOrder = 64 * speed
	)

	raw := make([]byte, headerSize+2*patternSize)
	raw[43], raw[45], raw[47], raw[49] = 6, 64, 2, 5
	raw[73], raw[75], raw[79] = 5, 64, 5
	raw[470], raw[471], raw[473] = 2, 100, 1
	copy(raw[headerSize+rowSize:], []byte{1, 0xac, 0x11, 0x37})
	copy(raw[headerSize+2*rowSize:], []byte{0, 0, 2, 0x02})
	copy(raw[headerSize+3*rowSize:], []byte{0, 0, 2, 0x30})
	copy(raw[headerSize+patternSize:], []byte{1, 0x53, 0x20, 0})
	raw = append(raw, 0, 0)
	raw = append(raw, bytes.Repeat([]byte{0x40}, 10)...)
	raw = append(raw, bytes.Repeat([]byte{0xc0}, 10)...)

	loaded, _, err := format.LoadFromReader("stk", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*s3mLayout.Song)
	if data.InitialBPM != 104 || data.InitialTempo != speed || data.RestartOrder != 0 || data.NumInstruments() != 15 {
		t.Fatalf("unexpected Soundtracker timing or instrument count: %d/%d, restart %d, samples %d",
			data.InitialBPM,
			data.InitialTempo,
			data.RestartOrder,
			data.NumInstruments())
	}

	for idx, effect := range []uint16{0x037, 0x102, 0x203} {
		if got := data.Patterns[0][idx+1].(s3mLayout.Row)[0].MODEffect; got != effect {
			t.Fatalf("row %d: effect %03X, want %03X",
				idx+1,
				got,
				effect)
		}
	}

	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	out := pullOutput(10400)
	for tick := range secondOrder + 2 {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		frames := out.Stereo.Frames
		if len(frames) != 250 || (fmEnergy(frames) > 0) != (tick >= speed) {
			t.Fatalf("tick %d: %d frames, energy %g",
				tick,
				len(frames),
				fmEnergy(frames))
		}
	}

	pos := player.(interface{ GetPosition() machine.Position }).GetPosition()
	if pos.Order != 1 || pos.Row != 0 || out.Stereo.Frames[100][0] >= 0 {
		t.Fatalf("expected second sample in final order, got %+v", pos)
	}
}

func TestSoundtrackerLaterEffects(t *testing.T) {
	const (
		headerSize  = 600
		patternSize = 1024
		rowSize     = 16
	)

	raw := make([]byte, headerSize+2*patternSize)
	raw[43], raw[45], raw[49] = 5, 16, 5
	raw[470], raw[471], raw[473] = 2, 120, 1
	copy(raw[headerSize:], []byte{1, 0xac, 0x10, 0x37, 0, 0, 0x0f, 0x32})
	copy(raw[headerSize+rowSize:], []byte{0, 0, 0x0c, 0xc1, 0, 0, 0x0e, 0x61, 0, 0, 0x0d, 0x10})
	copy(raw[headerSize+patternSize:], []byte{0, 0, 1, 0x37, 0, 0, 2, 0x30, 0, 0, 0x0e, 0x10})
	for step := range 8 {
		copy(raw[headerSize+patternSize+(step+1)*rowSize:], []byte{0, 0, 0x0e, byte((step + 1) % 2)})
	}

	raw = append(raw, bytes.Repeat([]byte{0x40}, 10)...)
	loaded, _, err := format.LoadFromReader("m15", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*s3mLayout.Song)
	if !data.Amiga {
		t.Error("Soundtracker filter changes disabled Amiga playback")
	}

	quiet := slices.Clone(raw)
	quiet[45], quiet[headerSize+2], quiet[headerSize+3] = 0, 0x1c, 0x40
	withVolume, _, err := format.LoadFromReader("", bytes.NewReader(quiet))
	if err != nil || fmEnergy(renderSequence(t, withVolume, 1)[0]) == 0 {
		t.Errorf("C40 should make a zero-volume instrument audible: %v", err)
	}

	for _, test := range []struct {
		pattern, row int
		want         []uint16
	}{
		{0, 0, []uint16{0x037, 0xf02}},
		{0, 1, []uint16{0xc40, 0xe01, 0xd00}},
		{1, 0, []uint16{0x137, 0x230, 0xe00}},
	} {
		row := data.Patterns[test.pattern][test.row].(s3mLayout.Row)
		for ch, want := range test.want {
			if got := row[ch].MODEffect; got != want {
				t.Errorf("pattern %d row %d channel %d: effect %03X, want %03X",
					test.pattern,
					test.row,
					ch,
					got,
					want)
			}
		}
	}

	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	out := pullOutput(8000)
	for tick := range 5 {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		pos := player.(interface{ GetPosition() machine.Position }).GetPosition()
		if int(pos.Order) != tick/4 || int(pos.Row) != tick/2%2 || pos.Tick != tick%2 {
			t.Fatalf("tick %d: unexpected speed or break destination: %+v",
				tick,
				pos)
		}
	}
}

func TestMODStandaloneMarkers(t *testing.T) {
	const (
		markerOffset = 1080
		headerSize   = 1084
		sampleSize   = 128
		patternSize  = 1024
	)

	raw := make([]byte, headerSize+patternSize+sampleSize)
	raw[43], raw[45], raw[49], raw[950] = sampleSize/2, 64, 1, 1
	copy(raw[headerSize+12:], []byte{1, 0xac, 0x10, 0x37})
	for frame := range sampleSize {
		raw[headerSize+patternSize+frame] = byte(32 + frame%64)
	}

	var control s3mLayout.Row
	var onset []mixing.StereoFrame
	for _, marker := range []string{"M.K.", "PATT", "NSMS", "LARD", "????"} {
		copy(raw[markerOffset:], marker)
		for _, hint := range []string{"", "mod"} {
			loaded, _, err := format.LoadFromReader(hint, bytes.NewReader(raw))
			if marker == "????" {
				if err == nil {
					t.Errorf("hint %q: accepted unknown marker", hint)
				}

				continue
			}

			if err != nil {
				t.Errorf("%s hint %q: %v",
					marker,
					hint,
					err)
				continue
			}

			data := loaded.(*s3mLayout.Song)
			row := data.Patterns[0][0].(s3mLayout.Row)
			if data.NumChannels != 4 || len(row) != 4 || row[3].MODPeriod != 428 || row[3].MODEffect != 0x37 {
				t.Fatalf("%s: wrong pattern event: %v",
					marker,
					row)
			}

			sample := data.Instruments[0].Inst.(*instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning]).Sample
			first, err := sample.Read()
			if err != nil || first.Get(0) != 0.25 || sample.Length() != sampleSize {
				t.Fatalf("%s: incorrect sample offset or length", marker)
			}

			sample.Seek(0)
			frames := renderSequence(t, data, 1)[0]
			if control == nil {
				control, onset = row, frames
			}

			if !slices.Equal(row, control) || fmEnergy(frames) == 0 || !slices.Equal(frames, onset) {
				t.Fatalf("%s hint %q: event or first tick differs from M.K.",
					marker,
					hint)
			}
		}
	}
}

func TestMODChannelSignatures(t *testing.T) {
	load := func(sig string, channels int, paired bool) *s3mLayout.Song {
		t.Helper()
		patterns := 1
		if paired {
			patterns = 2
		}

		raw := make([]byte, 1084+patterns*64*channels*4+128)
		binary.BigEndian.PutUint16(raw[42:], 64)
		raw[45], raw[950] = 64, 1
		copy(raw[1080:], sig)
		offset := 1084 + 4*(channels-1)
		if paired {
			raw[952] = 2
			offset = 1084 + 3*1024 + 12
		}

		copy(raw[offset:], []byte{1, 0xac, 0x1f, 0x40})
		for frame := range 128 {
			raw[len(raw)-128+frame] = byte(frame + 1)
		}

		data, _, err := format.LoadFromReader("", bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("%s: %v",
				sig,
				err)
		}

		loaded := data.(*s3mLayout.Song)
		if loaded.NumChannels != channels || int(loaded.OrderList[0]) != patterns-1 {
			t.Fatalf("%s: channels=%d orders=%v",
				sig,
				loaded.NumChannels,
				loaded.OrderList)
		}
		row := loaded.Patterns[patterns-1][0].(s3mLayout.Row)
		if len(row) != channels || int(row[channels-1].Channel()) != channels-1 || row[channels-1].MODPeriod != 428 || channels > 1 && row[0].HasNote() {
			t.Fatalf("%s: final channel missing or aliased: %v",
				sig,
				row)
		}

		return loaded
	}

	var control float64
	for _, channels := range []int{4, 5, 6, 1, 2, 3, 7, 8, 9, 10, 33, 99} {
		signatures := []string{fmt.Sprintf("%dCHN", channels), fmt.Sprintf("TDZ%d", channels)}
		if channels >= 10 {
			signatures = []string{fmt.Sprintf("%dCH", channels), fmt.Sprintf("%dCN", channels)}
		}

		for _, sig := range signatures {
			data := load(sig, channels, false)
			energy := float64(fmEnergy(renderSequence(t, data, 1)[0]))
			if energy == 0 || control != 0 && math.Abs(energy-control) > 1e-5 {
				t.Fatalf("%s: energy %g, control %g",
					sig,
					energy,
					control)
			}

			control = energy
		}
	}

	for _, channels := range []int{4, 8} {
		var reference []mixing.StereoFrame
		for _, prefix := range []string{"FLT", "EXO"} {
			sig := fmt.Sprintf("%s%d", prefix, channels)
			data := load(sig, channels, channels == 8)
			cell := data.Patterns[data.OrderList[0]][0].(s3mLayout.Row)[channels-1]
			frames := renderSequence(t, data, 1)[0]
			if cell.Command != 1 || cell.Info != 31 || len(frames) == 0 || fmEnergy(frames) == 0 || reference != nil && !slices.Equal(reference, frames) {
				t.Fatalf("%s: VBlank or paired pattern mismatch: %+v",
					sig,
					cell)
			}

			player, err := machine.NewMachine(data, settings.UserSettings{})
			if err != nil {
				t.Fatal(err)
			}

			for tick := range 32 {
				if err := player.Advance(); err != nil {
					t.Fatal(err)
				}

				pos := player.(interface{ GetPosition() machine.Position }).GetPosition()
				if pos.Row != index.Row(tick/31) || pos.Tick != tick%31 {
					t.Fatalf("%s: VBlank tick %d at %+v",
						sig,
						tick,
						pos)
				}
			}

			reference = frames
		}
	}
}

func checkRowDisplayAudio(t *testing.T, data *s3mLayout.Song) {
	t.Helper()
	control := renderSequence(t, data, 3)
	var user settings.UserSettings
	user.Reset()
	user.EnableNewNoteActions = false
	user.LongChannelOutput = true
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	out := pullOutput(8000)
	for tick, expected := range control {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		if !slices.Equal(out.Stereo.Frames, expected) || fmEnergy(expected) == 0 {
			t.Fatalf("tick %d: row display changed audio or control was silent",
				tick)
		}
	}
}

func TestS3MAndMODRowPositions(t *testing.T) {
	for _, format := range []string{"s3m", "mod"} {
		t.Run(format, func(t *testing.T) {
			data := s3mSequence([]sequenceCell{{inst: 1}}, false)
			if format == "mod" {
				data = loadedMOD(t, 8, []modfile.Channel{{1, 0xac, 0x10, 0}}, 0)
			}

			data.NumChannels = 6
			data.ChannelOrders = []index.Channel{0, 1, 2, 3, 4, 5}
			data.ChannelSettings = slices.Repeat(data.ChannelSettings[:1], data.NumChannels)
			data.ChannelSettings[0].Muted = true
			data.ChannelSettings[2].Enabled = false
			row := s3mLayout.Row{
				{What: s3mfile.PatternFlagNote, Note: 0x41, Instrument: 1},
				{What: s3mfile.PatternFlagNote | 1, Note: 0x42, Instrument: 1},
				{What: s3mfile.PatternFlagNote | 2, Note: 0x43, Instrument: 1},
				{},
				{What: s3mfile.PatternFlagNote | 4, Note: 0x44, Instrument: 1},
			}

			data.Patterns[0][0] = row
			original := slices.Clone(row)
			for _, long := range []bool{false, true} {
				blank, first, last := "...", row[1].ShortString(), row[4].ShortString()
				if long {
					blank, first, last = "... .. .. ...", row[1].String(), row[4].String()
				}

				prefix := fmt.Sprintf("|%s|%s|%s|%s|", blank, first, blank, blank)
				for limit, want := range map[int]string{4: prefix, 8: prefix + last + "|" + blank + "|"} {
					if got := data.GetRowRenderStringer(row, limit, long).String(); got != want {
						t.Fatalf("long=%v limit=%d: got %q, want %q",
							long,
							limit,
							got,
							want)
					}
				}
			}

			checkRowDisplayAudio(t, data)
			if !slices.Equal(row, original) {
				t.Fatal("display changed the source row")
			}
		})
	}
}

func TestMODOriginalEffectText(t *testing.T) {
	events := []modfile.Channel{{1, 0xac, 0x10, 0}, {0, 0, 10, 1}, {0, 0, 12, 32}, {}, {0, 0, 0, 0x37}, {0, 0, 14, 0x92}, {0, 0, 14, 0x53}}
	data := loadedMOD(t, 4, events, 0)
	for row, effect := range []string{"A01", "C20", "...", "037", "E92", "E53"} {
		want := "|... .. .. " + effect + "|"
		if got := data.GetRowRenderStringer(data.Patterns[0][row+1], 1, true).String(); got != want {
			t.Fatalf("MOD row %d: got %q, want %q",
				row+1,
				got,
				want)
		}
	}

	native := s3mSequence([]sequenceCell{{command: 'D' - '@', param: 1}}, false)
	if got := native.GetRowRenderStringer(native.Patterns[0][0], 1, true).String(); got != "|... .. .. D01|" {
		t.Fatalf("native S3M: %q",
			got)
	}

	slide := data.Patterns[0][1].(s3mLayout.Row)[0]
	level := data.Patterns[0][2].(s3mLayout.Row)[0]
	if !slide.HasCommand() || slide.Command != 'D'-'@' || slide.Info != 1 || !level.HasVolume() || level.Volume != 32 || level.HasCommand() {
		t.Fatalf("translated playback fields: slide=%+v volume=%+v",
			slide,
			level)
	}

	control := loadedMOD(t, 4, events, 0)
	for _, item := range control.Patterns[0] {
		row := item.(s3mLayout.Row)
		for ch := range row {
			row[ch].MODEffect = 0
		}
	}

	ticks := len(events) * 6
	got, want := renderSequence(t, data, ticks), renderSequence(t, control, ticks)
	for tick := range got {
		if !slices.Equal(got[tick], want[tick]) || fmEnergy(want[tick]) == 0 {
			t.Fatalf("tick %d: display metadata changed PCM or control was silent",
				tick)
		}
	}
}

func TestMODPanning(t *testing.T) {
	for _, test := range []struct {
		params []byte
		want   string
	}{
		{[]byte{0, 0x40, 0x80, 0xa4, 0x40}, "LCRSC"},
		{[]byte{0, 0x80, 0xff, 0xa4}, "LCRr"},
		{[]byte{1, 2, 0x2f}, "lll"},
	} {
		events := make([]modfile.Channel, len(test.params))
		for row, param := range test.params {
			events[row] = modfile.Channel{1, 0xac, 0x18, param}
		}

		positions := map[rune]panning.Position{
			'L': panning.MakeStereoPosition(0, 0, 1),
			'R': panning.MakeStereoPosition(1, 0, 1),
			'C': panning.CenterAhead,
			'S': panning.SurroundPosition,
			'l': s3mPan.DefaultPanningLeft.ToPosition(),
			'r': panning.MakeStereoPosition(0xa4, 0, 256),
		}

		var user settings.UserSettings
		user.Reset()
		player, err := machine.NewMachine(loadedMOD(t, 4, events, 0), user)
		if err != nil {
			t.Fatal(err)
		}

		reader := player.(interface {
			GetChannelPan(index.Channel) (s3mPan.Panning, error)
		})
		out := pullOutput(8000)
		for row, expected := range test.want {
			for range 6 {
				if err := player.Tick(out); err != nil {
					t.Fatal(err)
				}
			}

			pan, err := reader.GetChannelPan(0)
			frame := out.Stereo.Frames[0]
			if err != nil || pan.ToPosition() != positions[expected] || frame[0] == 0 && frame[1] == 0 || (frame[0] == -frame[1]) != (expected == 'S') {
				t.Fatalf("8%02X row %d: pan %v output %v, want %c (%v)",
					test.params[row],
					row,
					pan.ToPosition(),
					frame,
					expected,
					err)
			}
		}
	}
}

func TestMODAmigaEligibility(t *testing.T) {
	events := []modfile.Channel{{1, 0xac, 0x10, 0}, {0, 0, 14, 1}}
	for transition := range 7 {
		command := modfile.Channel{0, 0, 14, byte(transition & 1)}
		events = append(events, command, command)
		data := loopMOD(t, 4, 0, 0, events...)
		if data.IsAmiga() != (transition < 6) || !data.ChannelSettings[0].Memory.Shared.ProTracker {
			t.Fatalf("transition %d: eligible %t, ProTracker %t",
				transition+1,
				data.IsAmiga(),
				data.ChannelSettings[0].Memory.Shared.ProTracker)
		}
	}

	if loopMOD(t, 8, 0, 0, events[0]).IsAmiga() || loopMOD(t, 4, 0, 0, modfile.Channel{0, 53, 0x10, 0}).IsAmiga() || s3mSequence([]sequenceCell{{inst: 1}}, false).IsAmiga() {
		t.Fatal("generic, out-of-range, or S3M song eligible")
	}
}

func TestMODResamplingPrecedence(t *testing.T) {
	nearest, fixed := sampling.NewResampler(sampling.Nearest), sampling.NewResampler(sampling.SINC8)
	linear := sampling.NewResampler(sampling.Linear)
	render := func(instrumentMode, songMode, global *sampling.Resampler, model sampling.PaulaModel) []mixing.StereoFrame {
		data := loadedMOD(t, 4, []modfile.Channel{{1, 0xac, 0x10, 0}}, 0)
		data.Resampler = songMode
		data.Instruments[0].Static.Resampler = instrumentMode
		return renderSequenceWithSettings(t, data, 1, settings.UserSettings{Resampler: global, Paula: model})[0]
	}

	global := render(nil, nil, linear, sampling.PaulaOff)
	paula := render(nil, nil, linear, sampling.PaulaA500)
	songMode := render(nil, fixed, linear, sampling.PaulaA500)
	instrumentMode := render(nearest, fixed, linear, sampling.PaulaA500)
	if slices.Equal(global, paula) || slices.Equal(paula, songMode) || slices.Equal(songMode, instrumentMode) {
		t.Fatal("precedence fixture did not distinguish adjacent resamplers")
	}

	if !slices.Equal(songMode, render(nil, nil, fixed, sampling.PaulaOff)) || !slices.Equal(instrumentMode, render(nil, nil, nearest, sampling.PaulaOff)) {
		t.Fatal("saved mode did not supersede Paula and the player default")
	}
}

func TestMODPaula(t *testing.T) {
	for active := range 4 {
		render := func(model sampling.PaulaModel, led bool, channels int) [][]mixing.StereoFrame {
			events := []modfile.Channel{{1, 0xac, 0x10, 0}, {0, 0, 14, 1}, {0, 0, 14, 1}}
			if led {
				events[1][3] = 0
			}

			data := loadedMOD(t, channels, events, active)
			return renderSequenceWithSettings(t, data, 18, settings.UserSettings{Paula: model, Resampler: sampling.OpenMPTResampler()})
		}

		plain := render(sampling.PaulaOff, false, 4)
		modern := render(sampling.PaulaA1200, false, 4)
		if !slices.Equal(modern[0], render(sampling.PaulaAuto, false, 4)[0]) || !slices.Equal(render(sampling.PaulaOff, false, 8)[0], render(sampling.PaulaA500, false, 8)[0]) {
			t.Fatal("automatic or ineligible model")
		}

		for _, model := range []sampling.PaulaModel{sampling.PaulaA500, sampling.PaulaA1200, sampling.PaulaUnfiltered} {
			dry, switched := render(model, false, 4), render(model, true, 4)
			if slices.Equal(plain[0], dry[0]) || (model == sampling.PaulaA1200) != slices.Equal(modern[0], dry[0]) {
				t.Fatal("model response", model)
			}

			for tick := range dry {
				want := tick >= 6 && tick < 12 && model != sampling.PaulaUnfiltered
				if changed := !slices.Equal(dry[tick], switched[tick]); changed != want {
					t.Fatalf("channel %d model %d tick %d: LED changed %t",
						active,
						model,
						tick,
						changed)
				}
			}
		}
	}
}

func TestMODLEDFilter(t *testing.T) {
	for active := range 4 {
		build := func(enabled bool) *s3mLayout.Song {
			data := loadedMOD(t, 4, []modfile.Channel{{1, 0xac, 0x10, 0}, {0, 0, 14, 1}, {0, 0, 14, 0}, {0, 0, 14, 1}}, 0)
			if !enabled {
				data.Patterns[0][2] = s3mLayout.Row{}
			}

			first := data.Patterns[0][0].(s3mLayout.Row)[0]
			first.What |= s3mfile.PatternFlags(active)
			row := make(s3mLayout.Row, 4)
			row[active] = first
			data.Patterns[0][0] = row
			if data.ChannelSettings[active].IsDefaultFilterEnabled() {
				t.Fatal("MOD started with LED enabled")
			}

			return data
		}

		for _, cards := range [][]settings.Platform{
			nil,
			{settings.PlatformA500, settings.PlatformA1200},
			{settings.PlatformA500, settings.PlatformDefault},
			{settings.PlatformDefault, settings.PlatformA500},
		} {
			var user settings.UserSettings
			user.Reset()
			user.EnableNewNoteActions = false
			user.Cards = cards
			got := renderSequenceWithSettings(t, build(true), 24, user)
			dry := renderSequenceWithSettings(t, build(false), 24, user)
			for tick := range got {
				if changed := !slices.Equal(got[tick], dry[tick]); changed != (tick >= 12 && tick < 18) {
					t.Errorf("cards %q channel %d tick %d: filtered=%v",
						cards,
						active,
						tick,
						changed)
					break
				}
			}
		}
	}
}

func loopMOD(t *testing.T, channels int, restart byte, start int, events ...modfile.Channel) *s3mLayout.Song {
	t.Helper()
	header := modfile.ModuleHeader{SongLen: 1, RestartPos: restart, Sig: [4]byte{'M', '.', 'K', '.'}}
	if channels == 8 {
		header.Sig = [4]byte{'8', 'C', 'H', 'N'}
	}

	header.Instrument[0] = modfile.InstrumentHeader{Len: 0x1000, Volume: 64, LoopEnd: 0x0600}
	if start == 4 {
		header.Instrument[0].LoopStart = 0x0200
	}

	var raw bytes.Buffer
	if err := binary.Write(&raw, binary.LittleEndian, header); err != nil {
		t.Fatal(err)
	}

	pattern := modfile.NewPattern(channels)
	for row, event := range events {
		pattern[row][0] = event
	}

	for _, row := range pattern {
		if err := binary.Write(&raw, binary.LittleEndian, row); err != nil {
			t.Fatal(err)
		}
	}

	for frame := range 32 {
		raw.WriteByte(byte(32 + frame))
	}

	data, err := s3mLoad.MOD(&raw, nil)
	if err != nil {
		t.Fatal(err)
	}

	return data.(*s3mLayout.Song)
}

func TestMODInvertLoop(t *testing.T) {
	events := []modfile.Channel{{1, 0xac, 0x1e, 0xfe}, {}, {0, 0, 14, 0xff}, {}, {0, 0, 14, 0xf0}}
	data := loopMOD(t, 4, 0, 4, events...)
	newPlayer := func() machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning] {
		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		return player.(machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning])
	}

	first, second := newPlayer(), newPlayer()
	output := pullOutput(8000)
	want := []byte{36, 37, 38, 39, 40, 41, 42, 43, 44, 45, 46, 47}
	offset := 0
	for tick := range 36 {
		if err := first.Tick(output); err != nil {
			t.Fatal(err)
		}

		if tick == 1 || tick == 3 || tick == 5 || tick == 8 || tick == 10 || tick >= 12 && tick < 24 && tick != 18 {
			offset = (offset + 1) % len(want)
			want[offset] = ^want[offset]
		}

		inst, err := first.GetChannelInstrument(0)
		if err != nil {
			t.Fatal(err)
		}

		local := inst.Inst.(*instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning])
		if !bytes.Equal(local.InvertLoop, want) {
			t.Fatalf("tick %d: got %v want %v",
				tick,
				local.InvertLoop,
				want)
		}

		if tick == 15 {
			if err := second.Tick(pullOutput(8000)); err != nil {
				t.Fatal(err)
			}

			other, _ := second.GetChannelInstrument(0)
			if other == inst || !bytes.Equal(other.Inst.(*instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning]).InvertLoop, data.MODLoops[0][4:16]) {
				t.Fatal("players shared inverted sample data")
			}
		}
	}
}

func TestMODOneShot(t *testing.T) {
	for _, test := range []struct {
		channels, start int
		restart         byte
		firstEnd        int
	}{{4, 0, 0, 32}, {4, 4, 0, 16}, {8, 0, 0, 12}, {4, 0, 0x7f, 12}} {
		data := loopMOD(t, test.channels, test.restart, test.start, modfile.Channel{1, 0xac, 0x10, 0})
		sample := data.Instruments[0].Inst.(*instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning])
		for frame := range 72 {
			want := frame
			if frame >= test.firstEnd {
				want = test.start + (frame-test.firstEnd)%12
			}

			if got := loop.Tap(sample.SustainLoop, frame, 0, sample.Sample.Length()); got != want {
				t.Fatalf("%+v frame %d: got %d want %d",
					test,
					frame,
					got,
					want)
			}
		}
	}
}

func TestMODGlissando(t *testing.T) {
	data := loadedMOD(t, 4, []modfile.Channel{{1, 0xac, 0x1e, 0x31}, {0, 0xd6, 3, 6}, {0, 0, 3, 0}, {0, 0, 14, 0x30}, {0, 0, 3, 0}}, 0)
	player, err := machine.NewMachine(data, settings.UserSettings{})
	if err != nil {
		t.Fatal(err)
	}

	reader := player.(interface {
		GetChannelPeriod(index.Channel) (period.Amiga, error)
	})
	for tick, want := range []period.Amiga{
		856, 856, 856, 856, 856, 856,
		856, 808, 808, 808, 808, 762,
		796, 762, 762, 720, 720, 720,
		736, 736, 736, 736, 736, 736,
		736, 724, 712, 700, 688, 676,
	} {
		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		if got, err := reader.GetChannelPeriod(0); err != nil || got != want {
			t.Fatalf("tick %d: period %d want %d (%v)",
				tick,
				got,
				want,
				err)
		}
	}
}

func TestRawMODPeriods(t *testing.T) {
	data := loadedMOD(t, 4, []modfile.Channel{
		{1, 0xac, 0x10, 0}, {1, 0x9e, 0, 0}, {}, {0, 0, 1, 2}, {0, 0, 2, 4},
		{1, 0xac, 0, 0}, {1, 0x9e, 3, 32}, {1, 0x94, 0, 0}, {0, 0, 14, 0xc0},
	}, 0)
	data.InitialTempo = 2
	var rounded []mixing.StereoFrame
	for _, raw := range []bool{false, true} {
		user := settings.UserSettings{RawMODPeriods: raw}
		player, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		reader := player.(interface {
			GetChannelPeriod(index.Channel) (period.Amiga, error)
		})
		target := period.Amiga(404)
		if raw {
			target = 414
		}

		out := pullOutput(44100)
		for tick, want := range []period.Amiga{428, 428, target, target, target, target, target, target - 2, target - 2, target + 2, 428, 428, 428, target, 404, 404, 404, 404} {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			if got, err := reader.GetChannelPeriod(0); err != nil || got != 2*want {
				t.Fatalf("raw=%v tick %d: period %d/2, want %d (%v)",
					raw,
					tick,
					got,
					want,
					err)
			}

			if tick == 2 {
				if raw && slices.Equal(out.Stereo.Frames, rounded) {
					t.Fatal("off-table period did not affect rendered pitch")
				}

				rounded = slices.Clone(out.Stereo.Frames)
			}

			if (fmEnergy(out.Stereo.Frames) == 0) != (tick >= 16) {
				t.Fatalf("raw=%v tick %d: unexpected note cut state",
					raw,
					tick)
			}
		}

		native := s3mSequence([]sequenceCell{{inst: 1}}, false)
		native.Instruments[0].SampleRate = 22050
		native.Patterns[0][0].(s3mLayout.Row)[0].Note = 0x49
		player, err = machine.NewMachine(native, user)
		if err != nil {
			t.Fatal(err)
		}

		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		if got, err := player.(interface {
			GetChannelPeriod(index.Channel) (period.Amiga, error)
		}).GetChannelPeriod(0); err != nil || got != 385 {
			t.Fatalf("raw=%v native S3M: %d, %v",
				raw,
				got,
				err)
		}
	}
}

func TestMODPitchSlides(t *testing.T) {
	for _, code := range []byte{1, 2, 3} {
		for _, param := range []byte{2, 0xf1} {
			if code == 3 && param != 2 {
				continue
			}

			slide := modfile.Channel{0, 0, code, param}
			if code == 3 {
				slide[1] = 0xd6
			}

			data := loadedMOD(t, 4, []modfile.Channel{{1, 0xac, 0x10, 0}, slide, {0, 0, code, 0}, {0, 0, 5, 1}}, 0)
			player, err := machine.NewMachine(data, settings.UserSettings{})
			if err != nil {
				t.Fatal(err)
			}

			reader := player.(interface {
				GetChannelPeriod(index.Channel) (period.Amiga, error)
			})
			want := 428 * 2
			for tick := range 24 {
				if param == 0xf1 && tick > 7 {
					break
				}

				if err := player.Advance(); err != nil {
					t.Fatal(err)
				}

				got, err := reader.GetChannelPeriod(0)
				if tick >= 6 && tick%6 != 0 && (tick < 12 || code == 3) {
					if code == 2 {
						want += int(param) * 2
					} else {
						want -= int(param) * 2
					}
				}

				if err != nil || int(got) != want || want == 0 {
					t.Fatalf("%X%02X tick %d: period %d, %v want %d",
						code,
						param,
						tick,
						got,
						err,
						want)
				}
			}
		}
	}
}

func TestMODTempoTiming(t *testing.T) {
	for _, channels := range []int{4, 8} {
		for _, speed := range []byte{1, 6} {
			data := loadedMOD(t, channels, []modfile.Channel{{1, 0xac, 0x1f, speed}, {0, 0, 15, 100}, {}}, 0)
			if data.ChannelSettings[0].Memory.IsProTracker() != (channels == 4) {
				t.Fatalf("wrong MOD playback mode for %d channels",
					channels)
			}

			for tick, block := range renderSequence(t, data, int(speed)+3) {
				want := 160
				if tick > int(speed) || channels == 8 && tick == int(speed) {
					want = 200
				}

				if len(block) != want {
					t.Fatalf("%d channels speed %d tick %d: rendered %d frames, want %d",
						channels,
						speed,
						tick,
						len(block),
						want)
				}
			}
		}
	}
}

func TestMODInstrumentOnly(t *testing.T) {
	build := func(first, second, third modfile.Channel) *s3mLayout.Song {
		data := loadedMOD(t, 4, []modfile.Channel{first, second, third}, 0)
		other := *data.Instruments[0]
		other.Static.ID, other.Static.Volume = s3mChannel.InstID(2), 32
		other.Inst = &instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning]{Sample: sequenceSample(2), Loop: &loop.Normal{Settings: loop.Settings{End: 509}}}
		data.Instruments = append(data.Instruments[:1], &other)
		return data
	}

	for _, first := range []modfile.Channel{{}, {1, 0xac, 0x10, 0}} {
		data := build(first, modfile.Channel{0, 0, 0x20, 0}, modfile.Channel{1, 0xac, 0, 0})
		control := build(first, modfile.Channel{0, 0, 12, 32}, modfile.Channel{1, 0xac, 0x20, 0})
		got, want := renderSequence(t, data, 18), renderSequence(t, control, 18)
		for tick := range got {
			if !slices.Equal(got[tick], want[tick]) || tick >= 12 && got[tick][0][0] >= 0 {
				t.Fatalf("first=%v tick %d: got %v want %v",
					first,
					tick,
					got[tick][0],
					want[tick][0])
			}
		}
	}
}

func TestMODFractionalSwap(t *testing.T) {
	data := loadedMOD(t, 4, []modfile.Channel{{1, 0xac, 0x10, 0}, {0, 0, 0x20, 0}, {1, 0xac, 0, 0}}, 0)
	first := data.Instruments[0]
	first.SampleRate = 12000
	first.Inst = &instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning]{Sample: sequenceSample(1), SustainLoop: &loop.Normal{Settings: loop.Settings{Begin: 20, End: 224}}}
	second := *first
	second.Static.ID = s3mChannel.InstID(2)
	second.Inst = &instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning]{Sample: sequenceSample(2), SustainLoop: &loop.Normal{Settings: loop.Settings{Begin: 80, End: 480}}}
	data.Instruments = append(data.Instruments[:1], &second)
	blocks := renderSequence(t, data, 13)
	if blocks[6][5][0] <= 0 || blocks[6][6][0] >= 0 || !slices.Equal(blocks[6][6:], blocks[12][:154]) || !slices.Equal(blocks[7][:6], blocks[12][154:]) {
		t.Fatalf("before %v crossing %v restart %v",
			blocks[6][5],
			blocks[6][6],
			blocks[12][0])
	}
}

func TestMODStoppedSwap(t *testing.T) {
	data := loadedMOD(t, 4, []modfile.Channel{{1, 0xac, 0x10, 0}, {0, 0, 0x20, 0}, {1, 0xac, 0, 0}}, 0)
	first := data.Instruments[0]
	first.Inst = &instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning]{Sample: sequenceSample(1)}
	second := *first
	second.Static.ID = s3mChannel.InstID(2)
	second.Inst = &instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning]{Sample: sequenceSample(2), Loop: &loop.Normal{Settings: loop.Settings{Begin: 30, End: 60}}}
	data.Instruments = append(data.Instruments[:1], &second)
	blocks := renderSequence(t, data, 13)
	if blocks[5][0][0] <= 0 || blocks[5][159][0] >= blocks[5][0][0] || blocks[6][0][0] >= 0 || !slices.Equal(blocks[6], blocks[12]) {
		t.Fatalf("before %v revived %v retrigger %v",
			blocks[5][0],
			blocks[6][0],
			blocks[12][0])
	}
}

func TestMODSampleBoundary(t *testing.T) {
	for _, end := range []int{1000, 200} {
		data := loadedMOD(t, 4, []modfile.Channel{{1, 0xac, 0x10, 0}, {0, 0, 0x20, 0}, {1, 0xac, 0x10, 0}}, 0)
		first := data.Instruments[0]
		first.SampleRate = 8000
		first.Inst = &instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning]{Sample: pcm.NewSample(bytes.Repeat([]byte{96}, end), end, 1, pcm.SampleDataFormat8BitSigned), Loop: &loop.Normal{Settings: loop.Settings{Begin: 100, End: end}}}
		second := *first
		second.Static.ID, second.Static.Volume = s3mChannel.InstID(2), 32
		raw := bytes.Repeat([]byte{160}, 128)
		clear(raw[:8])
		second.Inst = &instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning]{Sample: pcm.NewSample(raw, 128, 1, pcm.SampleDataFormat8BitSigned), Loop: &loop.Normal{Settings: loop.Settings{Begin: 8, End: 128}}}
		data.Instruments = append(data.Instruments[:1], &second)
		blocks := renderSequence(t, data, 13)
		full := blocks[0][0][0]
		if full <= 0 || blocks[6][39][0] != full/2 || blocks[6][40][0] != -full/2 || blocks[11][159][0] != -full/2 || blocks[12][0][0] != full {
			t.Fatalf("end %d: full %v boundary %v/%v after %v retrigger %v",
				end,
				full,
				blocks[6][39],
				blocks[6][40],
				blocks[11][159],
				blocks[12][0])
		}
	}
}

func TestMODNoteConversion(t *testing.T) {
	periods := []uint16{428, 414, 416, 417, 404, 453, 441, 440, 214, 226, 221, 220, 0, 0xfff}
	want := []s3mfile.Note{0x40, 0x41, 0x41, 0x40, 0x41, 0x3b, 0x3b, 0x40, 0x50, 0x4b, 0x4b, 0x50, s3mfile.EmptyNote, s3mfile.EmptyNote}
	events := make([]modfile.Channel, len(periods))
	for row, value := range periods {
		events[row] = modfile.Channel{byte(value >> 8), byte(value), 0x10, 0}
	}

	data := loadedMOD(t, 4, events, 0)
	for row, expected := range want {
		event := data.Patterns[0][row].(s3mLayout.Row)[0]
		if event.Note != expected || event.Instrument != 1 {
			t.Fatalf("period %d: note %02x instrument %d, want %02x and 1",
				periods[row],
				event.Note,
				event.Instrument,
				expected)
		}
	}
}

func TestMODDelayedVolumeSlides(t *testing.T) {
	for _, test := range []struct {
		command byte
		param   byte
		levels  []int
	}{
		{14, 0xa3, []int{35, 35, 35, 35, 35, 35, 35, 35, 35}},
		{14, 0xb4, []int{28, 28, 28, 28, 28, 28, 28, 28, 28}},
		{10, 0x01, []int{32, 31, 30, 30, 29, 28, 28, 27, 26}},
	} {
		data := loadedMOD(t, 4, []modfile.Channel{{1, 0xac, 0x1c, 32}, {0, 0, test.command, test.param}}, 1)
		data.InitialTempo = 3
		for _, patternRow := range data.Patterns[0][:2] {
			row := patternRow.(s3mLayout.Row)
			row[0], row[1] = row[1], row[0]
		}

		data.Patterns[0][1].(s3mLayout.Row)[1] = s3mChannel.Data{What: s3mfile.PatternFlagCommand, Command: 'S' - '@', Info: 0xe2}
		checkS3MVolumes(t, data, fmt.Sprintf("%X%02X", test.command, test.param), append([]int{32, 32, 32}, test.levels...)...)
	}
}

func TestMODInstrumentAfterVibrato(t *testing.T) {
	data := loadedMODWithTuning(t, 4, []modfile.Channel{{1, 0xac, 0x10, 0}, {0, 0, 4, 0x47}, {0, 0, 0x10, 0}}, 0, 4)
	var user settings.UserSettings
	user.Reset()
	user.EnableNewNoteActions = true
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	reader := player.(interface {
		GetChannelPeriod(index.Channel) (period.Amiga, error)
	})
	out := pullOutput(44100)
	for tick := range 13 {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		if tick == 0 || tick == 12 {
			if got, err := reader.GetChannelPeriod(0); err != nil || got != 1664 {
				t.Fatalf("tick %d: tuned base period %d, want 1664 (%v)",
					tick,
					got,
					err)
			}
		}
	}
}

func TestTrackerTickFrames(t *testing.T) {
	for bpm, want := range map[int]int{45: 2450, 126: 875, 144: 765} {
		data := loadedMOD(t, 4, []modfile.Channel{{1, 0xac, 0x10, 0}}, 0)
		data.InitialBPM = bpm
		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(44100)
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		if got := len(out.Stereo.Frames); got != want {
			t.Fatalf("%d BPM: got %d frames, want %d",
				bpm,
				got,
				want)
		}
	}
}

func TestMODVolumeSlides(t *testing.T) {
	for _, test := range []struct {
		param byte
		level int
	}{{0xa2, 34}, {0xb2, 30}, {0xaf, 47}, {0xbf, 17}} {
		data := loadedMOD(t, 4, []modfile.Channel{{1, 0xac, 0x1c, 32}, {0, 0, 14, test.param}, {0, 0, 14, test.param & 0xf0}}, 0)
		levels := []int{32, 32, 32, 32, 32, 32}
		for range 12 {
			levels = append(levels, test.level)
		}

		checkS3MVolumes(t, data, fmt.Sprintf("E%02X", test.param), levels...)
	}

	for _, code := range []byte{10, 5, 6} {
		data := loadedMOD(t, 4, []modfile.Channel{{1, 0xac, 0x1c, 32}, {0, 0, code, 2}, {0, 0, code, 0}, {0, 0, code, 0x1f}}, 0)
		checkS3MVolumes(t, data, fmt.Sprintf("%Xxy", code), 32, 32, 32, 32, 32, 32, 32, 30, 28, 26, 24, 22, 22, 22, 22, 22, 22, 22, 22, 23, 24, 25, 26, 27)
	}
}

func TestMODConvertedTiming(t *testing.T) {
	for _, channels := range []int{4, 8} {
		for active := range channels {
			data := loadedMOD(t, channels, []modfile.Channel{{1, 0xac, 0x10, 0}}, active)
			inst := data.Instruments[0]
			payload := inst.Inst.(*instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning])
			if pos, wrapped := payload.SustainLoop.CalcPos(65542, 65544); !wrapped || pos != 65534 || inst.GetLength().Pos != 65544 {
				t.Fatalf("long MOD length %v loop at %d",
					inst.GetLength(),
					pos)
			}

			frame := renderSequence(t, data, 1)[0][0]
			left := active%4 == 0 || active%4 == 3
			if frame[0] == frame[1] || (frame[0] > frame[1]) != left {
				t.Fatalf("channel %d of %d: %v",
					active,
					channels,
					frame)
			}
		}
	}

	for _, param := range []byte{0x92, 0x90, 0xc0, 0xc2, 0xd2, 0xe2} {
		data := loadedMOD(t, 4, []modfile.Channel{{1, 0xac, 0x1e, param}}, 0)
		event := data.Patterns[0][0].(s3mLayout.Row)[0]
		if param>>4 == 9 {
			if event.Command != s3mChannel.MODRetriggerCommand || byte(event.Info) != param&15 {
				t.Fatalf("E%02X became %v",
					param,
					event)
			}
		} else if event.Command != 'S'-'@' || byte(event.Info) != param {
			t.Fatalf("E%02X became %v", param, event)
		}
	}
	checkRows(t, loadedMOD(t, 4, []modfile.Channel{{0, 0, 15, 3}, {0, 0, 15, 0}}, 0), 0, 0, 0, 1, 1, 1, 2, 2, 2, 3)
}

func TestMixerSampleEnd(t *testing.T) {
	for _, length := range []int{1, 159, 160, 161} {
		data := s3mSequence([]sequenceCell{{inst: 1}, {inst: 2}, {}}, false)
		inst := data.Instruments[0]
		inst.SampleRate = 8000
		inst.Inst = &instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning]{Sample: pcm.NewSample(bytes.Repeat([]byte{64}, length), length, 1, pcm.SampleDataFormat8BitSigned)}
		blocks := renderSequence(t, data, 7)
		want := blocks[0][0][0]
		for frame := range 960 {
			if frame >= length {
				want -= want / 256
			}

			if delta := blocks[frame/160][frame%160][0] - want; want <= 0 || delta < -1e-6 || delta > 1e-6 {
				t.Fatalf("length %d frame %d: delta %v want %v",
					length,
					frame,
					delta,
					want)
			}
		}

		clean := renderSequence(t, s3mSequence([]sequenceCell{{inst: 2}, {}}, false), 1)
		if !slices.Equal(blocks[6], clean[0]) {
			t.Fatal("voice reuse inherited end ramp")
		}
	}
}

func TestST3ShortRetrigger(t *testing.T) {
	for _, soundBlaster := range []bool{false, true} {
		for _, cut := range []bool{false, true} {
			for _, short := range []bool{false, true} {
				data := s3mSequence([]sequenceCell{{inst: 1}, {command: 'Q' - '@', param: 2}, {}}, false)
				profile := data.ChannelSettings[0].Memory.Shared
				profile.ST3, profile.SoundBlaster = true, soundBlaster
				if short {
					data.Instruments[0].Inst = &instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning]{Sample: sequenceSample(1)}
				}

				if cut {
					event := &data.Patterns[0][0].(s3mLayout.Row)[0]
					event.What |= s3mfile.PatternFlagCommand
					event.Command, event.Info = 'S'-'@', 0xc2
				}

				blocks := renderSequence(t, data, 12)
				restarted := false
				for _, block := range blocks[6:] {
					restarted = restarted || slices.Equal(block, blocks[0])
				}

				if blocks[0][0][0] == 0 || restarted != (!cut && (!short || !soundBlaster)) {
					t.Fatalf("SB=%v short=%v cut=%v restarted=%v",
						soundBlaster,
						short,
						cut,
						restarted)
				}
			}
		}
	}
}

func TestS3MLongRetrigger(t *testing.T) {
	control := renderSequence(t, s3mSequence([]sequenceCell{{inst: 1}}, false), 3)
	for _, interval := range []int{1, 3} {
		rows := make([]sequenceCell, 45)
		for row := range rows {
			rows[row].command = 'Q' - '@'
		}

		rows[0].inst, rows[0].param = 1, byte(interval)
		blocks := renderSequence(t, s3mSequence(rows, false), 264)
		for tick, block := range blocks {
			if !slices.Equal(block, control[tick%interval]) {
				t.Errorf("Q%02X tick %d: expected sample tick %d",
					interval,
					tick,
					tick%interval)
				break
			}
		}
	}
}

func TestTrackerRetriggers(t *testing.T) {
	for _, test := range []struct {
		format               string
		command, first, next byte
		restarts             []int
		halve                bool
	}{
		{"it", 'Q' - '@', 0x74, 0, []int{4, 8}, true},
		{"s3m", 'Q' - '@', 0x74, 0, []int{4, 8}, true},
		{"xm", 0x1b, 0x74, 0, []int{3, 7, 11}, true},
		{"xm", 0x1b, 0x74, 0x03, []int{3, 6, 9}, true},
		{"xm", 0x1b, 0x74, 0x70, []int{3, 7, 11}, true},
		{"it", 'Q' - '@', 0, 0, []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}, false},
		{"s3m", 'Q' - '@', 0, 0, []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}, false},
		{"xm", 0x1b, 0, 0, []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}, false},
		{"xm", 0xe, 0x92, 0x92, []int{2, 4, 8, 10}, false},
		{"xm", 0xe, 0x90, 0x90, []int{6}, false},
		{"xm", 0xe, 0xd0, 0xd2, []int{8}, false},
		{"mod", s3mChannel.MODRetriggerCommand, 2, 2, []int{2, 4, 6, 8, 10}, false},
		{"mod", s3mChannel.MODRetriggerCommand, 0, 0, nil, false},
	} {
		t.Run(test.format, func(t *testing.T) {
			control := renderSequence(t, trackerSequence(test.format, []sequenceCell{{inst: 1}, {}, {}}), 12)
			rows := []sequenceCell{{inst: 1, command: test.command, param: test.first}, {command: test.command, param: test.next}, {}}
			got := renderSequence(t, trackerSequence(test.format, rows), 12)
			start, shifts := 0, 0
			for tick, block := range got {
				if slices.Contains(test.restarts, tick) {
					start = tick
					if test.halve {
						shifts++
					}
				}

				for frame, want := range control[tick-start] {
					for shift := 0; shift < shifts; shift++ {
						want[0] *= 0.5
						want[1] *= 0.5
					}

					if block[frame] != want {
						t.Fatalf("%02X/%02X tick %d frame %d: got %v want %v",
							test.first,
							test.next,
							tick,
							frame,
							block[frame],
							want)
					}
				}
			}
		})
	}
}
