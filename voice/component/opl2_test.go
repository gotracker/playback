package component

import (
	"slices"
	"testing"

	"github.com/gotracker/opl2"

	s3mPeriod "github.com/gotracker/playback/format/s3m/period"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
)

type testFM = OPL2[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume]

type oplWrites map[uint32]uint8

func (writes oplWrites) WriteReg(reg uint32, value uint8) { writes[reg] = value }

type rhythmWrites struct {
	oplWrites
	triggers []uint8
}

func (writes *rhythmWrites) WriteReg(reg uint32, value uint8) {
	writes.oplWrites[reg] = value
	if reg == 0xbd {
		writes.triggers = append(writes.triggers, value)
	}
}

func TestImportedFMPitchAndRelease(t *testing.T) {
	var base uint16
	for offset := range uint8(4) {
		for _, zeroHz := range []bool{false, true} {
			writes := make(oplWrites)
			var voice testFM
			patch := OPL2Registers{FNumberOffset: offset, ZeroHzStop: zeroHz}
			voice.Setup(nil, 8, patch, s3mPeriod.S3MAmigaConverter, 8363, 64)
			voice.BindOPL3(&OPL3Slots{Chip: writes})
			voice.DeferredAttack()
			for tick := range 3 {
				voice.Advance(1, 856)
				pitch := uint16(writes[0xa0]) | uint16(writes[0xb0]&3)<<8
				if offset == 0 && !zeroHz && tick == 0 {
					base = pitch
				}

				if pitch != base+uint16(offset) || writes[0xb0]&0x20 == 0 {
					t.Fatalf("offset %d: pitch %d",
						offset,
						pitch)
				}
			}

			low, high := writes[0xa0], writes[0xb0]&^0x20
			if zeroHz {
				low, high = 0, 0
			}

			voice.DeferredRelease()
			voice.Advance(1, 856)
			if writes[0xa0] != low || writes[0xb0] != high {
				t.Fatalf("zero Hz %t: released registers %x",
					zeroHz,
					writes)
			}
		}
	}
}

func TestOPL2Rhythm(t *testing.T) {
	writes := &rhythmWrites{oplWrites: make(oplWrites)}
	registers := writes.oplWrites
	rhythm := &OPL2Rhythm{Chip: writes}
	start := func(bit uint8, pitch period.Amiga) *testFM {
		patch := OPL2Registers{
			RhythmBit: bit, RegC0: 0x0e,
			Mod: OPL2Operator{Reg20: 0x21, Reg40: 0x41, Reg60: 0xf1, Reg80: 0x32, RegE0: 1},
			Car: OPL2Operator{Reg20: 0x22, Reg40: 0x82, Reg60: 0xe2, Reg80: 0x23, RegE0: 2},
		}

		current := new(testFM)
		current.Setup(nil, 8, patch, s3mPeriod.S3MAmigaConverter, 8363, 64)
		current.BindRhythm(rhythm)
		current.DeferredAttack()
		current.Advance(1, pitch)
		return current
	}

	var drums []*testFM
	for idx, test := range []struct {
		bit, mask uint8
		channel   uint32
		offsets   []uint32
	}{
		{16, 0x30, 6, []uint32{16, 19}},
		{8, 0x38, 7, []uint32{20}},
		{4, 0x3c, 8, []uint32{18}},
		{2, 0x3e, 8, []uint32{21}},
		{1, 0x3f, 7, []uint32{17}},
	} {
		clear(registers)
		drum := start(test.bit, period.Amiga(856+idx*30))
		drums = append(drums, drum)
		if registers[0xbd] != test.mask || registers[0xa0+test.channel] == 0 || registers[0xb0+test.channel] == 0 || registers[0xb0+test.channel]&0x20 != 0 {
			t.Fatalf("trigger %02x: %x",
				test.bit,
				registers)
		}

		for offset := uint32(16); offset <= 21; offset++ {
			want := []uint8{0x21, 0x41, 0xf1, 0x32, 1}
			if offset >= 19 {
				want = []uint8{0x22, 0x82, 0xe2, 0x23, 2}
			}

			for pos, base := range []uint32{0x20, 0x40, 0x60, 0x80, 0xe0} {
				got, set := registers[base+offset]
				if set != slices.Contains(test.offsets, offset) || set && got != want[pos] {
					t.Fatalf("trigger %02x operator %d: %x",
						test.bit,
						offset,
						registers)
				}
			}
		}
	}

	clear(registers)
	drums[1].Advance(1, 886)
	if _, updated := registers[0xa7]; updated {
		t.Fatal("held snare overwrote new hi-hat pitch")
	}

	drums[1].DeferredRelease()
	if registers[0xbd] != 0x37 {
		t.Fatal("snare release affected another drum")
	}

	clear(registers)
	drums[2].Cut()
	if registers[0xbd] != 0x33 || registers[0x52] != 0x7f || registers[0x55] != 0 {
		t.Fatalf("tom cut touched cymbal: %x",
			registers)
	}

	drums[4].DeferredAttack()
	drums[4].Advance(0, 856)
	if !slices.Equal(writes.triggers, []uint8{0x30, 0x38, 0x3c, 0x3e, 0x3f, 0x37, 0x33, 0x32, 0x33}) || registers[0x51] != 0x7f {
		t.Fatalf("hi-hat retrigger or level: %x %x",
			writes.triggers,
			registers)
	}

	replacement := start(1, 428)
	fresh := &OPL2Rhythm{Chip: make(oplWrites)}
	replacement.BindRhythm(fresh)
	drums[4].BindRhythm(fresh)
	drums[4].Cut()
	replacement.Advance(1, 428)
	if registers[0xbd] != 0x33 || registers[0x51] != 0x41 || fresh.triggers != 1 || fresh.owners[1] != &replacement.oplKey {
		t.Fatal("stale hi-hat owner cut a replacement")
	}

	for slot := range 7 {
		current := start(0, 856)
		if slot < 6 && current.channel != slot || slot == 6 && current.channel != -1 {
			t.Fatalf("melodic slot %d got channel %d",
				slot,
				current.channel)
		}
	}
}

