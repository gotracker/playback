package component

import (
	"math"

	"github.com/gotracker/opl2"

	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/tracing"
	"github.com/gotracker/playback/voice/types"
)

// OPL2Operator is a block of values specific to configuring an OPL operator (modulator or carrier)
type OPL2Operator struct {
	Reg20 uint8
	Reg40 uint8
	Reg60 uint8
	Reg80 uint8
	RegE0 uint8
}

// OPL2Registers is a set of OPL operator configurations
type OPL2Registers struct {
	Mod           OPL2Operator
	Car           OPL2Operator
	RegC0         uint8
	RhythmBit     uint8
	FNumberOffset uint8
	ZeroHzStop    bool
}

func (o OPL2Registers) Clone() OPL2Registers {
	m := o
	return m
}

type oplKey struct {
	keyOn   bool
	channel int
	regB0   uint8
}

type OPL2Slots [9]*oplKey

type OPLRegisters interface {
	WriteReg(uint32, uint8)
}

type rhythmOperator struct {
	channel  int
	mod, car bool
}

var rhythmOperators = [...]rhythmOperator{
	0x10: {channel: 6, mod: true, car: true},
	0x08: {channel: 7, car: true},
	0x04: {channel: 8, mod: true},
	0x02: {channel: 8, car: true},
	0x01: {channel: 7, mod: true},
}

type OPL2Rhythm struct {
	Chip     OPLRegisters
	melody   OPL2Slots
	owners   [len(rhythmOperators)]*oplKey
	triggers uint8
}

func (rhythm *OPL2Rhythm) set(bit uint8, on bool) {
	if on {
		rhythm.triggers |= bit
	} else {
		rhythm.triggers &^= bit
	}

	rhythm.Chip.WriteReg(0xbd, 0x20|rhythm.triggers)
}

func (rhythm *OPL2Rhythm) claim(key *oplKey, bit uint8) bool {
	if rhythm == nil || int(bit) >= len(rhythmOperators) || rhythmOperators[bit].channel == 0 {
		return false
	}

	if prior := rhythm.owners[bit]; prior != nil {
		rhythm.set(bit, false)
		if prior != key {
			prior.channel, prior.keyOn = -1, false
		}
	}

	rhythm.owners[bit] = key
	key.channel = rhythmOperators[bit].channel
	return true
}

type OPL3Slots struct {
	Chip   OPLRegisters
	ST3    bool
	owners [18]*oplKey
}

func (slots *OPL3Slots) claim(key *oplKey, preferred int) bool {
	if key.channel >= 0 && slots.owners[key.channel] == key {
		return true
	}

	if slots.ST3 {
		if preferred < 0 || preferred >= 9 {
			return false
		}

		if old := slots.owners[preferred]; old != nil {
			old.channel = -1
		}

		slots.owners[preferred], key.channel = key, preferred
		return true
	}

	if preferred >= 0 && preferred < len(slots.owners) && slots.owners[preferred] == nil {
		slots.owners[preferred], key.channel = key, preferred
		return true
	}

	selected := -1
	for slot, owner := range slots.owners {
		if owner == nil {
			selected = slot
			break
		}

		if !owner.keyOn {
			selected = slot
		}
	}

	if selected < 0 {
		return false
	}

	if old := slots.owners[selected]; old != nil {
		old.channel = -1
	}

	slots.owners[selected], key.channel = key, selected
	return true
}

func (slots *OPL2Slots) claim(key *oplKey, preferred, limit int) bool {
	if slots == nil {
		if preferred < 0 || preferred >= 9 {
			key.channel = -1
			return false
		}

		key.channel = preferred
		return true
	}

	if key.channel >= 0 && key.channel < limit && slots[key.channel] == key {
		return true
	}

	selected := -1
	if preferred >= 0 && preferred < limit && (slots[preferred] == nil || !slots[preferred].keyOn) {
		selected = preferred
	} else {
		for slot, owner := range slots[:limit] {
			if owner == nil {
				selected = slot
				break
			}

			if !owner.keyOn && selected < 0 {
				selected = slot
			}
		}
	}

	if selected < 0 {
		return false
	}

	if old := slots[selected]; old != nil {
		old.channel = -1
	}

	slots[selected], key.channel = key, selected
	return true
}

