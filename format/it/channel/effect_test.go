package channel

import (
	"slices"
	"testing"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/instruction"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/pcm"
)

type slideMachine[TPeriod period.Period] struct {
	machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]
	mem    Memory
	tick   int
	pitch  period.Delta
	volume float32
}

func (m *slideMachine[TPeriod]) GetChannelMemory(ch index.Channel) (song.ChannelMemory, error) {
	return &m.mem, nil
}

func (m *slideMachine[TPeriod]) DoChannelPortaUp(ch index.Channel, delta period.Delta) error {
	m.pitch += delta
	return nil
}

func (m *slideMachine[TPeriod]) DoChannelPortaDown(ch index.Channel, delta period.Delta) error {
	m.pitch -= delta
	return nil
}

func (m *slideMachine[TPeriod]) DoChannelPortaToNote(ch index.Channel, delta period.Delta) error {
	m.pitch += delta
	return nil
}

func (m *slideMachine[TPeriod]) SlideChannelVolume(ch index.Channel, factor, add float32) error {
	m.volume = m.volume*factor + add
	return nil
}

func (m *slideMachine[TPeriod]) DoInstructionTick(ch index.Channel, effect instruction.Instruction) error {
	if _, vibrato := effect.(Vibrato[TPeriod]); vibrato {
		return nil
	}

	return effect.(interface {
		Tick(index.Channel, machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning], int) error
	}).Tick(ch, m, m.tick)
}

type macroMachine struct {
	slideMachine[period.Linear]
	channels  [2]Memory
	changes   [][3]byte
	messages  []string
	params    []int
	ticksLeft int
}

func (m *macroMachine) TicksLeftOnRow() int {
	return m.ticksLeft
}

func (m *macroMachine) GetChannelMemory(ch index.Channel) (song.ChannelMemory, error) {
	return &m.channels[ch], nil
}

func (m *macroMachine) SetChannelITFilter(ch index.Channel, cutoff, resonance uint8, extended bool) error {
	m.changes = append(m.changes, [3]byte{byte(ch), cutoff, resonance})
	return nil
}

func (m *macroMachine) SendChannelMIDI(ch index.Channel, message []byte) error {
	m.messages = append(m.messages, string(message))
	return nil
}

func (m *macroMachine) SetChannelPluginParameter(ch index.Channel, parameter int, value float32) error {
	m.params = append(m.params, parameter)
	return nil
}

func TestITMacroDisplay(t *testing.T) {
	const smoothMIDI = 0x1c

	for _, test := range []struct {
		command   Command
		parameter DataEffect
		want      string
	}{
		{smoothMIDI, 0x00, `... .. .. \00`},
		{smoothMIDI, 0x25, `... .. .. \25`},
		{smoothMIDI, 0xaf, `... .. .. \AF`},
		{0x1a, 0x25, "... .. .. Z25"},
		{0x00, 0x00, "... .. .. ..."},
		{0x1b, 0x25, "... .. .. ?25"},
	} {
		cell := Data[period.Hertz]{What: itfile.ChannelDataFlagCommand, Effect: test.command, EffectParameter: test.parameter}
		if got := cell.String(); got != test.want {
			t.Errorf("command %02X: got %q, want %q",
				test.command,
				got,
				test.want)
		}
	}
}

func TestITMacroSysEx(t *testing.T) {
	var player macroMachine
	var table MacroTable
	copy(table.Parameterized[0][:], "B001z02zF04110421240007Fzs")
	copy(table.Parameterized[1][:], "F04110004212010203sF7F07DhF7")
	copy(table.Fixed[0][:], "F0F00020F0F08140F0F1027FF07D01")
	copy(table.Fixed[1][:], "F0F1")
	for _, test := range [][2]byte{
		{0, 3},
		{1, 4},
		{0, 128},
		{0, 129},
	} {
		if err := table.Apply(&player, 1, test[0], test[1], false); err != nil {
			t.Fatal(err)
		}
	}

	want := []string{"\xb0\x01\x03", "\xb0\x02\x03", "\xf0\x41\x10\x42\x12\x40\x00\x7f\x03\x3e\xf7", "\xf0\x41\x10\x00\x42\x12\x01\x02\x03\x7a\xf7", "\xf0\x7d\x01\xf7", "\xf0\x7d\x01\xf7"}
	if !slices.Equal(player.messages, want) || !slices.Equal(player.changes, [][3]byte{{1, 0xa0, 0}}) || !slices.Equal(player.params, []int{1, 130}) {
		t.Fatalf("messages %q filters %v parameters %v",
			player.messages,
			player.changes,
			player.params)
	}
}

