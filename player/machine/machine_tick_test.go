package machine

import (
	"errors"
	"testing"
	"time"

	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/output"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
	optional "github.com/heucuva/optional"
)

func TestTickRequiresSampler(t *testing.T) {
	m := machine[stubPeriod, stubGV, stubGV, stubGV, stubPan]{}

	if err := m.Tick(nil); err == nil {
		t.Fatal("expected error when sampler is nil")
	}
}

func TestPremixSamplerValidation(t *testing.T) {
	engine := premixFixture(0)
	for _, config := range [][2]int{{0, 2}, {-1, 1}, {44100, 0}, {44100, 3}, {44100, 5}} {
		out := sampler.NewSampler(config[0], config[1], 1, func(*output.PremixData) { t.Fatal("invalid premix emitted audio") })
		before, age := engine.GetPosition(), engine.age
		if err := engine.Tick(out); err == nil || errors.Is(err, song.ErrStopSong) || engine.GetPosition() != before || engine.age != age {
			t.Fatalf("tick with %v: %v, position %v, age %d",
				config,
				err,
				engine.GetPosition(),
				engine.age)
		}

		if err := engine.Render(out); err == nil {
			t.Fatalf("render accepted %v",
				config)
		}

		if drained, err := engine.DrainPremix(out); err == nil || drained {
			t.Fatalf("drain accepted %v",
				config)
		}
	}

	for _, channels := range []int{1, 2, 4} {
		if err := engine.Render(sampler.NewSampler(8000, channels, 1, nil)); err != nil {
			t.Fatalf("%d channels: %v",
				channels,
				err)
		}
	}
}

func TestRenderRequiresSampler(t *testing.T) {
	m := machine[stubPeriod, stubGV, stubGV, stubGV, stubPan]{}

	if err := m.Render(nil); err == nil {
		t.Fatal("expected error when sampler is nil")
	}
}

type rowEndFailure struct {
	doneVoice
	failure error
}

func (current *rowEndFailure) RowEnd() error { return current.failure }

func TestVoiceRowEndErrors(t *testing.T) {
	failure := errors.New("row end failed")
	for slot := range 2 {
		engine := premixFixture(1)
		engine.songData = seqSongData{}
		engine.voiceChannel(slot).StartVoice(&rowEndFailure{failure: failure}, nil)
		if err := engine.onRowEnd(); err != failure {
			t.Fatalf("slot %d: got %v, want %v",
				slot,
				err,
				failure)
		}
	}
}

func TestAdvanceStopsWhenSongStops(t *testing.T) {
	m := machine[stubPeriod, stubGV, stubGV, stubGV, stubPan]{
		songData: stubSongData{},
	}

	err := m.Advance()
	if !errors.Is(err, song.ErrStopSong) {
		t.Fatalf("expected song.ErrStopSong, got %v",
			err)
	}
}

func TestExtraTicksAndRepeats(t *testing.T) {
	m := machine[stubPeriod, stubGV, stubGV, stubGV, stubPan]{}

	if err := m.AddExtraTicks(2); err != nil {
		t.Fatalf("AddExtraTicks unexpected error: %v",
			err)
	}

	if m.extraTicks != 2 {
		t.Fatalf("expected extraTicks=2, got %d",
			m.extraTicks)
	}

	if err := m.RowRepeat(3); err != nil {
		t.Fatalf("RowRepeat unexpected error: %v",
			err)
	}

	if m.repeats != 3 {
		t.Fatalf("expected repeats=3, got %d",
			m.repeats)
	}

	if !m.consumeRepeat() {
		t.Fatal("expected consumeRepeat to report true")
	}

	if m.repeats != 2 {
		t.Fatalf("expected repeats decremented to 2, got %d",
			m.repeats)
	}

	if err := m.AddExtraTicks(-1); err == nil {
		t.Fatal("expected error for negative extra ticks")
	}

	if err := m.RowRepeat(-1); err == nil {
		t.Fatal("expected error for negative repeats")
	}
}

type seqSongData struct {
	stubSongData
	pat song.Pattern
}