// OPL2 is an OPL2 component
type OPL2[TPeriod types.Period, TMixingVolume, TVolume types.Volume] struct {
	chip      OPLRegisters
	slots     *OPL2Slots
	dual      *[2]OPL2[TPeriod, TMixingVolume, TVolume]
	rhythm    *OPL2Rhythm
	regA0     uint8
	opl3      *OPL3Slots
	stereo    uint8
	preferred int
	oplKey
	reg             OPL2Registers
	baseFreq        frequency.Frequency
	periodConverter period.PeriodConverter[TPeriod]
	defaultVolume   TVolume
}

// Setup sets up the OPL2 component
func (o *OPL2[TPeriod, TMixingVolume, TVolume]) Setup(chip *opl2.Chip, channel int, reg OPL2Registers, pc period.PeriodConverter[TPeriod], baseFreq frequency.Frequency, defaultVolume TVolume) {
	o.chip, o.slots, o.dual, o.opl3, o.rhythm, o.stereo = nil, nil, nil, nil, nil, 0x30
	if chip != nil {
		o.chip = chip
	}

	o.preferred = channel
	o.channel = -1
	o.reg = reg
	o.baseFreq = baseFreq
	o.periodConverter = pc
	o.defaultVolume = defaultVolume
	o.keyOn = false
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) Bind(chip *opl2.Chip, slots *OPL2Slots) {
	var device OPLRegisters
	if chip != nil {
		device = chip
	}

	if device == o.chip && slots == o.slots && o.opl3 == nil && o.dual == nil {
		return
	}

	o.chip, o.slots, o.opl3, o.rhythm, o.dual = device, slots, nil, nil, nil
	o.channel = -1
	if o.keyOn {
		o.DeferredAttack()
	}
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) BindRhythm(rhythm *OPL2Rhythm) {
	if rhythm == nil || rhythm == o.rhythm {
		return
	}

	o.chip, o.slots, o.opl3, o.rhythm, o.dual = rhythm.Chip, &rhythm.melody, nil, rhythm, nil
	o.channel = -1
	if o.keyOn {
		o.DeferredAttack()
	}
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) BindOPL3(slots *OPL3Slots) {
	if slots == nil || slots == o.opl3 {
		return
	}

	o.chip, o.slots, o.opl3, o.rhythm, o.dual = slots.Chip, nil, slots, nil, nil
	o.channel = -1
	if !slots.ST3 {
		o.preferred = -1
	}

	if o.keyOn {
		o.DeferredAttack()
	}
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) Attack() {
	// does nothing
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) Release() {
	// does nothing
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) Fadeout() {
	// does nothing
}

// DeferredAttack activates the key-on bit
func (o *OPL2[TPeriod, TMixingVolume, TVolume]) DeferredAttack() {
	o.keyOn = true
	if o.chip == nil {
		return
	}

	var claimed bool
	switch {
	case o.reg.RhythmBit != 0:
		claimed = o.rhythm.claim(&o.oplKey, o.reg.RhythmBit)
	case o.opl3 != nil:
		claimed = o.opl3.claim(&o.oplKey, o.preferred)
		if !o.opl3.ST3 {
			o.preferred = -1
		}

	case o.rhythm != nil:
		claimed = o.slots.claim(&o.oplKey, o.preferred, 6)
	default:
		claimed = o.slots.claim(&o.oplKey, o.preferred, 9)
	}

	if !claimed {
		o.keyOn = false
		return
	}

	o.writePatch()
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) SetPatch(reg OPL2Registers, rate frequency.Frequency, level TVolume) {
	if o.reg.RhythmBit != reg.RhythmBit {
		o.Cut()
	}

	o.reg, o.baseFreq, o.defaultVolume = reg, rate, level
	if o.dual != nil {
		for side := range o.dual {
			o.dual[side].SetPatch(reg, rate, level)
		}
	}

	if o.chip != nil && o.channel >= 0 {
		o.writePatch()
	}
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) SetOPLPan(pan int) {
	if o.opl3 == nil && o.dual == nil || o.opl3 != nil && o.opl3.ST3 {
		return
	}

	var stereo uint8
	if pan <= 170 {
		stereo |= 0x10
	}

	if pan >= 85 {
		stereo |= 0x20
	}

	if o.stereo != stereo {
		o.stereo = stereo
		if o.channel >= 0 {
			o.writeC0()
		}
	}
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) writeC0() {
	value := o.reg.RegC0
	if o.opl3 != nil {
		value = value&^0x30 | o.stereo
	}

	o.chip.WriteReg(0xC0|o.channelRegister(), value)
}

