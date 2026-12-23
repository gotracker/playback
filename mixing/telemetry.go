package mixing

import (
	"slices"
	"time"
)

type FallbackReason uint8

const (
	FallbackDisabled FallbackReason = iota
	FallbackOutput
	FallbackVoice
	FallbackChannel
	FallbackVoiceStage
	FallbackChannelStage
	FallbackSource
	noFallback
)

type FallbackCounts [noFallback]uint64

type VoiceCounts struct {
	Physical   int
	Virtual    int
	Draining   int
	Free       int
	Foreground int
	PastNotes  int
	Fading     int
}

type Telemetry struct {
	Voices           VoiceCounts
	VoiceSteals      uint64
	WorkerVoices     uint64
	BackgroundVoices uint64
	BufferGrowth     uint64
	Underruns        uint64
	Fallbacks        FallbackCounts
	OutputBlocks     BlockTimes
	VoiceBlocks      BlockTimes
}

type BlockTimes struct {
	count   uint64
	samples [1024]time.Duration
}

type TimingSummary struct {
	Median, P99, Max time.Duration
}

func (times *BlockTimes) Record(elapsed time.Duration) {
	times.samples[times.count%uint64(len(times.samples))] = elapsed
	times.count++
}

func (times *BlockTimes) Count() uint64 { return times.count }

func (times *BlockTimes) appendTimes(other *BlockTimes) {
	capacity := uint64(len(other.samples))
	skip := other.count - min(other.count, capacity)
	times.count += skip
	for index := skip; index < other.count; index++ {
		times.Record(other.samples[index%capacity])
	}
}

func (times BlockTimes) Summary() TimingSummary {
	size := int(min(times.count, uint64(len(times.samples))))
	if size == 0 {
		return TimingSummary{}
	}

	window := times.samples[:size]
	slices.Sort(window)
	median := window[(size-1)/2]
	if size%2 == 0 {
		median += (window[size/2] - median) / 2
	}

	return TimingSummary{Median: median, P99: window[(99*size-1)/100], Max: window[size-1]}
}

func (stats *Telemetry) fallback(reason FallbackReason) {
	if stats != nil {
		stats.Fallbacks[reason]++
	}
}

func (stats *Telemetry) startBlock() time.Time {
	if stats == nil {
		return time.Time{}
	}

	return time.Now()
}

func (stats *Telemetry) finishBlock(start time.Time) {
	if stats != nil {
		stats.VoiceBlocks.Record(time.Since(start))
	}
}