func (s seqSongData) GetPatternByOrder(index.Order) (song.Pattern, error) { return s.pat, nil }
func (s seqSongData) GetPattern(index.Pattern) (song.Pattern, error)      { return s.pat, nil }
func (s seqSongData) GetOrderList() []index.Pattern                       { return []index.Pattern{0} }
func (s seqSongData) ForEachChannel(bool, func(index.Channel) (bool, error)) error {
	return nil
}
func (s seqSongData) GetRowRenderStringer(song.Row, int, bool) song.RowStringer {
	return stubRowStringer{s: "row"}
}

type snapshotSong struct {
	seqSongData
	calls int
	text  song.RowStringer
}

func (data *snapshotSong) GetRowRenderStringer(song.Row, int, bool) song.RowStringer {
	data.calls++
	return data.text
}

type rowTrace struct {
	changeRecorder
	text string
}

func (recorder *rowTrace) Trace(text string) { recorder.text = text }

func TestRowSnapshotPolicy(t *testing.T) {
	data := &snapshotSong{seqSongData: seqSongData{pat: song.Pattern{song.Row(0)}}, text: stubRowStringer{s: "row"}}
	player := machine[stubPeriod, stubGV, stubGV, stubGV, stubPan]{songData: data}
	if err := player.onRowStart(); err != nil || data.calls != 1 || player.rowStringer != data.text {
		t.Fatalf("default snapshot: calls %d, text %v, error %v",
			data.calls,
			player.rowStringer,
			err)
	}

	player.us.SkipRowText = true
	if err := player.onRowStart(); err != nil || data.calls != 1 || player.rowStringer != nil {
		t.Fatalf("unused snapshot: calls %d, text %v, error %v",
			data.calls,
			player.rowStringer,
			err)
	}

	var recorder rowTrace
	player.us.Tracer = &recorder
	if err := player.onRowStart(); err != nil || data.calls != 2 || recorder.text != "row" {
		t.Fatalf("traced snapshot: calls %d, trace %q, error %v",
			data.calls,
			recorder.text,
			err)
	}

	data.text = nil
	recorder.text = ""
	if err := player.onRowStart(); err != nil || data.calls != 3 || recorder.text != "" || player.rowStringer != nil {
		t.Fatalf("nil snapshot: calls %d, trace %q, error %v",
			data.calls,
			recorder.text,
			err)
	}
}

type stopSongData struct {
	stubSongData
}

func (stopSongData) ForEachChannel(bool, func(index.Channel) (bool, error)) error {
	return song.ErrStopSong
}

type playSongData struct {
	stubSongData
	pat song.Pattern
}

func (p playSongData) GetPatternByOrder(index.Order) (song.Pattern, error) { return p.pat, nil }
func (p playSongData) GetPattern(index.Pattern) (song.Pattern, error)      { return p.pat, nil }
func (p playSongData) GetOrderList() []index.Pattern                       { return []index.Pattern{0} }
func (p playSongData) ForEachChannel(bool, func(index.Channel) (bool, error)) error {
	return nil
}
func (p playSongData) GetRowRenderStringer(song.Row, int, bool) song.RowStringer {
	return stubRowStringer{s: "row"}
}
func (p playSongData) GetTickDuration(int) time.Duration { return time.Second }

func TestAdvanceProgressesRowsAndLoopsOrder(t *testing.T) {
	pat := song.Pattern{song.Row(0), song.Row(1)}
	m := machine[stubPeriod, stubGV, stubGV, stubGV, stubPan]{
		ticker:   ticker{},
		globals:  globals[stubGV]{tempo: 2},
		songData: seqSongData{pat: pat},
	}

	if err := initTick(&m.ticker, &m, tickerSettings{InitialOrder: 0, InitialRow: 0, SongLoopCount: -1}); err != nil {
		t.Fatalf("initTick error: %v", err)
	}

	for i, want := range []Position{
		{Row: 0, Tick: 0}, {Row: 0, Tick: 1},
		{Row: 1, Tick: 0}, {Row: 1, Tick: 1},
		{Row: 0, Tick: 0},
	} {
		if err := m.Advance(); err != nil {
			t.Fatalf("advance %d: %v", i+1, err)
		}

		if got := m.ticker.current; got != want {
			t.Fatalf("advance %d: got %+v, want %+v", i+1, got, want)
		}
	}
}

