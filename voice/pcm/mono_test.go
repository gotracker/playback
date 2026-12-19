package pcm

import (
	"testing"

	"github.com/gotracker/playback/mixing/volume"
)

func TestPackedNativeReader(t *testing.T) {
	data := []byte{0, 127, 128, 255, 201, 16, 127, 33}
	for _, channels := range []int{1, 2, 4} {
		size := len(data) / channels
		raw := NewSample(data, size, channels, SampleDataFormat8BitSigned)
		frames := make([]volume.Matrix, size)
		for idx := range frames {
			frames[idx], _ = raw.Read()
		}

		raw.Seek(0)
		want := NewSampleNative(frames, size, channels)
		got, err := DecodeNative(raw)
		if err != nil || got.Length() != size || got.Channels() != channels ||
			got.Base64() != want.Base64() || got.Format() != want.Format() {
			t.Fatalf("native conversion failed for %d channel(s): %v", channels, err)
		}

		if _, ok := ViewMono(got); ok != (channels == 1) {
			t.Fatalf("unexpected mono view support for %d channels", channels)
		}

		for idx := size - 1; idx >= 0; idx-- {
			got.Seek(idx)
			frame, err := got.Read()
			if err != nil || frame != frames[idx] || got.Tell() != idx+1 {
				t.Fatalf("channels=%d frame=%d: %v (%v)", channels, idx, frame, err)
			}
		}

		got.Seek(size)
		if _, err := got.Read(); err != ErrIndexOutOfRange {
			t.Fatalf("invalid read at end of sample: %v", err)
		}
	}
}