func (op OPL2Operator) write(chip OPLRegisters, offset uint32) {
	chip.WriteReg(0x20|offset, op.Reg20)
	chip.WriteReg(0x40|offset, op.Reg40)
	chip.WriteReg(0x60|offset, op.Reg60)
	chip.WriteReg(0x80|offset, op.Reg80)
	chip.WriteReg(0xE0|offset, op.RegE0)
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) operators() (bool, bool) {
	if o.reg.RhythmBit == 0 {
		return true, true
	}

	drum := rhythmOperators[o.reg.RhythmBit]
	return drum.mod, drum.car
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) writePatch() {
	offset := o.getChannelIndex(o.channel)
	mod, car := o.operators()
	if o.opl3 != nil && o.opl3.ST3 {
		o.reg.Mod.RegE0 &= 3
		o.reg.Car.RegE0 &= 3
	}

	if mod {
		o.reg.Mod.write(o.chip, offset)
	}

	if car {
		o.reg.Car.write(o.chip, offset+3)
	}

	if mod && car {
		o.writeC0()
	}
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) writeLevels(modLevel, carLevel uint8) {
	offset := o.getChannelIndex(o.channel)
	mod, car := o.operators()
	if mod {
		o.chip.WriteReg(0x40|offset, modLevel)
	}

	if car {
		o.chip.WriteReg(0x40|(offset+3), carLevel)
	}
}

// DeferredRelease deactivates the key-on bit
func (o *OPL2[TPeriod, TMixingVolume, TVolume]) DeferredRelease() {
	o.keyOn = false
	if o.dual != nil {
		for side := range o.dual {
			o.dual[side].DeferredRelease()
		}

		return
	}

	if o.chip != nil && o.channel >= 0 {
		if bit := o.reg.RhythmBit; bit != 0 {
			o.rhythm.set(bit, false)
			return
		}

		if o.reg.ZeroHzStop {
			o.regA0, o.regB0 = 0, 0
			o.chip.WriteReg(0xA0|o.channelRegister(), 0)
		}

		o.chip.WriteReg(0xB0|o.channelRegister(), o.regB0)
	}
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) Cut() {
	if o.dual != nil {
		o.keyOn = false
		for side := range o.dual {
			o.dual[side].Cut()
		}

		return
	}

	o.DeferredRelease()
	if o.chip == nil || o.channel < 0 {
		return
	}

	if o.opl3 != nil {
		o.writeLevels(o.levels(0))
		o.preferred = o.channel
		o.opl3.owners[o.channel] = nil
	} else {
		o.writeLevels(o.reg.Mod.Reg40|63, o.reg.Car.Reg40|63)
		if bit := o.reg.RhythmBit; bit != 0 {
			o.rhythm.owners[bit] = nil
		} else if o.slots != nil {
			o.slots[o.channel] = nil
		}
	}

	o.channel = -1
}

// Advance advances the playback
func (o *OPL2[TPeriod, TMixingVolume, TVolume]) Advance(carVol volume.Volume, period TPeriod) {
	if o.dual != nil {
		o.advanceDual(carVol, period)
		return
	}

	if o.chip == nil || o.channel < 0 {
		return
	}

	index := o.channelRegister()
	ch := o.chip
	o.writeLevels(o.levels(carVol))

	if o.keyOn {
		freq, block := o.periodToFreqBlock(period, o.baseFreq)
		freq = min(1023, freq+uint16(o.reg.FNumberOffset))
		low, high := o.freqBlockToRegA0B0(freq, block)
		if bit := o.reg.RhythmBit; bit != 0 {
			trigger := o.rhythm.triggers&bit == 0
			if trigger || low != o.regA0 || high != o.regB0 {
				o.regA0, o.regB0 = low, high
				ch.WriteReg(0xA0|index, low)
				ch.WriteReg(0xB0|index, high)
			}

			if trigger {
				o.rhythm.set(bit, true)
			}

			return
		}

		o.regB0 = high
		ch.WriteReg(0xA0|index, low)
		ch.WriteReg(0xB0|index, high|0x20)
	}
}