func TestAdvanceStopsOnSongLoopCountZero(t *testing.T) {
	pat := song.Pattern{song.Row(0)}
	m := machine[stubPeriod, stubGV, stubGV, stubGV, stubPan]{
		ticker:   ticker{},
		globals:  globals[stubGV]{tempo: 1},
		songData: seqSongData{pat: pat},
	}

	if err := initTick(&m.ticker, &m, tickerSettings{InitialOrder: 0, InitialRow: 0, SongLoopCount: 0, SongLoopStartingOrder: 0}); err != nil {
		t.Fatalf("initTick error: %v", err)
	}

	if err := m.Advance(); err != nil {
		t.Fatalf("only playable tick: %v", err)
	}

	if err := m.Advance(); !errors.Is(err, song.ErrStopSong) {
		t.Fatalf("expected ErrStopSong due to loop count, got %v", err)
	}
}

func TestAdvanceStopsAtPlayUntilPosition(t *testing.T) {
	pat := song.Pattern{song.Row(0), song.Row(1)}
	m := machine[stubPeriod, stubGV, stubGV, stubGV, stubPan]{
		ticker:   ticker{},
		globals:  globals[stubGV]{tempo: 1},
		songData: seqSongData{pat: pat},
	}

	playUntilOrder := optional.NewValue[index.Order](0)
	playUntilRow := optional.NewValue[index.Row](1)

	ts := tickerSettings{InitialOrder: 0, InitialRow: 0, SongLoopCount: -1, PlayUntilOrder: playUntilOrder, PlayUntilRow: playUntilRow}
	if err := initTick(&m.ticker, &m, ts); err != nil {
		t.Fatalf("initTick error: %v", err)
	}

	if err := m.Advance(); err != nil {
		t.Fatalf("tick before play-until position: %v", err)
	}
	if err := m.Advance(); !errors.Is(err, song.ErrStopSong) {
		t.Fatalf("expected ErrStopSong at play-until position, got %v", err)
	}
}

func TestTickStopsAtInitialPlayUntilPosition(t *testing.T) {
	for _, tempo := range []int{1, 6} {
		m := machine[stubPeriod, stubGV, stubGV, stubGV, stubPan]{
			globals: globals[stubGV]{
				tempo: tempo,
				bpm:   6,
				gv:    1,
				mv:    1,
			},
			ms: &settings.MachineSettings[stubPeriod, stubGV, stubGV, stubGV, stubPan]{PeriodConverter: stubPeriodCalc{}},
			songData: playSongData{
				pat: song.Pattern{song.Row(0), song.Row(1)},
			},
		}

		ts := tickerSettings{
			PlayUntilOrder: optional.NewValue[index.Order](0),
			PlayUntilRow:   optional.NewValue[index.Row](0),
		}

		if err := initTick(&m.ticker, &m, ts); err != nil {
			t.Fatal(err)
		}

		blocks := 0
		s := sampler.NewSampler(10, 2, 1, func(*output.PremixData) { blocks++ })
		if err := m.Tick(s); !errors.Is(err, song.ErrStopSong) || blocks != 0 {
			t.Errorf("tempo %d: expected ErrStopSong and zero blocks, got %v and %d blocks", tempo, err, blocks)
		}
	}
}

func TestTickPropagatesAdvanceStopWithoutRender(t *testing.T) {
	m := machine[stubPeriod, stubGV, stubGV, stubGV, stubPan]{
		songData: stopSongData{},
	}

	s := sampler.NewSampler(10, 2, 1, nil)

	if err := m.Tick(s); !errors.Is(err, song.ErrStopSong) {
		t.Fatalf("expected ErrStopSong from Advance, got %v", err)
	}
}

