package machine

import (
	"errors"

	"github.com/heucuva/optional"

	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/song"
)

type ticker struct {
	settings     tickerSettings
	mode         PatternLoopMode
	patternStart index.Row
	current      Position
	resetSubsong func() error
	initial      bool
	next         struct {
		loop  optional.Value[index.Row]
		row   optional.Value[tickerRowBreak]
		order optional.Value[index.Order]
	}
	songLoop struct {
		current int
		visited [][4]uint64
		active  map[loopVisit]struct{}
	}
}

type loopVisit struct {
	order index.Order
	row   index.Row
	loops string
}

func (t *ticker) visit(order index.Order, row index.Row, loops []byte, restart bool) error {
	if t.settings.SongLoopCount < 0 {
		return nil
	}

	word := &t.songLoop.visited[order][row/64]
	mask := uint64(1) << (row % 64)
	visited := *word&mask != 0
	var key loopVisit
	if len(loops) != 0 {
		key = loopVisit{order, row, string(loops)}
		if t.songLoop.active == nil {
			t.songLoop.active = make(map[loopVisit]struct{})
		}
		_, visited = t.songLoop.active[key]
	}

	if restart || visited {
		if t.songLoop.current >= t.settings.SongLoopCount {
			return song.ErrStopSong
		}

		t.songLoop.current++
		clear(t.songLoop.visited)
		clear(t.songLoop.active)
	}

	if len(loops) != 0 {
		t.songLoop.active[key] = struct{}{}
	} else {
		*word |= mask
	}

	return nil
}

type tickerRowBreak struct {
	row        index.Row
	breakOrder bool
}

type tickerSettings struct {
	InitialOrder          index.Order
	InitialRow            index.Row
	SongLoopStartingOrder index.Order
	SongLoopCount         int
	PlayUntilOrder        optional.Value[index.Order]
	PlayUntilRow          optional.Value[index.Row]
}

func initTick[TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning](t *ticker, m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], settings tickerSettings) error {
	t.settings = settings
	if len(m.channels) > 0 {
		if policy, ok := m.channels[0].memory.(interface{ PatternLoopPolicy() PatternLoopMode }); ok {
			t.mode = policy.PatternLoopPolicy()
		}
	}

	if settings.SongLoopCount >= 0 {
		t.songLoop.visited = make([][4]uint64, len(m.songData.GetOrderList()))
	}

	t.initial = true
	t.current.Tick = 0
	t.current.Row = 0
	t.current.Order = 0
	t.next.row.Set(tickerRowBreak{
		row:        settings.InitialRow,
		breakOrder: false,
	})
	t.next.order.Set(settings.InitialOrder)

	nextRow, nextOrder, err := advanceRowOrder(t, m)
	if err != nil {
		return err
	}

	if row, set := nextRow.Get(); set {
		t.current.Row = row
	}
	if order, set := nextOrder.Get(); set {
		t.current.Order = order
	}

	if settings.SongLoopCount == 0 && t.current.Order != 0 {
		if sequence, ok := m.songData.(interface {
			VisitBefore(index.Order, index.Row, func(index.Order, index.Row) bool)
		}); ok {
			sequence.VisitBefore(t.current.Order, t.current.Row, func(order index.Order, row index.Row) bool {
				return t.visit(order, row, nil, false) == nil
			})
		}
	}

	m.us.SetTracingTick(t.current.Order, t.current.Row, t.current.Tick)

	if err := m.onOrderStart(); err != nil {
		return err
	}

	return m.onRowStart()
}

func (t *ticker) atPlayUntilPosition() bool {
	order, hasOrder := t.settings.PlayUntilOrder.Get()
	row, hasRow := t.settings.PlayUntilRow.Get()
	return (hasOrder || hasRow) &&
		(!hasOrder || order == t.current.Order) &&
		(!hasRow || row == t.current.Row)
}

func (t *ticker) nextSubsong(data song.Data) (index.Order, error) {
	for candidate := range min(256, len(t.songLoop.visited)) {
		if t.songLoop.visited[candidate] != [4]uint64{} {
			continue
		}

		order := index.Order(candidate)
		pattern, err := data.GetPatternByOrder(order)
		if errors.Is(err, index.ErrNextPattern) || errors.Is(err, song.ErrStopSong) {
			continue
		}

		if err != nil {
			return 0, err
		}

		if pattern.NumRows() > 0 {
			return order, t.visit(order, 0, nil, false)
		}
	}

	return 0, song.ErrStopSong
}

