package machine

import (
	"testing"

	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/tracing"
	"github.com/heucuva/optional"
)

type changeRecorder struct {
	tracing.TracerWithClose
	global, channel int
}

func (recorder *changeRecorder) TraceValueChangeWithComment(_ string, _, _ any, _ string, _ ...any) {
	recorder.global++
}

func (recorder *changeRecorder) TraceChannelValueChangeWithComment(_ index.Channel, _ string, _, _ any, _ string, _ ...any) {
	recorder.channel++
}

func TestTraceTypedChanges(t *testing.T) {
	var recorder changeRecorder
	var player machine[stubPeriod, stubGV, stubGV, stubGV, stubPan]
	player.us.Tracer = &recorder
	traceValueChangeWithComment(&player, "tempo", 6, 6, "tick")
	traceValueChangeWithComment(&player, "tempo", 6, 7, "tick")
	var written optional.Value[stubGV]
	traceChannelOptionalValueChangeWithComment(&player, 0, "vol", written, 0, "tick")
	written.Set(0)
	traceChannelOptionalValueChangeWithComment(&player, 0, "vol", written, 0, "tick")
	if recorder.global != 1 || recorder.channel != 1 {
		t.Fatalf("expected one global change and one written zero, got %d and %d",
			recorder.global,
			recorder.channel)
	}

	traceChannelStateChange(&player, 0, "filter", []int{1}, []int{1}, "tick")
	traceChannelStateChange(&player, 0, "filter", []int{1}, []int{2}, "tick")
	if recorder.channel != 2 {
		t.Fatalf("expected one additional change for slice state, got %d total",
			recorder.channel)
	}
}
