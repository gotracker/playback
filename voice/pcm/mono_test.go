package pcm

import (
	"testing"

	"github.com/gotracker/playback/mixing/volume"
)

func BenchmarkConvertTo(b *testing.B) {
	frames := make([]volume.Matrix, 4096)
	for index := range frames {
		frames[index] = volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{0.375, -0.25}}
	}

	source := NewSampleNative(frames, len(frames), 2)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := ConvertTo(source, SampleDataFormat16BitLESigned); err != nil {
			b.Fatal(err)
		}
	}
}

func TestLegacyReaderBounds(t *testing.T) {
	sample := NewSample([]byte{32, 64}, 2, 1, SampleDataFormat8BitSigned)
	sample.Seek(1)
	reader := NewFrameReader(struct{ Sample }{sample})
	for _, index := range []int{-1, sample.Length(), sample.Length() + 1} {
		got, err := reader.ReadFrame(index)
		if err != ErrIndexOutOfRange || got != (volume.Matrix{}) || sample.Tell() != 1 {
			t.Errorf("index %d: got %v, %v, cursor %d",
				index,
				got,
				err,
				sample.Tell())
		}
	}
}

func TestIndexedReadsDuringLegacySeek(t *testing.T) {
	frames := []volume.Matrix{
		{Channels: 1, StaticMatrix: volume.StaticMatrix{0.25}},
		{Channels: 1, StaticMatrix: volume.StaticMatrix{-0.5}},
	}

	matrix := NewSampleNative(frames, len(frames), 1)
	packed, err := DecodeNative(matrix)
	if err != nil {
		t.Fatal(err)
	}

	samples := []Sample{matrix, packed}
	for format := SampleDataFormat8BitUnsigned; format <= SampleDataFormat64BitBEFloat; format++ {
		matrix.Seek(1)
		converted, err := ConvertTo(matrix, format)
		if err != nil || matrix.Tell() != 1 {
			t.Fatalf("conversion %d moved the source cursor or failed: %v",
				format,
				err)
		}

		samples = append(samples, converted)
	}

	for _, sample := range samples {
		encoded, format := sample.Base64(), sample.Format()
		reader := NewFrameReader(sample)
		done := make(chan struct{})
		go func() {
			defer close(done)
			for idx := range 512 {
				sample.Seek(idx % 2)
				got, err := sample.Read()
				if err != nil || got != frames[idx%2] || sample.Tell() != idx%2+1 {
					t.Errorf("%T cursor read: %v, %v",
						sample,
						got,
						err)
					return
				}
			}
		}()
		for idx := range 512 {
			index := 1 - idx%2
			got, err := reader.ReadFrame(index)
			if err != nil || got != frames[index] || sample.Format() != format || sample.Base64() != encoded {
				t.Errorf("%T indexed read: %v, %v",
					sample,
					got,
					err)
				break
			}
		}

		<-done
		for _, bad := range []int{-1, len(frames)} {
			if _, err := reader.ReadFrame(bad); err != ErrIndexOutOfRange {
				t.Fatalf("%T index %d: %v",
					sample,
					bad,
					err)
			}
		}
	}
}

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