func TestST3OPL3Channels(t *testing.T) {
	writes := make(oplWrites)
	slots := &OPL3Slots{Chip: writes, ST3: true}
	start := func(slot int) *testFM {
		current := new(testFM)
		patch := OPL2Registers{RegC0: 5, Car: OPL2Operator{RegE0: 7}}
		current.Setup(nil, slot, patch, s3mPeriod.TunedConverter, 8363, 64)
		current.BindOPL3(slots)
		current.DeferredAttack()
		current.SetOPLPan(0)
		current.Advance(1, 1712)
		return current
	}

	last := start(8)
	if writes[0xa8] != 0xac || writes[0xb8] != 0x2e || last.calc40(0, 48.0/64) != 15 {
		t.Fatalf("expected ST3 C-4 pitch and attenuation: %x",
			writes)
	}

	if last.channel != 8 || writes[0xc8] != 0x35 || writes[0xf5] != 3 || start(9).keyOn || start(-1).keyOn {
		t.Fatalf("expected mono A9 and no second bank: %x",
			writes)
	}

	replacement := start(8)
	last.Cut()
	if replacement.channel != 8 || writes[0xb8]&32 == 0 {
		t.Fatal("replacement did not retain A9")
	}
}

func TestOPL3Ownership(t *testing.T) {
	writes := make(oplWrites)
	slots := &OPL3Slots{Chip: writes}
	var voices [20]testFM
	for idx := range voices {
		current := &voices[idx]
		patch := OPL2Registers{RegC0: 0x0d, Mod: OPL2Operator{Reg20: 0x21}, Car: OPL2Operator{Reg20: 0x22}}
		current.Setup(nil, 0, patch, s3mPeriod.S3MAmigaConverter, 8363, 64)
		current.BindOPL3(slots)
		current.DeferredAttack()
		current.Advance(1, 856)
		if idx >= 18 {
			if current.channel != -1 || current.keyOn {
				t.Fatalf("voice %d stole a held slot",
					idx)
			}

			continue
		}

		bank := uint32(idx/9) << 8
		reg := bank + uint32(idx%9)
		operator := bank + uint32((idx%9)/3*8+idx%3)
		if current.channel != idx || writes[0x20+operator] != 0x21 || writes[0x23+operator] != 0x22 || writes[0xa0+reg] == 0 || writes[0xb0+reg]&32 == 0 || writes[0xc0+reg] != 0x3d {
			t.Fatalf("slot %d: %x",
				idx,
				writes)
		}
	}

	for _, test := range []struct {
		pan  int
		want uint8
	}{
		{84, 0x1d},
		{85, 0x3d},
		{170, 0x3d},
		{171, 0x2d},
	} {
		voices[17].SetOPLPan(test.pan)
		if writes[0x1c8] != test.want || writes[0xc8] != 0x3d {
			t.Fatalf("pan %d: %x",
				test.pan,
				writes)
		}
	}

	voices[9].DeferredRelease()
	voices[17].Cut()
	voices[18].DeferredAttack()
	voices[19].DeferredAttack()
	voices[19].Advance(1, 856)
	voices[9].Cut()
	if voices[18].channel != 17 || voices[19].channel != 9 || writes[0x1b0]&32 == 0 || writes[0x1b8]&32 != 0 || writes[0xb8]&32 == 0 {
		t.Fatalf("free/released reuse %d, %d: %x",
			voices[18].channel,
			voices[19].channel,
			writes)
	}

	voices[3].SetPatch(OPL2Registers{Mod: OPL2Operator{Reg40: 0x85}}, 8363, 64)
	voices[3].Cut()
	voices[1].Cut()
	if writes[0x48] != 0x85 || writes[0x4b] != 63 {
		t.Fatal("non-additive cut changed the modulator or left the carrier active")
	}

	voices[3].DeferredAttack()
	voices[1].DeferredAttack()
	if voices[3].channel != 3 || voices[1].channel != 1 {
		t.Fatal("simultaneous patch changes exchanged chip slots")
	}
}

