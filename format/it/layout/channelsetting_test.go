package layout

import (
	"testing"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/format/it/channel"
	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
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