func (o OPL2[TPeriod, TMixingVolume, TVolume]) Clone() Voicer[TPeriod, TMixingVolume, TVolume] {
	m := o
	m.channel = -1
	m.keyOn = false
	if o.dual != nil {
		voices := *o.dual
		for side := range voices {
			voices[side].oplKey = oplKey{channel: -1}
		}

		m.dual = &voices
	}

	return &m
}

func (o OPL2[TPeriod, TMixingVolume, TVolume]) GetDefaultVolume() TVolume {
	return o.defaultVolume
}

func (o OPL2[TPeriod, TMixingVolume, TVolume]) GetNumChannels() int {
	return 1
}

// twoOperatorMelodic
var twoOperatorMelodic = [...]uint32{
	0x00, 0x01, 0x02, 0x08, 0x09, 0x0A, 0x10, 0x11, 0x12,
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) channelRegister() uint32 {
	return uint32(o.channel%9) | uint32(o.channel/9)<<8
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) getChannelIndex(channelIdx int) uint32 {
	return twoOperatorMelodic[channelIdx%9] | uint32(channelIdx/9)<<8
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) levels(gain volume.Volume) (uint8, uint8) {
	mod := o.reg.Mod.Reg40
	if o.reg.RegC0&1 != 0 || o.reg.RhythmBit == 0x04 || o.reg.RhythmBit == 0x01 {
		mod = o.calc40(mod, gain)
	}

	return mod, o.calc40(o.reg.Car.Reg40, gain)
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) calc40(reg40 uint8, vol volume.Volume) uint8 {
	level := int(math.Round(float64(min(max(vol, 0), 1)) * 63))
	if o.opl3 != nil && o.opl3.ST3 {
		level = min(63, max(0, int(vol*64)))
	}

	if level == 63 {
		return reg40
	}

	if level != 0 {
		level++
	}

	return reg40&0xc0 | uint8(63-(63-int(reg40&63))*level/64)
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) periodToFreqBlock(p TPeriod, baseFreq frequency.Frequency) (uint16, uint8) {
	if pitch, ok := any(p).(period.Amiga); ok && o.opl3 != nil && o.opl3.ST3 {
		hz := pitch.ST3Frequency() * 2
		var block uint8
		for hz >= 3125 {
			hz >>= 1
			block++
		}

		return uint16(hz * 1024 / 3125), block
	}

	rate := o.periodConverter.GetSamplerAdd(p, baseFreq, 1)
	return o.freqToFnumBlock(rate * 261.625 / 8363)
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) freqBlockToRegA0B0(freq uint16, block uint8) (uint8, uint8) {
	regA0 := uint8(freq)
	regB0 := uint8(uint16(freq)>>8) & 0x03
	regB0 |= (block & 0x07) << 2
	return regA0, regB0
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) freqToFnumBlock(freq float64) (uint16, uint8) {
	if freq <= 0 {
		return 0, 0
	}

	if freq >= 6208.431 {
		return 1023, 7
	}

	milliHz := int64(math.Round(freq * 1000))
	limits := [...]int64{48503, 97006, 194013, 388026, 776053, 1552107, 3104215}
	var block uint8
	for block < 7 && milliHz > limits[block] {
		block++
	}

	const clock = 49716000
	return uint16(((milliHz << (20 - block)) + clock/2) / clock), block
}

func (o OPL2[TPeriod, TMixingVolume, TVolume]) DumpState(ch index.Channel, t tracing.Tracer, comment string) {
	// TODO - add state dumper
}
