package component

import (
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/tracing"
	"github.com/gotracker/playback/voice/types"
)

type Voicer[TPeriod types.Period, TMixingVolume, TVolume types.Volume] interface {
	Clone() Voicer[TPeriod, TMixingVolume, TVolume]
	GetDefaultVolume() TVolume
	GetNumChannels() int
	Attack()
	Release()
	Fadeout()
	DeferredAttack()
	DeferredRelease()
	DumpState(ch index.Channel, t tracing.Tracer, comment string)
}

type sampleCursor interface {
	GetPos() sampling.Pos
	SetPos(sampling.Pos)
}

func VirtualSample(source interface{ GetNumChannels() int }, stage filter.Filter) (int, filter.Filter) {
	if _, ok := source.(sampleCursor); !ok {
		return 0, nil
	}

	return source.GetNumChannels(), stage
}

func CanRenderParallel(source any) bool {
	block, ok := source.(mixing.BlockSource)
	return ok && block.BlockChannels() > 0
}

func CanSkipSamples(source any) bool {
	reader, ok := source.(interface{ CanSkipSamples() bool })
	return ok && reader.CanSkipSamples()
}

func Underruns(source any) uint64 {
	if reader, ok := source.(interface{ Underruns() uint64 }); ok {
		return reader.Underruns()
	}

	return 0
}

func SamplePosition(source any) (sampling.Pos, bool) {
	if cursor, ok := source.(sampleCursor); ok {
		return cursor.GetPos(), true
	}
	return sampling.Pos{}, false
}

func TakeSampleError(source any) error {
	if reader, ok := source.(interface{ takeSampleError() error }); ok {
		return reader.takeSampleError()
	}

	return nil
}

func SetSamplePosition(source any, pos sampling.Pos) error {
	if cursor, ok := source.(sampleCursor); ok {
		cursor.SetPos(pos)
	}

	return TakeSampleError(source)
}
