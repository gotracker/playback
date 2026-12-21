package mixing

import "testing"

func TestSongReverbOpenMPT(t *testing.T) {
	check := func(rate int, sse2 bool, want uint32) {
		t.Helper()
		room := NewSongReverb(rate, 8)
		room.sse2 = sse2
		var sum uint32
		for pos := range 16384 {
			var input StereoFrame
			if pos == 0 {
				input[0] = 0.5
			}

			out := room.Process(input)
			for _, value := range out {
				sum = sum*31 + uint32(int32(value*(1<<27)))
			}

			if pos == 96 || pos == 576 || pos == 2100 || pos == 8256 || pos == 16383 {
				t.Logf("%d %d=(%d,%d)/%08x",
					rate,
					pos,
					int32(out[0]*(1<<27)),
					int32(out[1]*(1<<27)),
					sum)
			}
		}

		if sum != want {
			t.Errorf("%d Hz SSE2=%t: got %08x, OpenMPT 76762f7a7: %08x",
				rate,
				sse2,
				sum,
				want)
		}
	}

	for rate, sums := range map[int][2]uint32{
		8000:   {0x29865b0b, 0x340465f1},
		22050:  {0xc20b9c72, 0x8b8fed8b},
		44100:  {0x3404039e, 0xbaabc844},
		48000:  {0xb165921f, 0xe42b7ca8},
		88200:  {0xd8f65706, 0x721b3935},
		96000:  {0x850a8d15, 0x7d879d9e},
		192000: {0x9d44f16f, 0x77f5da58},
	} {
		check(rate, false, sums[0])
		check(rate, true, sums[1])
	}

	check(44170, true, 0x8f54e18d)
}

func TestSongReverbSendLifetime(t *testing.T) {
	room := NewSongReverb(8000, 8)
	frames := make([]StereoFrame, 127)
	frames[0][0] = 0.5
	room.ProcessSend(frames, true)
	if frames[96][0] <= 0 || room.PendingFrames() != 40000 {
		t.Fatalf("impulse %v, pending %d",
			frames[96],
			room.PendingFrames())
	}

	clear(frames)
	room.ProcessSend(frames, false)
	if room.PendingFrames() != 40000-len(frames) {
		t.Fatalf("draining send extended the tail: %d",
			room.PendingFrames())
	}

	clear(frames)
	room.ProcessSend(frames, true)
	if room.PendingFrames() != 40000 {
		t.Fatalf("silent active send did not refresh decay: %d",
			room.PendingFrames())
	}

	silence := make([]StereoFrame, 40001)
	room.ProcessSend(silence, false)
	if room.PendingFrames() != 0 || silence[40000] != (StereoFrame{}) {
		t.Fatal("plate did not stop after the last send")
	}
}

func TestSongReverbPlate(t *testing.T) {
	room := NewSongReverb(48000, 8)
	room.sse2 = false
	if room.lateDelay != 480 || room.decay != 19432 || room.damping != 26520 {
		t.Fatalf("plate delay %d, decay %d, damping %d",
			room.lateDelay,
			room.decay,
			room.damping)
	}

	if dry := room.Process(StereoFrame{0.5, 0}); dry != (StereoFrame{0.4375, 0}) {
		t.Fatalf("dry %v",
			dry)
	}

	var power [3]float64
	for frame := 1; frame <= 240000; frame++ {
		out := room.Process(StereoFrame{})
		if frame < 96 && out != (StereoFrame{}) || frame == 96 && out != (StereoFrame{3492522.0 / (1 << 27), 0}) {
			t.Fatalf("frame %d: reflection %g, %g (lowpass %d)",
				frame,
				out[0],
				out[1],
				room.lowpass)
		}

		if frame == 355 && (out[1] >= 0 || out[0] <= 0) {
			t.Fatalf("cross reflection %v",
				out)
		}

		if frame == 576 {
			early := room.late[frame]
			late := plateFrame{room.last[0] - early[0]*2048, room.last[1] - early[1]*2048}
			if late != (plateFrame{1101642, 554826}) {
				t.Fatalf("first late reflection %v",
					late)
			}
		}

		if frame >= 6000 && frame < 42000 {
			power[(frame-6000)/12000] += float64(out[0]*out[0] + out[1]*out[1])
		}
	}

	if power[0] <= power[1] || power[1] <= power[2] || power[2] <= 0 || room.PendingFrames() != 0 || room.Process(StereoFrame{}) != (StereoFrame{}) {
		t.Fatalf("late response %v, pending %d",
			power,
			room.PendingFrames())
	}
}