func advancePosition[TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning](t *ticker, m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
	// initTick already started the first row at tick zero.
	if t.initial {
		if t.atPlayUntilPosition() {
			return song.ErrStopSong
		}

		t.initial = false
		return nil
	}

	tick := t.current.Tick + 1
	row := t.current.Row
	order := t.current.Order
	rowAdvanced := false
	orderAdvanced := false
	done := false
	cycle := m.tempo + m.extraTicks
	if cycle <= 0 || tick%cycle == 0 && !m.consumeRepeat() {
		tick = 0
		rowAdvanced = true
	}

	if rowAdvanced {
		if err := m.onRowEnd(); err != nil {
			return err
		}

		newSubsong := false
		nextRow, nextOrder, err := advanceRowOrder(t, m)
		if t.resetSubsong != nil && errors.Is(err, song.ErrStopSong) {
			var candidate index.Order
			candidate, err = t.nextSubsong(m.songData)
			if err == nil {
				nextOrder.Set(candidate)
				nextRow.Set(0)
				newSubsong = true
			}
		}

		if err != nil {
			if !errors.Is(err, song.ErrStopSong) {
				return err
			}

			done = true
		}

		if r, set := nextRow.Get(); set {
			row = r
		}

		if o, set := nextOrder.Get(); set {
			order = o
			orderAdvanced = true

			if err := m.onOrderEnd(); err != nil {
				return err
			}

			if newSubsong {
				if err := t.resetSubsong(); err != nil {
					return err
				}
			}
		}
	}

	traceValueChangeWithComment(m, "tick", t.current.Tick, tick, "advancePosition")
	traceValueChangeWithComment(m, "row", t.current.Row, row, "advancePosition")
	traceValueChangeWithComment(m, "order", t.current.Order, order, "advancePosition")
	t.current.Tick = tick
	t.current.Row = row
	t.current.Order = order
	m.us.SetTracingTick(t.current.Order, t.current.Row, t.current.Tick)

	if done || t.atPlayUntilPosition() {
		return song.ErrStopSong
	}

	if orderAdvanced {
		m.echoes.timeline.patternChange = true
		if err := m.onOrderStart(); err != nil {
			return err
		}
	}

	if rowAdvanced {
		if err := m.onRowStart(); err != nil {
			return err
		}
	}

	return nil
}

func advanceRowOrder[TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning](t *ticker, m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) (optional.Value[index.Row], optional.Value[index.Order], error) {
	row := int(t.current.Row) + 1
	order := int(t.current.Order)
	desiredRow, rowSet := t.next.row.Get()
	desiredOrder, orderSet := t.next.order.Get()
	loopRow, loopSet := t.next.loop.Get()
	orderUpdated := orderSet || rowSet && desiredRow.breakOrder
	delayed := t.current.Tick >= m.tempo+m.extraTicks && !t.initial
	useLoop := loopSet && !(t.mode == LoopFT2 && orderUpdated || t.mode == LoopIT && orderSet)
	if useLoop {
		orderUpdated = false
		row = int(loopRow)
		if delayed && (t.mode == LoopFT2 || t.mode == LoopMOD) {
			row++
		}
	} else if orderSet || rowSet {
		row = int(desiredRow.row)
		if orderSet {
			order = int(desiredOrder)
		} else if desiredRow.breakOrder {
			order++
		}

		if t.mode == LoopMOD && delayed && orderUpdated {
			row++
		}
	}

	t.next.loop.Reset()
	t.next.row.Reset()
	t.next.order.Reset()

	var outRow optional.Value[index.Row]
	var outOrder optional.Value[index.Order]
	orders := m.songData.GetOrderList()
	restart := false
	breakAtEnd := t.mode == LoopST3 && rowSet && desiredRow.breakOrder && !orderSet && row != 0
	for {
		if order >= len(orders) || order > 255 || orders[order] == index.InvalidPattern {
			if restart || t.initial || t.settings.SongLoopCount == 0 && !breakAtEnd {
				return outRow, outOrder, song.ErrStopSong
			}

			restart, orderUpdated = true, true
			order = int(t.settings.SongLoopStartingOrder)
			if !breakAtEnd {
				row = 0
				if sequence, ok := m.songData.(interface{ GetRestartRow() index.Row }); ok {
					row = int(sequence.GetRestartRow())
				}
			}

			if order == 0 {
				for prev := int(t.current.Order) - 1; prev >= 0; prev-- {
					if orders[prev] == index.InvalidPattern {
						order = prev + 1
						break
					}
				}
			}

			continue
		}

		pat, err := m.songData.GetPatternByOrder(index.Order(order))
		if err != nil && !errors.Is(err, index.ErrNextPattern) {
			return outRow, outOrder, err
		}

		if err == nil && pat.NumRows() > 0 {
			if row < pat.NumRows() {
				break
			}

			row = 0
			if orderUpdated {
				break
			}

			if t.mode == LoopFT2 && !useLoop {
				row, t.patternStart = int(t.patternStart), 0
			}
		}

		order++
		orderUpdated = true
	}

	if restart && breakAtEnd && order == int(t.current.Order) {
		orderUpdated = false
	}

	if t.settings.SongLoopCount >= 0 {
		var loops []byte
		if !orderUpdated && m.sharedLoop.remaining != 0 {
			loops = append(loops, 0, byte(m.sharedLoop.start), byte(m.sharedLoop.remaining))
		}

		for idx := range m.channels {
			if state := m.channels[idx].patternLoop; state.remaining != 0 {
				loops = append(loops, byte(idx+1), byte(state.start), byte(state.remaining))
			}
		}

		if err := t.visit(index.Order(order), index.Row(row), loops, restart && !breakAtEnd); err != nil {
			return outRow, outOrder, err
		}
	}

	outRow.Set(index.Row(row))

	if orderUpdated {
		outOrder.Set(index.Order(order))
	}

	return outRow, outOrder, nil
}
