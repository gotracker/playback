package mixing

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sync/atomic"

	"github.com/gotracker/playback/mixing/volume"
)

type BusKind uint8

const (
	InstrumentBus BusKind = iota
	GroupBus
	AuxiliaryBus
	MasterBus
)

type BusMatrix [4]volume.StaticMatrix

type BusSend struct {
	To     int
	Matrix BusMatrix
}

type BusEffect func(channels int) (BusProcessor, error)

type BusProcessor interface {
	Process(frames []volume.StaticMatrix)
	TailFrames() int
}

type Bus struct {
	Kind     BusKind
	Channels int
	Effects  []BusEffect
	Sends    []BusSend
}

type busTap struct {
	to     int
	input  int
	output int
	gain   volume.Volume
}

type busNode struct {
	channels int
	levels   [4]busLevel
	taps     []busTap
	effects  []BusProcessor
	tail     int
	frames   []volume.StaticMatrix
}

type busLevel struct {
	dry float64
	wet float64
}

func (level *busLevel) add(next busLevel, gain volume.Volume) {
	scale := math.Abs(float64(gain))
	level.dry += next.dry * scale
	level.wet += next.wet * scale
}

type BusGraph struct {
	nodes     []busNode
	order     []int
	master    int
	published atomic.Pointer[SourcePlan]
	sources   *SourcePlan
	scratch   []StereoFrame
	remaining int
	lastGain  volume.Volume
}

type SourceRoutes struct {
	Slots       map[int][]BusSend
	Instruments map[int][]BusSend
}

type SourcePlan struct {
	graph       *BusGraph
	slots       map[int][]busTap
	instruments map[int][]busTap
}

type SourceRoute struct {
	graph *BusGraph
	taps  []busTap
}

func NewBusGraph(buses []Bus, maxFrames int) (*BusGraph, error) {
	if maxFrames <= 0 {
		return nil, fmt.Errorf("bus graph: invalid frame capacity %d",
			maxFrames)
	}

	graph := &BusGraph{
		nodes:   make([]busNode, len(buses)),
		master:  -1,
		scratch: make([]StereoFrame, 0, maxFrames),
	}

	for index, bus := range buses {
		if bus.Channels != 1 && bus.Channels != 2 && bus.Channels != 4 {
			return nil, fmt.Errorf("bus %d: unsupported channel count %d",
				index,
				bus.Channels)
		}

		if bus.Kind > MasterBus {
			return nil, fmt.Errorf("bus %d: unknown kind %d",
				index,
				bus.Kind)
		}

		if bus.Kind == MasterBus {
			if graph.master >= 0 || len(bus.Sends) != 0 {
				return nil, fmt.Errorf("bus %d: expected one master with no sends",
					index)
			}

			graph.master = index
		}

		graph.nodes[index].channels = bus.Channels
	}

	if graph.master < 0 {
		return nil, errors.New("bus graph: missing master")
	}

	incoming := make([]int, len(buses))
	for index, bus := range buses {
		taps, err := graph.compile(bus.Channels, bus.Sends)
		if err != nil {
			return nil, fmt.Errorf("bus %d: %w",
				index,
				err)
		}

		graph.nodes[index].taps = taps
		for _, tap := range taps {
			incoming[tap.to]++
		}
	}

	for index, count := range incoming {
		if count == 0 {
			graph.order = append(graph.order, index)
		}
	}

	for cursor := 0; cursor < len(graph.order); cursor++ {
		for _, tap := range graph.nodes[graph.order[cursor]].taps {
			incoming[tap.to]--
			if incoming[tap.to] == 0 {
				graph.order = append(graph.order, tap.to)
			}
		}
	}

	if len(graph.order) != len(buses) {
		return nil, errors.New("bus graph: zero-delay feedback cycle")
	}

	for index, bus := range buses {
		node := &graph.nodes[index]
		node.frames = make([]volume.StaticMatrix, 0, maxFrames)
		for _, prepare := range bus.Effects {
			if prepare == nil {
				return nil, fmt.Errorf("bus %d: nil effect",
					index)
			}

			effect, err := prepare(bus.Channels)
			if err != nil {
				return nil, fmt.Errorf("bus %d: %w",
					index,
					err)
			}

			if effect == nil {
				return nil, fmt.Errorf("bus %d: missing processor",
					index)
			}

			tail := effect.TailFrames()
			if tail < 0 || tail > math.MaxInt-node.tail {
				return nil, fmt.Errorf("bus %d: invalid effect tail",
					index)
			}

			node.tail += tail
			node.effects = append(node.effects, effect)
		}
	}

	if err := graph.preparePaths(buses); err != nil {
		return nil, err
	}

	return graph, nil
}