func TestITMacroSmoothCutoff(t *testing.T) {
	for _, embedded := range []bool{false, true} {
		var player macroMachine
		shared := &SharedMemory{}
		if embedded {
			shared.Macros = &MacroTable{}
			copy(shared.Macros.Parameterized[0][:], "F0F000z")
		}

		player.channels[0].Shared = shared
		if err := MIDIMacro[period.Linear](0).Tick(0, &player, 0); err != nil {
			t.Fatal(err)
		}

		for tick := range 3 {
			player.ticksLeft = 3 - tick
			if err := SmoothMIDI[period.Linear](100).Tick(0, &player, tick); err != nil {
				t.Fatal(err)
			}
		}

		want := [][3]byte{
			{0, 128, 0},
			{0, 161, 0},
			{0, 194, 0},
			{0, 228, 0},
		}

		if !slices.Equal(player.changes, want) {
			t.Fatalf("embedded %t: got %v, want %v",
				embedded,
				player.changes,
				want)
		}
	}
}

func TestITMacroSelection(t *testing.T) {
	for _, embedded := range []bool{false, true} {
		var shared SharedMemory
		if embedded {
			shared.Macros = &MacroTable{}
			copy(shared.Macros.Parameterized[1][:], "F0 F0 01 z F0F00020")
			copy(shared.Macros.Fixed[0][:], "F0F00031")
			copy(shared.Macros.Fixed[127][:], "F0F00121")
		}

		var player macroMachine
		player.channels[0].Shared, player.channels[1].Shared = &shared, &shared
		if err := SetActiveMacro[period.Linear](0xf1).RowStart(1, &player); err != nil {
			t.Fatal(err)
		}

		for _, param := range []byte{0x7f, 0x80, 0x8f, 0x90, 0xff} {
			for channel := range 2 {
				for tick := range 3 {
					if err := MIDIMacro[period.Linear](param).Tick(index.Channel(channel), &player, tick); err != nil {
						t.Fatal(err)
					}
				}
			}
		}

		want := [][3]byte{{0, 255, 0}, {0, 0, 128}, {1, 0, 128}, {0, 0, 248}, {1, 0, 248}}
		if embedded {
			want = [][3]byte{{1, 0, 255}, {1, 160, 0}, {0, 177, 0}, {1, 177, 0}, {0, 0, 161}, {1, 0, 161}}
		}

		if !slices.Equal(player.changes, want) {
			t.Fatalf("embedded %t: got %v, want %v",
				embedded,
				player.changes,
				want)
		}
	}
}

func TestITDelayedVolumeSlides(t *testing.T) {
	for _, test := range []struct {
		delay  NoteDelay[period.Hertz]
		column uint8
		want   [6]float32
	}{
		{0xd0, 0x67, [6]float32{0, 0, -8, -16, -24, -32}},
		{0xd1, 0x67, [6]float32{0, 0, -8, -16, -24, -32}},
		{0xd2, 0x57, [6]float32{0, 0, 0, 2, 4, 6}},
		{0xd2, 0x4d, [6]float32{0, 0, -2, -2, -2, -2}},
		{0xd6, 0x44, [6]float32{}},
	} {
		mix := &slideMachine[period.Hertz]{mem: Memory{Shared: &SharedMemory{}}}
		effect := VolEff[period.Hertz]{eff: test.delay}
		effect.Effects = []EffectIT{volPanEffectFactory[period.Hertz](&mix.mem, test.column), test.delay}
		for tick, want := range test.want {
			if err := effect.Tick(0, mix, tick); err != nil || mix.volume != want {
				t.Fatalf("%v column %02x tick %d: volume %v, want %v (%v)",
					test.delay,
					test.column,
					tick,
					mix.volume,
					want,
					err)
			}
		}
	}
}

