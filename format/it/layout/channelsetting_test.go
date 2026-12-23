package layout

import (
	"testing"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/format/it/channel"
	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/song"
)

type snapshotCells []song.ChannelData[itVolume.Volume]

func (cells snapshotCells) Len() int { return len(cells) }

func (cells snapshotCells) ForEach(fn func(index.Channel, song.ChannelData[itVolume.Volume]) (bool, error)) error {
	for slot, cell := range cells {
		if cont, err := fn(index.Channel(slot), cell); !cont || err != nil {
			return err
		}
	}

	return nil
}

func TestStringRowMIDI(t *testing.T) {
	const (
		panbrello  = 0x19
		midiMacro  = 0x1a
		smoothMIDI = 0x1c
		row        = StringRow[period.Hertz](`|... .. .. Y25|... .. .. Z25|... .. .. \25|... .. .. ...|... .. .. [25|` +
			`... .. .. Z00|... .. .. \00|... .. .. ZFF|... .. .. \FF|`)
	)

	want := []struct {
		command channel.Command
		effect  channel.EffectIT
	}{
		{panbrello, channel.Panbrello[period.Hertz](0x25)},
		{midiMacro, channel.MIDIMacro[period.Hertz](0x25)},
		{smoothMIDI, channel.SmoothMIDI[period.Hertz](0x25)},
		{0, nil},
		{0, nil},
		{midiMacro, channel.MIDIMacro[period.Hertz](0x00)},
		{smoothMIDI, channel.SmoothMIDI[period.Hertz](0x00)},
		{midiMacro, channel.MIDIMacro[period.Hertz](0xff)},
		{smoothMIDI, channel.SmoothMIDI[period.Hertz](0xff)},
	}

	visits := 0
	err := row.ForEach(func(ch index.Channel, data song.ChannelData[itVolume.Volume]) (bool, error) {
		if int(ch) != visits || visits >= len(want) {
			t.Fatalf("unexpected channel %d at visit %d",
				ch,
				visits)
		}

		cell := data.(channel.Data[period.Hertz])
		effect := channel.EffectFactory[period.Hertz](&channel.Memory{}, cell)
		if cell.Effect != want[ch].command || effect != want[ch].effect {
			t.Errorf("channel %d: got command %02X and effect %v, want %02X and %v",
				ch,
				cell.Effect,
				effect,
				want[ch].command,
				want[ch].effect)
		}

		visits++
		return true, nil
	})
	if err != nil || visits != len(want) {
		t.Fatalf("visited %d channels, want %d: %v",
			visits,
			len(want),
			err)
	}
}

func TestRowSnapshotCustomCells(t *testing.T) {
	note, err := StringRow[period.Linear]("").decodeChannel("C-4 01 .. ...")
	if err != nil {
		t.Fatal(err)
	}

	var missing *channel.Data[period.Linear]
	cells := snapshotCells{&note, missing, nil, channel.Data[period.Amiga]{}, note, note}
	track := Song[period.Linear]{ChannelSettings: make([]ChannelSetting, 5)}
	for slot := range track.ChannelSettings {
		track.ChannelSettings[slot].Enabled = true
	}

	snapshot := track.GetRowRenderStringer(cells, 5, false)
	want := "|" + note.ShortString() + "|...|...|...|" + note.ShortString() + "|"
	note = channel.Data[period.Linear]{}
	if got := snapshot.String(); got != want {
		t.Fatalf("got %q, want %q",
			got,
			want)
	}
}

func TestRowSnapshotVisibility(t *testing.T) {
	const cell = "C-4 01 .. ..."
	text := StringRow[period.Linear](cell + "|" + cell + "|" + cell + "|" + cell + "|")
	note, err := text.decodeChannel(cell)
	if err != nil {
		t.Fatal(err)
	}

	row := Row[period.Linear]{note, note, note, note}
	track := Song[period.Linear]{ChannelSettings: []ChannelSetting{
		{Enabled: true}, {Enabled: true, Muted: true}, {}, {Enabled: true},
	}}

	visits := 0
	err = song.ForEachRowChannel(row, func(ch index.Channel, data song.ChannelData[itVolume.Volume]) (bool, error) {
		if data != note || int(ch) != visits {
			t.Fatalf("unexpected public cell %d: %T", ch, data)
		}

		visits++
		return visits < 2, nil
	})
	if err != nil || visits != 2 {
		t.Fatalf("visits %d: %v",
			visits,
			err)
	}

	short := track.GetRowRenderStringer(row, 3, false)
	long := track.GetRowRenderStringer(row, 3, true)
	fromText := track.GetRowRenderStringer(text, 3, true)
	row[0] = channel.Data[period.Linear]{}
	track.ChannelSettings[0].Muted = true
	if short.String() != "|"+note.ShortString()+"|...|...|" || long.String() != fromText.String() {
		t.Fatalf("short %q, long %q, parsed %q",
			short,
			long,
			fromText)
	}
}

