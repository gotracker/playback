package load

import (
	"encoding/binary"
	"testing"
)

func TestFutureComposerPrograms(t *testing.T) {
	for _, modern := range []bool{false, true} {
		module := &futureModule{fc14: modern, frequency: make([]byte, 128), volume: make([]byte, 64)}
		copy(module.frequency, []byte{0xe2, 10, 0, 0xe8, 2, 0xe7, 1})
		copy(module.frequency[64:], []byte{0xe4, 11, 0x98, 12, 0xe0, 0})
		copy(module.volume, []byte{2, 0, 0, 0, 0, 40, 20, 0xe8, 2, 8, 0xe0, 5})
		var voice futureVoice
		voice.start(module, 12, 0)
		for tick, volume := range []byte{40, 40, 20, 20, 20, 20, 20, 8, 8, 40} {
			key, pitch := voice.tick(module)
			wave, expected := byte(10), 36
			if tick >= 3 {
				wave, expected = 11, 48
			}

			if voice.volume != volume || voice.wave != wave || key != expected || int(pitch) != 3424>>(expected/12-3) {
				t.Fatalf("FC14=%v tick %d: got volume %d, wave %d, key %d, period %d",
					modern,
					tick,
					voice.volume,
					voice.wave,
					key,
					pitch)
			}
		}
	}
}

func TestFutureComposerBends(t *testing.T) {
	module := &futureModule{fc14: true, frequency: make([]byte, 64), volume: make([]byte, 64)}
	copy(module.frequency, []byte{0xe2, 10, 0, 0xea, 2, 2, 0, 0xe1})
	copy(module.volume, []byte{1, 0, 0, 0, 0, 60, 0xea, 0xfc, 2, 8, 0xe1})
	var voice futureVoice
	voice.start(module, 24, 0)
	for tick, volume := range []byte{60, 56, 56, 52, 8, 8} {
		_, pitch := voice.tick(module)
		if voice.volume != volume || int(pitch) != 1712-min(2, (tick+1)/2)*8 {
			t.Fatalf("tick %d: volume %d period %d",
				tick,
				voice.volume,
				pitch)
		}
	}

	module.fc14 = false
	voice.start(module, 24, 0)
	voice.tick(module)
	key, _ := voice.tick(module)
	if key != 58 || voice.volume != 64 {
		t.Fatalf("SMOD interpreted EA as a slide: key %d volume %d",
			key,
			voice.volume)
	}
}

func TestFutureComposerProgramJumps(t *testing.T) {
	module := &futureModule{frequency: make([]byte, 64), volume: make([]byte, 64)}
	copy(module.frequency, []byte{0xe2, 10, 0, 0xe4, 11, 0, 0xe2, 12, 0xe1, 0xe1})
	copy(module.volume, []byte{1, 0, 0, 0, 0, 56, 40, 24, 0xe1})
	var voice futureVoice
	voice.start(module, 24, 0)
	for tick, want := range []byte{56, 40, 56, 40} {
		voice.tick(module)
		if voice.volume != want || tick >= 2 && voice.pitch != 0xe1 {
			t.Fatalf("tick %d: volume %d, pitch %d",
				tick,
				voice.volume,
				voice.pitch)
		}
	}

	copy(module.frequency, []byte{0xe7, 0})
	copy(module.volume[5:], []byte{0xe0, 5})
	voice.start(module, 24, 0)
	voice.tick(module)
	if voice.freqPos != 64 || voice.volPos != 64 {
		t.Fatal("cyclic script commands were not bounded")
	}
}

func TestFutureComposerHeldTranspose(t *testing.T) {
	for _, magic := range []string{"SMOD", "FC14"} {
		raw := futureFixture(magic)
		patterns := int(binary.BigEndian.Uint32(raw[8:]))
		order := raw[patterns-13 : patterns]
		order[0], order[1], order[12] = 1, 14, 0
		raw[patterns+64+2] = 0x49
		freq := int(binary.BigEndian.Uint32(raw[16:]))
		copy(raw[freq+64:], []byte{0xe2, 11, 0, 0xe1})
		vol := int(binary.BigEndian.Uint32(raw[24:]))
		copy(raw[vol+69:], []byte{64, 48, 32, 16, 0xe0, 5})
		player, _ := futurePlayer(t, raw)
		for tick := range 6 {
			if err := player.Advance(); err != nil {
				t.Fatal(err)
			}

			pitch, _ := player.GetChannelPeriod(0)
			level, _ := player.GetChannelVolume(0)
			if int(pitch) != 1712>>(tick/3) || int(level) != 64-16*(tick%4) {
				t.Fatalf("%s held note at tick %d: pitch %d, level %d",
					magic,
					tick,
					pitch,
					level)
			}
		}
	}
}

func TestFutureComposerModulation(t *testing.T) {
	for _, magic := range []string{"SMOD", "FC14"} {
		raw := futureFixture(magic)
		patterns := int(binary.BigEndian.Uint32(raw[8:]))
		raw[patterns-24] = 0xff
		copy(raw[patterns:], []byte{22, 0x81, 0, 2, 0, 0x40, 0x49, 0})
		freq := int(binary.BigEndian.Uint32(raw[16:]))
		copy(raw[freq:], []byte{0xe2, 10, 0, 0xe1})
		vol := int(binary.BigEndian.Uint32(raw[24:]))
		copy(raw[vol+2:], []byte{1, 2, 1, 48, 0xe1})
		player, _ := futurePlayer(t, raw)
		step := 8
		if magic == "SMOD" {
			step *= 2
		}

		for tick, vibrato := range []int{0, -1, -2, -2, -1, 0, 1, 2, 2} {
			if err := player.Advance(); err != nil {
				t.Fatal(err)
			}

			want := 1712 - step*min(3, 1+tick/2) + vibrato*16
			pitch, _ := player.GetChannelPeriod(0)
			level, _ := player.GetChannelVolume(0)
			if int(pitch) != want || level != 48 {
				t.Fatalf("%s tick %d: period %d, want %d; volume %d, want 48",
					magic,
					tick,
					pitch,
					want,
					level)
			}
		}
	}
}