func TestDualOPL2Ownership(t *testing.T) {
	pair := &DualOPL2{Left: opl2.NewChip(48000, false), Right: opl2.NewChip(48000, false)}
	start := func(pan int) *testFM {
		voice := new(testFM)
		voice.Setup(nil, 0, OPL2Registers{}, s3mPeriod.S3MAmigaConverter, 8363, 64)
		voice.BindDualOPL2(pair)
		voice.DeferredAttack()
		voice.SetOPLPan(pan)
		voice.Advance(1, 856)
		return voice
	}

	left, right := start(84), start(171)
	if !pair.Left.GetChannelByIndex(0).GetKeyOn() || !pair.Right.GetChannelByIndex(0).GetKeyOn() || left.dual[1].channel != -1 || right.dual[0].channel != -1 {
		t.Fatal("opposite notes must use independent slot zeroes")
	}

	left.SetOPLPan(85)
	left.Advance(1, 428)
	if !pair.Left.GetChannelByIndex(0).GetKeyOn() || !pair.Right.GetChannelByIndex(1).GetKeyOn() {
		t.Fatal("moving to center did not key both sides")
	}

	left.SetOPLPan(171)
	left.Advance(1, 428)
	if pair.Left.GetChannelByIndex(0).GetKeyOn() || !pair.Right.GetChannelByIndex(1).GetKeyOn() {
		t.Fatal("moving right did not free the left slot")
	}

	left.Clone().(*testFM).Cut()
	if !pair.Right.GetChannelByIndex(1).GetKeyOn() {
		t.Fatal("clone cut the original voice")
	}

	left.Cut()
	right.Cut()
	center := start(128)
	center.DeferredRelease()
	if pair.Left.GetChannelByIndex(0).GetKeyOn() || pair.Right.GetChannelByIndex(0).GetKeyOn() {
		t.Fatal("center release left a chip keyed")
	}

	for slot := range 9 {
		if start(0).dual[0].channel != slot || start(256).dual[1].channel != slot {
			t.Fatalf("missing independent slot %d",
				slot)
		}
	}

	center.Cut()
	if !pair.Left.GetChannelByIndex(0).GetKeyOn() || !pair.Right.GetChannelByIndex(0).GetKeyOn() {
		t.Fatal("stale center voice cut a replacement note")
	}

	extra := start(128)
	if extra.dual[0].channel >= 0 || extra.dual[1].channel >= 0 {
		t.Fatal("overflow stole a held note")
	}
}

func TestOPL2Ownership(t *testing.T) {
	chip := opl2.NewChip(49716, false)
	var slots OPL2Slots
	var voices [10]testFM
	operator := OPL2Operator{Reg20: 0x21, Reg60: 0xf0, Reg80: 1}
	for idx, preferred := range []int{0, 8, 0, 255, 0, 0, 0, 0, 0, 255} {
		current := &voices[idx]
		var patch OPL2Registers
		if idx < 2 {
			patch = OPL2Registers{Mod: operator, Car: operator}
		}

		current.Setup(nil, preferred, patch, s3mPeriod.S3MAmigaConverter, 8363, 64)
		current.Bind(chip, &slots)
		current.DeferredAttack()
		current.Advance(1, period.Amiga(856+idx*30))
	}

	if voices[1].channel != 8 || voices[9].channel != -1 {
		t.Fatalf("slots %d %d",
			voices[1].channel,
			voices[9].channel)
	}

	for slot := range slots {
		if !chip.GetChannelByIndex(uint32(slot)).GetKeyOn() {
			t.Fatalf("slot %d off",
				slot)
		}
	}

	frames := make([]int32, 512)
	chip.GenerateBlock2(512, frames)
	if slices.Max(frames) == slices.Min(frames) {
		t.Fatal("simultaneous melodic notes produced constant output")
	}

	voices[1].DeferredRelease()
	if chip.GetChannelByIndex(8).GetKeyOn() || !chip.GetChannelByIndex(0).GetKeyOn() {
		t.Fatal("slot eight not independent")
	}

	voices[9].DeferredAttack()
	voices[9].Advance(1, 428)
	voices[1].Cut()
	voices[0].DeferredRelease()
	if !chip.GetChannelByIndex(8).GetKeyOn() || chip.GetChannelByIndex(0).GetKeyOn() {
		t.Fatal("stale owner affected reuse")
	}
}