func TestITReplayVersions(t *testing.T) {
	data := &Song[period.Amiga]{ChannelSettings: make([]ChannelSetting, 1)}
	data.ChannelSettings[0].Memory.Shared = &channel.SharedMemory{IgnoreHighOffset: true, ExtendedFilterRange: true}
	inst := new(instrument.Instrument[period.Amiga, itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
	inst.Static.VolumeVariation = 32
	inst.Static.VoiceFilter.Name = "itresonant"
	data.Instruments = append(data.Instruments, inst)
	for _, test := range []struct {
		version                                    settings.Player
		high, swing, tempo, volume, macro, filters bool
	}{
		{settings.PlayerIT106, false, false, false, false, false, false},
		{settings.PlayerIT200, true, false, false, false, false, false},
		{settings.PlayerIT204, true, true, false, false, false, false},
		{settings.PlayerIT207, true, true, true, false, false, false},
		{settings.PlayerIT210, true, true, true, true, false, false},
		{settings.PlayerIT214P3, true, true, true, true, true, false},
		{settings.PlayerIT214P5, true, true, true, true, true, true},
	} {
		player := test.version.App().PrepareSong(data, &settings.UserSettings{}).(*Song[period.Amiga])
		mem := &player.ChannelSettings[0].Memory
		has := func(effect channel.Command, value channel.DataEffect) bool {
			return channel.EffectFactory[period.Amiga](mem, channel.Data[period.Amiga]{What: 8, Effect: effect, EffectParameter: value}) != nil
		}

		volume := channel.EffectFactory[period.Amiga](mem, channel.Data[period.Amiga]{What: 4, VolPan: 0x42})
		values := player.Instruments[0].Static
		if has('S'-'@', 0xa1) != test.high || (values.VolumeVariation != 0) != test.swing || has('T'-'@', 0x12) != test.tempo || !has('T'-'@', 125) || (volume != nil) != test.volume || has('Z'-'@', 32) != test.macro || (values.VoiceFilter.Name != "") != test.filters {
			t.Fatalf("%s: wrong replay behavior: %+v, volume effect %T",
				test.version,
				mem.Shared,
				volume)
		}
	}

	for _, test := range []struct {
		version                  settings.Player
		restart, multi, combined bool
	}{
		{settings.PlayerOpenMPT120, true, true, true},
		{settings.PlayerOpenMPT126, false, true, true},
		{settings.PlayerOpenMPT130, false, false, true},
		{settings.PlayerOpenMPT132, false, false, false},
	} {
		player := test.version.App().PrepareSong(data, &settings.UserSettings{}).(*Song[period.Amiga])
		shared := player.ChannelSettings[0].Memory.Shared
		if shared.RestartPortaSample != test.restart || shared.LegacyMultiSample != test.multi || shared.LegacyCombinedPorta != test.combined || !shared.ExtendedFilterRange {
			t.Fatalf("%s: wrong portamento rules: %+v",
				test.version,
				shared)
		}
	}

	if !data.ChannelSettings[0].Memory.Shared.IgnoreHighOffset || inst.Static.VolumeVariation != 32 || inst.Static.VoiceFilter.Name == "" || settings.PlayerOpenMPT.App().PrepareSong(data, &settings.UserSettings{}) != data {
		t.Fatal("player selection changed the original song")
	}
}

func TestChannelSettingGetters(t *testing.T) {
	cs := ChannelSetting{
		Enabled:          true,
		Muted:            false,
		OutputChannelNum: 2,
		InitialVolume:    itVolume.Volume(10),
		ChannelVolume:    itVolume.FineVolume(20),
		PanEnabled:       true,
		InitialPanning:   itPanning.Panning(0x10),
		Vol0OptEnabled:   true,
	}

	if !cs.IsEnabled() || cs.IsMuted() {
		t.Fatalf("expected enabled and unmuted")
	}
	if got := cs.GetOutputChannelNum(); got != 2 {
		t.Fatalf("unexpected output channel: %d", got)
	}
	if got := cs.GetInitialVolume(); got != 10 {
		t.Fatalf("unexpected initial volume: %d", got)
	}
	if got := cs.GetMixingVolume(); got != 20 {
		t.Fatalf("unexpected mixing volume: %d", got)
	}
	if got := cs.GetInitialPanning(); got != 0x10 {
		t.Fatalf("unexpected initial panning: %d", got)
	}
	if !cs.IsPanEnabled() {
		t.Fatalf("expected pan enabled")
	}
	vo := cs.GetVol0OptimizationSettings()
	if !vo.Enabled || vo.MaxRowsAt0 != 3 {
		t.Fatalf("unexpected vol0 optimization settings: %+v", vo)
	}
}

func TestChannelSettingDefaultPanningWhenDisabled(t *testing.T) {
	cs := ChannelSetting{PanEnabled: false, InitialPanning: itPanning.Panning(0x40)}
	if got := cs.GetInitialPanning(); got != itPanning.DefaultPanning {
		t.Fatalf("expected default panning when disabled, got %d", got)
	}
}

func TestChannelSettingFilterDefaults(t *testing.T) {
	cs := ChannelSetting{}
	if got := cs.GetDefaultFilterInfo(); got != (filter.Info{}) {
		t.Fatalf("expected empty filter info, got %+v", got)
	}
	if cs.IsDefaultFilterEnabled() {
		t.Fatalf("expected default filter disabled")
	}
}