func (graph *BusGraph) preparePaths(buses []Bus) error {
	lengths := make([]int, len(graph.nodes))
	for cursor := len(graph.order) - 1; cursor >= 0; cursor-- {
		index := graph.order[cursor]
		node := &graph.nodes[index]
		downstream := -1
		if index == graph.master {
			downstream = 0
			for channel := range node.channels {
				node.levels[channel].dry = 1
			}
		}

		for _, tap := range node.taps {
			downstream = max(downstream, lengths[tap.to])
			node.levels[tap.input].add(graph.nodes[tap.to].levels[tap.output], tap.gain)
		}

		if buses[index].Kind == AuxiliaryBus {
			for channel := range node.channels {
				level := &node.levels[channel]
				level.wet += level.dry
				level.dry = 0
			}
		}

		if downstream < 0 {
			lengths[index] = -1
			node.tail = 0
			continue
		}

		if node.tail > math.MaxInt-downstream {
			return fmt.Errorf("bus %d: effect path too long",
				index)
		}

		lengths[index] = node.tail + downstream
		if node.tail > 0 {
			node.tail = lengths[index]
		}
	}

	return nil
}

func (graph *BusGraph) compile(inputs int, sends []BusSend) ([]busTap, error) {
	var taps []busTap
	for _, send := range sends {
		if send.To < 0 || send.To >= len(graph.nodes) {
			return nil, fmt.Errorf("unknown destination %d",
				send.To)
		}

		for output, row := range send.Matrix {
			for input, gain := range row {
				if gain == 0 {
					continue
				}

				if input >= inputs || output >= graph.nodes[send.To].channels || math.IsNaN(float64(gain)) || math.IsInf(float64(gain), 0) {
					return nil, fmt.Errorf("invalid send to bus %d at [%d][%d]",
						send.To,
						output,
						input)
				}

				taps = append(taps, busTap{
					to:     send.To,
					input:  input,
					output: output,
					gain:   gain,
				})
			}
		}
	}

	return taps, nil
}

func (graph *BusGraph) PrepareSources(routes SourceRoutes) (*SourcePlan, error) {
	prepare := func(entries map[int][]BusSend, first int) (map[int][]busTap, error) {
		compiled := make(map[int][]busTap, len(entries))
		for key, sends := range entries {
			if key < first {
				return nil, fmt.Errorf("invalid source number %d",
					key)
			}

			taps, err := graph.compile(2, sends)
			if err != nil {
				return nil, fmt.Errorf("source %d: %w",
					key,
					err)
			}

			compiled[key] = taps
		}

		return compiled, nil
	}

	slots, err := prepare(routes.Slots, 0)
	if err != nil {
		return nil, err
	}

	instruments, err := prepare(routes.Instruments, 1)
	if err != nil {
		return nil, err
	}

	return &SourcePlan{graph: graph, slots: slots, instruments: instruments}, nil
}

func (plan *SourcePlan) lookup(slot int, source any) ([]busTap, bool) {
	taps, found := plan.slots[slot]
	if !found && len(plan.instruments) > 0 {
		if voice, ok := source.(interface{ InstrumentNumber() int }); ok {
			taps, found = plan.instruments[voice.InstrumentNumber()]
		}
	}

	return taps, found
}

func (graph *BusGraph) SourceRoute(slot int, source any) SourceRoute {
	if graph == nil || graph.sources == nil {
		return SourceRoute{}
	}

	taps, found := graph.sources.lookup(slot, source)
	if !found {
		return SourceRoute{}
	}

	return SourceRoute{graph: graph, taps: taps}
}

func (route SourceRoute) Muted() bool {
	return route.graph != nil && len(route.taps) == 0
}

func (route SourceRoute) Equal(other SourceRoute) bool {
	return route.graph == other.graph && slices.Equal(route.taps, other.taps)
}

