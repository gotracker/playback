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
	Mod   OPL2Operator
	Car   OPL2Operator
	RegC0 uint8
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

type OPL3Slots struct {
	Chip   OPLRegisters
	owners [18]*oplKey
}

func (slots *OPL3Slots) claim(key *oplKey) bool {
	if key.channel >= 0 && slots.owners[key.channel] == key {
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

func (slots *OPL2Slots) claim(key *oplKey, preferred int) bool {
	if slots == nil {
		if preferred < 0 || preferred >= 9 {
			key.channel = -1
			return false
		}

		key.channel = preferred
		return true
	}

	if key.channel >= 0 && key.channel < len(slots) && slots[key.channel] == key {
		return true
	}

	selected := -1
	if preferred >= 0 && preferred < len(slots) && (slots[preferred] == nil || !slots[preferred].keyOn) {
		selected = preferred
	} else {
		for slot, owner := range slots {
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
	o.chip, o.opl3, o.stereo = nil, nil, 0x30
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

	if device == o.chip && slots == o.slots && o.opl3 == nil {
		return
	}

	o.chip, o.slots, o.opl3 = device, slots, nil
	o.channel = -1
	if o.keyOn {
		o.DeferredAttack()
	}
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) BindOPL3(slots *OPL3Slots) {
	if slots == nil || slots == o.opl3 {
		return
	}

	o.chip, o.slots, o.opl3 = slots.Chip, nil, slots
	o.channel = -1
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

	if o.opl3 != nil && !o.opl3.claim(&o.oplKey) || o.opl3 == nil && !o.slots.claim(&o.oplKey, o.preferred) {
		o.keyOn = false
		return
	}

	o.writePatch()
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) SetPatch(reg OPL2Registers, rate frequency.Frequency, level TVolume) {
	o.reg, o.baseFreq, o.defaultVolume = reg, rate, level
	if o.chip != nil && o.channel >= 0 {
		o.writePatch()
	}
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) SetOPLPan(pan int) {
	if o.opl3 == nil {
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

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) writePatch() {
	// calculate the register addressing information
	mod := o.getChannelIndex(o.channel)
	car := mod + 0x03
	ch := o.chip

	// send the voice details out to the chip
	ch.WriteReg(0x20|mod, o.reg.Mod.Reg20)
	ch.WriteReg(0x40|mod, o.reg.Mod.Reg40)
	ch.WriteReg(0x60|mod, o.reg.Mod.Reg60)
	ch.WriteReg(0x80|mod, o.reg.Mod.Reg80)
	ch.WriteReg(0xE0|mod, o.reg.Mod.RegE0)

	ch.WriteReg(0x20|car, o.reg.Car.Reg20)
	ch.WriteReg(0x40|car, o.reg.Car.Reg40)
	ch.WriteReg(0x60|car, o.reg.Car.Reg60)
	ch.WriteReg(0x80|car, o.reg.Car.Reg80)
	ch.WriteReg(0xE0|car, o.reg.Car.RegE0)

	o.writeC0()
}

// DeferredRelease deactivates the key-on bit
func (o *OPL2[TPeriod, TMixingVolume, TVolume]) DeferredRelease() {
	o.keyOn = false
	if o.chip != nil && o.channel >= 0 {
		o.chip.WriteReg(0xB0|o.channelRegister(), o.regB0)
	}
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) Cut() {
	o.DeferredRelease()
	if o.chip == nil || o.channel < 0 {
		return
	}

	mod := o.getChannelIndex(o.channel)
	o.chip.WriteReg(0x40|mod, o.reg.Mod.Reg40|63)
	o.chip.WriteReg(0x40|(mod+3), o.reg.Car.Reg40|63)
	if o.opl3 != nil {
		o.opl3.owners[o.channel] = nil
	} else if o.slots != nil {
		o.slots[o.channel] = nil
	}

	o.channel = -1
}

// Advance advances the playback
func (o *OPL2[TPeriod, TMixingVolume, TVolume]) Advance(carVol volume.Volume, period TPeriod) {
	if o.chip == nil || o.channel < 0 {
		return
	}

	// calculate the register addressing information
	index := o.channelRegister()
	mod := o.getChannelIndex(o.channel)
	car := mod + 0x03
	ch := o.chip

	modLevel, carLevel := o.levels(carVol)

	// send the voice details out to the chip
	ch.WriteReg(0x40|mod, modLevel)
	ch.WriteReg(0x40|car, carLevel)

	if o.keyOn {
		freq, block := o.periodToFreqBlock(period, o.baseFreq)
		low, high := o.freqBlockToRegA0B0(freq, block)
		o.regB0 = high
		ch.WriteReg(0xA0|index, low)
		ch.WriteReg(0xB0|index, high|0x20)
	}
}

func (o OPL2[TPeriod, TMixingVolume, TVolume]) Clone() Voicer[TPeriod, TMixingVolume, TVolume] {
	m := o
	m.channel = -1
	m.keyOn = false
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
	if o.reg.RegC0&1 != 0 {
		mod = o.calc40(mod, gain)
	}

	return mod, o.calc40(o.reg.Car.Reg40, gain)
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) calc40(reg40 uint8, vol volume.Volume) uint8 {
	level := int(math.Round(float64(min(max(vol, 0), 1)) * 63))
	if level == 63 {
		return reg40
	}

	if level != 0 {
		level++
	}

	return reg40&0xc0 | uint8(63-(63-int(reg40&63))*level/64)
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) periodToFreqBlock(p TPeriod, baseFreq frequency.Frequency) (uint16, uint8) {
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