func TestTickRendersWhenSequencingContinues(t *testing.T) {
	pat := song.Pattern{song.Row(0), song.Row(1)}
	m := machine[stubPeriod, stubGV, stubGV, stubGV, stubPan]{
		globals:  globals[stubGV]{tempo: 2, bpm: 6, gv: stubGV(1), mv: 1},
		ms:       &settings.MachineSettings[stubPeriod, stubGV, stubGV, stubGV, stubPan]{PeriodConverter: stubPeriodCalc{}},
		songData: playSongData{pat: pat},
	}

	called := 0
	s := sampler.NewSampler(10, 2, 1, func(*output.PremixData) {
		called++
	})

	if err := m.Tick(s); err != nil {
		t.Fatalf("unexpected error from Tick: %v",
			err)
	}
	if called != 1 {
		t.Fatalf("expected OnGenerate to be called once, got %d",
			called)
	}
}

func TestTickRendersWithNilOnGenerate(t *testing.T) {
	pat := song.Pattern{song.Row(0)}
	m := machine[stubPeriod, stubGV, stubGV, stubGV, stubPan]{
		globals:  globals[stubGV]{tempo: 1, bpm: 6, gv: stubGV(1), mv: 1},
		ms:       &settings.MachineSettings[stubPeriod, stubGV, stubGV, stubGV, stubPan]{PeriodConverter: stubPeriodCalc{}},
		songData: playSongData{pat: pat},
	}

	if err := initTick(&m.ticker, &m, tickerSettings{}); err != nil {
		t.Fatal(err)
	}

	s := sampler.NewSampler(10, 2, 1, nil)

	if err := m.Tick(s); err != nil {
		t.Fatalf("unexpected error from Tick with nil OnGenerate: %v",
			err)
	}

	if err := m.Tick(s); !errors.Is(err, song.ErrStopSong) {
		t.Fatalf("expected stop after one playable tick, got %v",
			err)
	}
}

func TestAdvanceSeparatesSequencingFromRendering(t *testing.T) {
	pat := song.Pattern{song.Row(0), song.Row(1)}
	m := machine[stubPeriod, stubGV, stubGV, stubGV, stubPan]{
		globals:  globals[stubGV]{tempo: 2},
		songData: seqSongData{pat: pat},
	}

	ch := render.Channel[stubPeriod]{}
	voice := &doneVoice{}
	ch.StartVoice(voice, nil)
	m.actualOutputs = []render.Channel[stubPeriod]{ch}

	if err := initTick(&m.ticker, &m, tickerSettings{InitialOrder: 0, InitialRow: 0, SongLoopCount: -1}); err != nil {
		t.Fatalf("initTick error: %v", err)
	}

	if err := m.Advance(); err != nil {
		t.Fatalf("Advance error: %v", err)
	}

	if voice.ticked != 0 {
		t.Fatalf("expected no rendering during sequencing-only Advance, got %d voice ticks", voice.ticked)
	}

	if m.ticker.current.Tick != 0 || m.ticker.current.Row != 0 || m.ticker.current.Order != 0 {
		t.Fatalf("unexpected sequencing state: %+v", m.ticker.current)
	}
}

func TestRenderDoesNotAdvanceSequencer(t *testing.T) {
	m := machine[stubPeriod, stubGV, stubGV, stubGV, stubPan]{
		globals:  globals[stubGV]{tempo: 2, bpm: 6, gv: stubGV(1), mv: 0.5},
		songData: stubSongData{},
	}
	m.ticker.current = Position{Order: 2, Row: 3, Tick: 4}
	m.age = 7

	s := sampler.NewSampler(10, 2, 1, nil)

	prev := m.ticker.current
	if err := m.Render(s); err != nil {
		t.Fatalf("Render error: %v", err)
	}

	if m.age != 7 {
		t.Fatalf("expected age to remain unchanged, got %d", m.age)
	}
	if m.ticker.current != prev {
		t.Fatalf("expected sequencing position unchanged, got %+v", m.ticker.current)
	}
}
