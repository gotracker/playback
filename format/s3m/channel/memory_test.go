package channel

import (
	"testing"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback"
)

func TestST3ParameterMemory(t *testing.T) {
	mem := Memory{Shared: &SharedMemory{}}
	command := func(code byte, param DataEffect) playback.Effect {
		return EffectFactory(&mem, Data{What: s3mfile.PatternFlagCommand, Command: code - '@', Info: param})
	}

	mem.Porta(0x12)
	command('S', 0x83)
	if got := command('S', 0); got != SetPanPosition(0x83) {
		t.Fatalf("S83 S00: %v",
			got)
	}

	command('D', 4)
	if got := command('E', 0); got != PortaDown(4) {
		t.Fatalf("D04 E00: %v",
			got)
	}

	command('J', 0x37)
	for code, want := range map[byte]playback.Effect{'D': VolumeSlideDown(0x37), 'E': PortaDown(0x37), 'F': PortaUp(0x37), 'J': Arpeggio(0x37), 'I': Tremor(0x37), 'Q': RetrigVolumeSlide(0x37), 'R': Tremolo(0x37)} {
		if got := command(code, 0); got != want {
			t.Fatalf("%c00: got %v want %v",
				code,
				got,
				want)
		}
	}

	if command('K', 0).(VibratoVolumeSlide).Effects[0] != VolumeSlideDown(0x37) || command('L', 0).(PortaVolumeSlide).Effects[0] != VolumeSlideDown(0x37) {
		t.Fatal("combined slide lost shared parameter")
	}

	if command('G', 0) != PortaToNote(0) || mem.Porta(0) != 0x12 {
		t.Fatal("shared parameter replaced tone portamento speed")
	}
}

func TestMemoryVibratoNibbles(t *testing.T) {
	var mem Memory
	vx, vy := mem.Vibrato(0x4f)
	if vx != 0x04 || vy != 0x0f {
		t.Fatalf("expected vibrato nibbles 0x04/0x0f, got 0x%02x/0x%02x", vx, vy)
	}
	// reuse last values
	vx, vy = mem.Vibrato(0)
	if vx != 0x04 || vy != 0x0f {
		t.Fatalf("expected vibrato memory reuse, got 0x%02x/0x%02x", vx, vy)
	}
}

func TestMemoryStartOrderReset(t *testing.T) {
	mem := Memory{Shared: &SharedMemory{ResetMemoryAtStartOfOrder0: true}}
	mem.Porta(0x22)
	mem.Vibrato(0x34)
	mem.Tremolo(0x56)
	mem.SampleOffset(0x78)
	mem.TempoDecrease(0x9a)
	mem.TempoIncrease(0xbc)
	mem.LastNonZero(0xde)

	mem.StartOrder0()

	if got := mem.Porta(0); got != 0 {
		t.Fatalf("expected porta reset to 0, got 0x%02x", got)
	}
	if vx, vy := mem.Vibrato(0); vx != 0 || vy != 0 {
		t.Fatalf("expected vibrato reset, got 0x%02x/0x%02x", vx, vy)
	}
	if vx, vy := mem.Tremolo(0); vx != 0 || vy != 0 {
		t.Fatalf("expected tremolo reset, got 0x%02x/0x%02x", vx, vy)
	}
	if got := mem.SampleOffset(0); got != 0 {
		t.Fatalf("expected sample offset reset, got 0x%02x", got)
	}
	if got := mem.TempoDecrease(0); got != 0 {
		t.Fatalf("expected tempo decrease reset, got 0x%02x", got)
	}
	if got := mem.TempoIncrease(0); got != 0 {
		t.Fatalf("expected tempo increase reset, got 0x%02x", got)
	}
	if got := mem.LastNonZero(0); got != 0 {
		t.Fatalf("expected last non-zero reset, got 0x%02x", got)
	}
}
