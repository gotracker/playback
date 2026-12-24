package machine

import (
	"cmp"
	"errors"
	"math"
	"slices"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/voice"
)

type VoiceHandle struct {
	Slot       int
	Generation uint64
}

type VoiceController interface {
	VoiceSlots() int
	VoiceAt(slot int) (VoiceHandle, bool)
	ApplyVoiceAction(handle VoiceHandle, action note.Action) bool
	SetChannelFilter(ch index.Channel, stage filter.Filter) error
	DrainPremix(*sampler.Sampler) (bool, error)
}

type voiceSlot struct {
	generation uint64
	age        int
	held       int
	virtual    bool
	selected   bool
}

type voiceCandidate struct {
	slot       int
	protection int
	priority   int
	level      float64
}

type voicePool struct {
	budget     settings.VoiceBudget
	slots      []voiceSlot
	candidates []voiceCandidate
}

func (pool *voicePool) prepare(size int, budget settings.VoiceBudget) error {
	if budget.MaxPhysical < 0 || budget.HoldTicks < 0 || budget.ProtectTicks < 0 || budget.ResetAndFadeFrames < 0 ||
		budget.Hysteresis < 0 || math.IsNaN(budget.Hysteresis) || math.IsInf(budget.Hysteresis, 0) {
		return errors.New("invalid voice budget")
	}
	if budget.MaxPhysical == 0 {
		return nil
	}
	budget.ProtectTicks = max(1, budget.ProtectTicks)
	if budget.HoldTicks == 0 {
		budget.HoldTicks = 2
	}
	if budget.Hysteresis == 0 {
		budget.Hysteresis = 0.1
	}
	pool.budget = budget
	pool.slots = make([]voiceSlot, size)
	pool.candidates = make([]voiceCandidate, 0, size)
	return nil
}

func compareCandidates(left, right voiceCandidate) int {
	return cmp.Or(cmp.Compare(right.protection, left.protection), cmp.Compare(right.priority, left.priority),
		cmp.Compare(right.level, left.level), cmp.Compare(left.slot, right.slot))
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) selectVoices(frame renderFrame) {
	pool := &m.pool
	budget := pool.budget
	available := budget.MaxPhysical
	limited := m.rack != nil && m.rack.limited
	var remaining [settings.MaxCards]int
	if limited {
		remaining = m.rack.limits
	}

	var graph *mixing.BusGraph
	if frame.stereo != nil {
		graph = frame.stereo.Graph
	}

	candidates := pool.candidates[:0]
	for slot := range pool.slots {
		state := &pool.slots[slot]
		output := m.voiceChannel(slot)
		current := output.GetVoice()
		if current == nil || current.IsDone() {
			*state = voiceSlot{}
			continue
		}

		if state.generation != output.Generation() {
			*state = voiceSlot{generation: output.Generation()}
		}

		state.selected = false
		source, ok := current.(voice.RenderSampler[TPeriod])
		if !ok || !output.CanVirtualize(budget.ResetAndFadeFrames > 0) {
			state.selected = true
			available--
			if limited {
				remaining[m.rack.assignment[slot]]--
			}

			continue
		}

		candidate := voiceCandidate{slot: slot}
		if slot < len(m.actualOutputs) && state.age < budget.ProtectTicks {
			candidate.protection = 2
		} else if state.held > 0 && state.held < budget.HoldTicks {
			candidate.protection = 1
			if state.virtual {
				candidate.protection = -1
			}
		}

		if budget.Priority != nil {
			candidate.priority = budget.Priority(slot)
		}

		dry, wet := graph.SourceLevels(slot, current)
		if source.IsActive() && !current.IsMuted() {
			candidate.level = math.Abs(float64(source.GetFinalVolume())) * (dry + wet)
		}

		if !state.virtual && state.age > 0 {
			candidate.level *= 1 + budget.Hysteresis
		}

		candidates = append(candidates, candidate)
	}

	if available > 0 {
		if available < len(candidates) || limited {
			slices.SortFunc(candidates, compareCandidates)
		}

		for _, candidate := range candidates {
			if limited {
				card := m.rack.assignment[candidate.slot]
				if remaining[card] <= 0 {
					continue
				}

				remaining[card]--
			}

			pool.slots[candidate.slot].selected = true
			available--
			if available == 0 {
				break
			}
		}
	}

	for slot := range pool.slots {
		state := &pool.slots[slot]
		if state.generation == 0 {
			continue
		}

		nextVirtual := !state.selected
		if state.virtual != nextVirtual {
			state.virtual = nextVirtual
			state.held = 0
			if budget.ResetAndFadeFrames > 0 {
				output := m.voiceChannel(slot)
				if state.virtual {
					output.ResetHistory()
				} else {
					output.FadeIn(budget.ResetAndFadeFrames)
				}
			}
		}

		state.age++
		state.held++
	}
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) VoiceSlots() int {
	return len(m.actualOutputs) + len(m.virtualOutputs)
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) voiceChannel(slot int) *render.Channel[TPeriod] {
	if slot < len(m.actualOutputs) {
		return &m.actualOutputs[slot]
	}

	return &m.virtualOutputs[slot-len(m.actualOutputs)]
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) VoiceAt(slot int) (VoiceHandle, bool) {
	if slot < 0 || slot >= m.VoiceSlots() {
		return VoiceHandle{}, false
	}

	output := m.voiceChannel(slot)
	if current := output.GetVoice(); current == nil || current.IsDone() {
		return VoiceHandle{}, false
	}

	return VoiceHandle{Slot: slot, Generation: m.voiceGenerationBase + output.Generation()}, true
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) ApplyVoiceAction(handle VoiceHandle, action note.Action) bool {
	if current, ok := m.VoiceAt(handle.Slot); !ok || current != handle {
		return false
	}

	output := m.voiceChannel(handle.Slot)
	current := output.GetVoice()
	switch action {
	case note.ActionCut:
		if handle.Slot < len(m.actualOutputs) {
			current.Stop()
		} else {
			output.StopVoice()
		}

	case note.ActionRelease:
		current.Release()
	case note.ActionFadeout:
		current.Fadeout()
	default:
		return false
	}

	return true
}