func (route SourceRoute) AddReturn(output *StereoMixer, frames []StereoFrame) {
	if route.graph != nil {
		if route.graph == output.Graph {
			route.graph.sendVoice(route.taps, frames)
		}
		return
	}

	StereoSum{}.Mix(output.Frames, frames)
}

func (graph *BusGraph) SourceLevels(slot int, source any) (dry, wet float64) {
	route := graph.SourceRoute(slot, source)
	if route.graph == nil {
		return 1, 0
	}

	var levels [2]busLevel
	for _, tap := range route.taps {
		levels[tap.input].add(graph.nodes[tap.to].levels[tap.output], tap.gain)
	}

	return max(levels[0].dry, levels[1].dry), max(levels[0].wet, levels[1].wet)
}

func (graph *BusGraph) SetSources(plan *SourcePlan) error {
	if plan != nil && plan.graph != graph {
		return errors.New("source plan belongs to another bus graph")
	}

	graph.published.Store(plan)
	return nil
}

func (graph *BusGraph) MasterFrames() ([]volume.StaticMatrix, int) {
	master := &graph.nodes[graph.master]
	return master.frames, master.channels
}

func (graph *BusGraph) begin(size int, stats *Telemetry) {
	graph.sources = graph.published.Load()
	if cap(graph.scratch) < size {
		graph.scratch = make([]StereoFrame, size)
		for index := range graph.nodes {
			graph.nodes[index].frames = make([]volume.StaticMatrix, size)
		}

		if stats != nil {
			stats.BufferGrowth += uint64(len(graph.nodes) + 1)
		}
	}

	graph.scratch = graph.scratch[:size]
	for index := range graph.nodes {
		node := &graph.nodes[index]
		node.frames = node.frames[:size]
		clear(node.frames)
	}
}

func (graph *BusGraph) sendVoice(taps []busTap, frames []StereoFrame) {
	for _, tap := range taps {
		dst := graph.nodes[tap.to].frames
		for index, sample := range frames {
			dst[index][tap.output] += sample[tap.input] * tap.gain
		}
	}
}

func (graph *BusGraph) TailFrames() int {
	return graph.remaining
}

func (graph *BusGraph) process(bus *StereoMixer, gain volume.Volume, prefix []volume.Volume, draining bool) {
	stereo := bus.Frames
	graph.lastGain = gain
	graph.remaining = max(0, graph.remaining-len(stereo))
	master, channels := graph.MasterFrames()
	for index, sample := range stereo {
		if channels == 1 {
			master[index][0] += sample[0]*0.5 + sample[1]*0.5
		} else {
			master[index][0] += sample[0]
			master[index][1] += sample[1]
		}
	}

	for _, index := range graph.order {
		node := &graph.nodes[index]
		if !draining && node.tail > graph.remaining {
			for trailing := 0; trailing < len(node.frames) && node.tail-trailing > graph.remaining; trailing++ {
				if node.frames[len(node.frames)-1-trailing] != (volume.StaticMatrix{}) {
					graph.remaining = node.tail - trailing
					break
				}
			}
		}

		for _, effect := range node.effects {
			effect.Process(node.frames)
		}

		for _, tap := range node.taps {
			dst := graph.nodes[tap.to].frames
			for offset, sample := range node.frames {
				dst[offset][tap.output] += sample[tap.input] * tap.gain
			}
		}
	}

	for index := range master {
		if bus.graphDAC != nil {
			pair := StereoFrame{master[index][0], master[index][0]}
			if channels != 1 {
				mixed := (volume.Matrix{Channels: channels, StaticMatrix: master[index]}).AsStereo()
				pair = StereoFrame{mixed.Get(0), mixed.Get(1)}
			}

			mono := bus.graphDAC.Process(pair)[0]
			for channel := range channels {
				master[index][channel] = mono
			}
		}

		level := gain
		if index < len(prefix) {
			level = prefix[index]
		}

		for channel := range channels {
			master[index][channel] = level.ApplySingle(master[index][channel])
		}

		mixed := (volume.Matrix{Channels: channels, StaticMatrix: master[index]}).AsStereo()
		stereo[index] = StereoFrame{mixed.Get(0), mixed.Get(1)}
	}
}