func TestITSlideTiming(t *testing.T) {
	t.Run("linear", testITSlideTiming[period.Linear])
	t.Run("amiga", testITSlideTiming[period.Amiga])
}

func testITSlideTiming[TPeriod period.Period](t *testing.T) {
	for _, old := range []bool{false, true} {
		mix := &slideMachine[TPeriod]{mem: Memory{Shared: &SharedMemory{OldEffectMode: old}}}
		for _, row := range []struct {
			command            byte
			value              DataEffect
			pitch0, pitchLater period.Delta
			vol0, volLater     float32
		}{
			{'F', 0xf1, 4, 0, 0, 0},
			{'E', 0xf1, -4, 0, 0, 0},
			{'E', 4, 0, -16, 0, 0},
			{'F', 0, 0, 16, 0, 0},
			{'G', 2, 0, 8, 0, 0},
			{'L', 0x10, 0, 8, 0, 1},
			{'K', 2, 0, 0, 0, -2},
			{'D', 0x0f, 0, 0, -15, -15},
			{'D', 0xf0, 0, 0, 15, 15},
			{'D', 0x1f, 0, 0, 1, 0},
			{'D', 0xf2, 0, 0, -2, 0},
			{'D', 0xff, 0, 0, 15, 0},
			{'D', 0x40, 0, 0, 0, 4},
			{0, 0x44, 0, 0, 3, 0},
			{0, 0x4d, 0, 0, -2, 0},
			{0, 0x41, 0, 0, 2, 0},
			{'D', 0, 0, 0, 0, 4},
			{0, 0x57, 0, 0, 0, 2},
			{0, 0x60, 0, 0, 0, -1},
			{0, 0x6a, 0, -16, 0, 0},
			{0, 0x74, 0, 16, 0, 0},
			{0, 0xc2, 0, 4, 0, 0},
		} {
			var effect EffectIT
			if row.command == 0 {
				effect = volPanEffectFactory[TPeriod](&mix.mem, uint8(row.value))
			} else {
				effect = standardEffectFactory(&mix.mem, Data[TPeriod]{Effect: Command(row.command - '@'), EffectParameter: row.value})
			}

			for tick := range 6 {
				mix.tick, mix.pitch, mix.volume = tick, 0, 0
				if err := mix.DoInstructionTick(0, effect); err != nil {
					t.Fatal(err)
				}

				pitch, vol := row.pitchLater, row.volLater
				if tick == 0 {
					pitch, vol = row.pitch0, row.vol0
				}

				if mix.pitch != pitch || mix.volume != vol {
					t.Fatalf("%c%02X old=%v tick %d: pitch %v volume %v; want %v %v",
						row.command,
						row.value,
						old,
						tick,
						mix.pitch,
						mix.volume,
						pitch,
						vol)
				}
			}
		}
	}
}

type effectMachine struct {
	machine.Machine[period.Amiga, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]
	channel, global itVolume.FineVolume
	memory          [2]Memory
	pan             itPanning.Panning
	bpm             int
	pos             sampling.Pos
	inst            *instrument.Instrument[period.Amiga, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]
}

func (m *effectMachine) GetChannelInstrument(ch index.Channel) (*instrument.Instrument[period.Amiga, itVolume.FineVolume, itVolume.Volume, itPanning.Panning], error) {
	return m.inst, nil
}