func TestOPL2Release(t *testing.T) {
	capture := func(mode int) []int32 {
		chip := opl2.NewChip(49716, false)
		var current testFM
		patch := OPL2Operator{Reg20: 0x21, Reg60: 0xf0, Reg80: 1}
		current.Setup(chip, 8, OPL2Registers{Mod: patch, Car: patch}, s3mPeriod.S3MAmigaConverter, 8363, 64)
		current.DeferredAttack()
		current.Advance(1, 856)
		chip.GenerateBlock2(137, nil)
		if mode != 0 {
			current.DeferredRelease()
		}

		if mode == 2 {
			current.DeferredAttack()
		}

		out := make([]int32, 256)
		for start := 0; start < len(out); start += 64 {
			pitch := period.Amiga(856)
			if mode == 1 {
				pitch = 428
			}

			current.Advance(1, pitch)
			chip.GenerateBlock2(64, out[start:])
		}

		return out
	}

	sustain, release, retrigger := capture(0), capture(1), capture(2)
	if !slices.Equal(sustain, release) || slices.Equal(release, retrigger) || slices.Max(release) == slices.Min(release) {
		t.Fatal("release lost pitch or restarted phase")
	}
}

func TestOPL2Calc40(t *testing.T) {
	opl := OPL2[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume]{}

	if got := opl.calc40(0x00, volume.Volume(1)); got != 0x00 {
		t.Fatalf("calc40(0x00, 1.0) = %d, want 0", got)
	}

	if got := opl.calc40(0x3f, volume.Volume(1)); got != 0x3f {
		t.Fatalf("calc40(0x3f, 1.0) = %d, want 63 (no attenuation)", got)
	}

	for gain, want := range map[int]byte{
		0:  63,
		1:  62,
		16: 47,
		32: 31,
		48: 16,
		63: 1,
		64: 0,
	} {
		opl.reg.Mod.Reg40, opl.reg.Car.Reg40 = 0x40, 0x80
		for _, connection := range []byte{0, 1} {
			opl.reg.RegC0 = connection
			mod, car := opl.levels(volume.Volume(gain) / 64)
			if car != 0x80|want || mod != 0x40|want*connection {
				t.Fatalf("gain %d algorithm %d: %02x %02x",
					gain,
					connection,
					mod,
					car)
			}
		}
	}
}

func TestOPL2FreqToFnumBlock(t *testing.T) {
	opl := OPL2[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume]{}

	fnum, block := opl.freqToFnumBlock(440.0)
	if block != 4 {
		t.Fatalf("freqToFnumBlock block = %d, want 4", block)
	}
	if fnum != 580 {
		t.Fatalf("freqToFnumBlock fnum = %d, want 580", fnum)
	}

	if low, high := opl.freqBlockToRegA0B0(fnum, block); low != 0x44 || high|0x20 != 0x32 {
		t.Fatalf("440 Hz: %02x %02x",
			low,
			high)
	}

	for octave, ceiling := range []int{48503, 97006, 194013, 388026, 776053, 1552107, 3104215, 6208431} {
		for offset := -1; offset <= 1; offset++ {
			num, bank := opl.freqToFnumBlock(float64(ceiling+offset) / 1000)
			wantBlock, wantNumber := octave, uint16(1023)
			if offset == 1 && octave < 7 {
				wantBlock++
				wantNumber = 512
			}

			low, high := opl.freqBlockToRegA0B0(num, bank)
			if int(bank) != wantBlock || num != wantNumber || int(high>>2) != wantBlock || uint16(high&3)<<8|uint16(low) != num {
				t.Fatalf("%d mHz: %d block %d registers %02x %02x",
					ceiling+offset,
					num,
					bank,
					low,
					high)
			}
		}
	}

	if fnum, block := opl.freqToFnumBlock(7000.0); fnum != 1023 || block != 7 {
		t.Fatalf("freqToFnumBlock high freq = (%d,%d), want (1023,7)",
			fnum,
			block)
	}
}

func TestOPL2Tuning(t *testing.T) {
	opl := OPL2[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume]{periodConverter: s3mPeriod.S3MAmigaConverter}
	for _, test := range []struct {
		pitch period.Amiga
		rate  frequency.Frequency
		block uint8
	}{
		{1712, 8363, 2},
		{856, 8363, 3},
		{428, 8363, 4},
		{856, 16726, 4},
	} {
		if num, block := opl.periodToFreqBlock(test.pitch, test.rate); num != 690 || block != test.block {
			t.Fatalf("%+v got %d block %d",
				test,
				num,
				block)
		}
	}
}
