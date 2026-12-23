package machine

import (
	"reflect"

	"github.com/gotracker/playback/index"
	"github.com/heucuva/optional"
)

func trace[TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning](m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], name string) {
	m.us.Trace(name)
}

func traceOptionalValueChangeWithComment[T comparable, TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning](m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], name string, before optional.Value[T], after T, commentFmt string, commentParams ...any) {
	if m.us.Tracer == nil {
		return
	}

	if v, set := before.Get(); set {
		traceValueChangeWithComment(m, name, v, after, commentFmt, commentParams...)
		return
	}

	m.us.TraceValueChangeWithComment(name, nil, after, commentFmt, commentParams...)
}

func traceValueChangeWithComment[T comparable, TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning](m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], name string, before, after T, commentFmt string, commentParams ...any) {
	if m.us.Tracer == nil || before == after {
		return
	}

	m.us.TraceValueChangeWithComment(name, before, after, commentFmt, commentParams...)
}

func traceChannel[TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning](m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], ch index.Channel, name string) {
	m.us.TraceChannel(ch, name)
}

func traceChannelStateChange[T any, TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning](m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], ch index.Channel, name string, before, after T, commentFmt string, commentParams ...any) {
	if m.us.Tracer == nil || reflect.DeepEqual(before, after) {
		return
	}

	m.us.TraceChannelValueChangeWithComment(ch, name, before, after, commentFmt, commentParams...)
}

func traceChannelOptionalValueResetWithComment[T any, TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning](m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], ch index.Channel, name string, before optional.Value[T], commentFmt string, commentParams ...any) {
	if v, set := before.Get(); m.us.Tracer != nil && set {
		m.us.TraceChannelValueChangeWithComment(ch, name, v, nil, commentFmt, commentParams...)
	}
}

func traceChannelOptionalValueChangeWithComment[T comparable, TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning](m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], ch index.Channel, name string, before optional.Value[T], after T, commentFmt string, commentParams ...any) {
	if m.us.Tracer == nil {
		return
	}

	if v, set := before.Get(); set {
		traceChannelValueChangeWithComment(m, ch, name, v, after, commentFmt, commentParams...)
		return
	}

	m.us.TraceChannelValueChangeWithComment(ch, name, nil, after, commentFmt, commentParams...)
}

func traceChannelValueChangeWithComment[T comparable, TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning](m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], ch index.Channel, name string, before, after T, commentFmt string, commentParams ...any) {
	if m.us.Tracer == nil || before == after {
		return
	}

	m.us.TraceChannelValueChangeWithComment(ch, name, before, after, commentFmt, commentParams...)
}