func TestITTremorWithoutSample(t *testing.T) {
	mix := &effectMachine{}
	mix.memory[0].Shared = &SharedMemory{}
	for tick := 0; tick < 2; tick++ {
		if tick == 1 {
			mix.inst = &instrument.Instrument[period.Amiga, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{
				Inst: &instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{Sample: pcm.NewSampleNative(nil, 0, 1)},
			}
		}

		if err := Tremor[period.Amiga](0x23).Tick(0, mix, tick); err != nil {
			t.Fatal(err)
		}
	}

	if mix.memory[0].tremorRemaining != 0 || !mix.memory[0].TremorMem().IsActive() {
		t.Fatal("tremor advanced without a playable sample")
	}
}

func (m *effectMachine) SetBPM(value int) error {
	m.bpm = value
	return nil
}

func (m *effectMachine) SlideBPM(delta int) error {
	m.bpm += delta
	return nil
}

func (m *effectMachine) SetChannelPos(ch index.Channel, pos sampling.Pos) error {
	m.pos = pos
	return nil
}

func TestITTempoRecall(t *testing.T) {
	mix := &effectMachine{bpm: 100}
	for _, row := range []struct {
		ch          index.Channel
		param       byte
		first, last int
	}{
		{0, 0x12, 100, 110},
		{0, 0, 110, 120},
		{0, 3, 120, 105},
		{0, 0, 105, 90},
		{0, 0x7d, 125, 125},
		{1, 0x78, 120, 120},
		{0, 0, 125, 125},
		{1, 0, 120, 120},
	} {
		for tick := 0; tick < 6; tick++ {
			if err := SetTempo[period.Amiga](row.param).Tick(row.ch, mix, tick); err != nil {
				t.Fatal(err)
			}

			if tick == 0 && mix.bpm != row.first || tick == 5 && mix.bpm != row.last {
				t.Fatalf("T%02X tick %d: bpm=%d, want first %d last %d",
					row.param,
					tick,
					mix.bpm,
					row.first,
					row.last)
			}
		}
	}
}

func TestITSpecialRecallAndOffset(t *testing.T) {
	mix := &effectMachine{}
	shared := &SharedMemory{ResetMemoryAtStartOfOrder0: true}
	mix.memory[0].Shared, mix.memory[1].Shared = shared, shared
	special := func(ch index.Channel, param DataEffect) EffectIT {
		return standardEffectFactory(&mix.memory[ch], Data[period.Amiga]{Effect: 'S' - '@', EffectParameter: param})
	}

	special(0, 0x87)
	special(1, 0xd2)
	if special(0, 0) != SetCoarsePanPosition[period.Amiga](0x87) || special(1, 0) != NoteDelay[period.Amiga](0xd2) {
		t.Fatal("S00 did not recall the channel-local special command")
	}

	shared.IgnoreHighOffset = true
	if special(0, 0xa1) != nil || special(0, 0) != SetCoarsePanPosition[period.Amiga](0x87) {
		t.Fatal("legacy SA1 changed special command memory")
	}

	shared.IgnoreHighOffset = false
	for _, row := range []struct {
		high, low DataEffect
		want      int
	}{
		{0xa1, 2, 0x10200},
		{0, 0, 0x10200},
		{0xa0, 0, 0x200},
	} {
		if row.high != 0 {
			if err := special(0, row.high).(HighOffset[period.Amiga]).RowStart(0, mix); err != nil {
				t.Fatal(err)
			}
		}

		mix.pos = sampling.Pos{}
		if err := SampleOffset[period.Amiga](row.low).RowStart(0, mix); err != nil {
			t.Fatal(err)
		}

		if mix.pos.Pos != row.want {
			t.Fatalf("S%02X O%02X position %#x, want %#x",
				row.high,
				row.low,
				mix.pos.Pos,
				row.want)
		}
	}

	mix.memory[0].StartOrder0()
	if special(0, 0) != nil {
		t.Fatal("S00 retained memory after reset")
	}
}

func (m *effectMachine) SetChannelPan(ch index.Channel, value itPanning.Panning) error {
	m.pan = value
	return nil
}

func TestITPanCommands(t *testing.T) {
	for _, test := range []struct {
		column byte
		direct itPanning.Panning
	}{
		{128, 0},
		{160, 128},
		{192, 256},
	} {
		got := volPanEffectFactory[period.Amiga](&Memory{}, test.column)
		if got != SetPanPosition[period.Amiga](test.direct) {
			t.Fatalf("column %d: got %v, want X%02X",
				test.column,
				got,
				test.direct)
		}
	}

	for _, test := range []struct {
		coarse byte
		want   itPanning.Panning
	}{
		{0x80, 0},
		{0x87, 120},
		{0x88, 137},
		{0x8f, 256},
	} {
		coarse := &effectMachine{pan: 42}
		if err := SetCoarsePanPosition[period.Amiga](test.coarse).RowStart(0, coarse); err != nil {
			t.Fatal(err)
		}

		if coarse.pan != test.want {
			t.Fatalf("S%02X: got %d, want %d",
				test.coarse,
				coarse.pan,
				test.want)
		}
	}
	direct := &effectMachine{}
	if err := SetPanPosition[period.Amiga](0xff).RowStart(0, direct); err != nil || direct.pan != 255 || direct.pan.ToPosition() == itPanning.FromPan64(64).ToPosition() {
		t.Fatalf("XFF should be one step short of full right: %d (%v)",
			direct.pan,
			err)
	}
}

func (m *effectMachine) GetChannelMemory(ch index.Channel) (song.ChannelMemory, error) {
	return &m.memory[ch], nil
}

func (m *effectMachine) SlideChannelMixingVolume(ch index.Channel, multiplier, add float32) error {
	m.channel = m.channel.FMA(multiplier, add)
	return nil
}

func (m *effectMachine) SlideGlobalVolume(multiplier, add float32) error {
	m.global = m.global.FMA(multiplier, add)
	return nil
}

func TestITMixSlides(t *testing.T) {
	mix := &effectMachine{channel: 64, global: 64}
	for _, row := range []struct {
		channel, global byte
		first, last     [2]itVolume.FineVolume
	}{
		{0x10, 0xf2, [2]itVolume.FineVolume{64, 62}, [2]itVolume.FineVolume{74, 62}},
		{0, 0, [2]itVolume.FineVolume{74, 60}, [2]itVolume.FineVolume{84, 60}},
		{0x1f, 0x03, [2]itVolume.FineVolume{86, 60}, [2]itVolume.FineVolume{86, 45}},
		{0, 0, [2]itVolume.FineVolume{88, 45}, [2]itVolume.FineVolume{88, 30}},
		{0xf3, 0x20, [2]itVolume.FineVolume{82, 30}, [2]itVolume.FineVolume{82, 40}},
		{0x02, 0x3f, [2]itVolume.FineVolume{82, 43}, [2]itVolume.FineVolume{62, 43}},
		{0x12, 0x34, [2]itVolume.FineVolume{62, 43}, [2]itVolume.FineVolume{62, 43}},
		{0xf0, 0x0f, [2]itVolume.FineVolume{62, 43}, [2]itVolume.FineVolume{128, 0}},
	} {
		for tick := 0; tick < 6; tick++ {
			if err := ChannelVolumeSlide[period.Amiga](row.channel).Tick(0, mix, tick); err != nil {
				t.Fatal(err)
			}

			if err := GlobalVolumeSlide[period.Amiga](row.global).Tick(0, mix, tick); err != nil {
				t.Fatal(err)
			}

			got := [2]itVolume.FineVolume{mix.channel, mix.global}
			if tick == 0 && got != row.first || tick == 5 && got != row.last {
				t.Fatalf("N%02X W%02X tick %d: got %v, want first %v last %v",
					row.channel,
					row.global,
					tick,
					got,
					row.first,
					row.last)
			}
		}
	}
}

func (m *effectMachine) SetChannelMixingVolume(ch index.Channel, value itVolume.FineVolume) error {
	m.channel = value
	return nil
}

func (m *effectMachine) SetGlobalVolume(value itVolume.FineVolume) error {
	m.global = value
	return nil
}

func TestITVolumeCommands(t *testing.T) {
	for _, test := range []struct {
		channel, global byte
		want            itVolume.FineVolume
	}{
		{0, 0, 0},
		{0x20, 0x40, 64},
		{0x40, 0x80, 128},
		{0x41, 0x81, 17},
		{0xff, 0xff, 17},
	} {
		mix := &effectMachine{channel: 17, global: 17}
		if err := SetChannelVolume[period.Amiga](test.channel).RowStart(0, mix); err != nil {
			t.Fatal(err)
		}

		if mix.channel != test.want || mix.global != 17 {
			t.Fatalf("M%02X: channel=%d global=%d, want %d/17",
				test.channel,
				mix.channel,
				mix.global,
				test.want)
		}

		mix.channel = 17
		if err := SetGlobalVolume[period.Amiga](test.global).RowStart(0, mix); err != nil {
			t.Fatal(err)
		}

		if mix.global != test.want || mix.channel != 17 {
			t.Fatalf("V%02X: global=%d channel=%d, want %d/17",
				test.global,
				mix.global,
				mix.channel,
				test.want)
		}
	}
}
