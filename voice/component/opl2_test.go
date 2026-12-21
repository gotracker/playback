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
