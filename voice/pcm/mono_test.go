package pcm

import (
	"bytes"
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

func BenchmarkNativeBase64(b *testing.B) {
	frames := make([]volume.Matrix, 4096)
	for index := range frames {
		frames[index] = volume.Matrix{
			Channels:     2,
			StaticMatrix: volume.StaticMatrix{0.375, -0.25},
		}
	}

	matrix := NewSampleNative(frames, len(frames), 2)
	packed, err := DecodeNative(matrix)
	if err != nil {
		b.Fatal(err)
	}

	for name, sample := range map[string]Sample{"Matrix": matrix, "Packed": packed} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				sample.Base64()
			}
		})
	}
}

func TestNegativeSampleSeek(t *testing.T) {
	data := []byte{32, 64}
	raw := NewSample(data, 2, 1, SampleDataFormat8BitSigned)
	packed, err := DecodeNative(raw)
	if err != nil {
		t.Fatal(err)
	}

	stream, err := NewPCMStream(bytes.NewReader(data), 2, 1, raw.Format(), StreamConfig{})
	if err != nil {
		t.Fatal(err)
	}

	defer stream.Close()
	if err := stream.Prime(t.Context(), 0); err != nil {
		t.Fatal(err)
	}

	for _, sample := range []Sample{raw, packed, stream} {
		sample.Seek(-2)
		if _, err := NewFrameReader(sample).ReadFrame(-1); err != ErrIndexOutOfRange || sample.Tell() != 0 {
			t.Fatalf("%T negative index: %v, cursor %d",
				sample,
				err,
				sample.Tell())
		}

		for index, want := range []volume.Volume{0.25, 0.5} {
			got, err := sample.Read()
			if err != nil || got.Get(0) != want || sample.Tell() != index+1 {
				t.Fatalf("%T frame %d: %v, %v, cursor %d",
					sample,
					index,
					got,
					err,
					sample.Tell())
			}
		}

		if _, err := sample.Read(); err != ErrIndexOutOfRange || sample.Tell() != 2 {
			t.Fatalf("%T read past end: %v, cursor %d",
				sample,
				err,
				sample.Tell())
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

func TestNativeFrameBounds(t *testing.T) {
	frames := []volume.Matrix{
		{Channels: 4, StaticMatrix: volume.StaticMatrix{1.25, -0.25, 0.75, -1.5}},
		{Channels: 1, StaticMatrix: volume.StaticMatrix{0.5, 1, 1, 1}},
		{Channels: 0, StaticMatrix: volume.StaticMatrix{1, 1, 1, 1}},
		{Channels: 4, StaticMatrix: volume.StaticMatrix{1, 1, 1, 1}},
	}

	source := NewSampleNative(frames, 3, 4)
	source.Seek(2)
	packed, err := DecodeNative(source)
	if err != nil {
		t.Fatal(err)
	}

	want, err := ConvertTo(source, SampleDataFormat64BitLEFloat)
	if err != nil {
		t.Fatal(err)
	}

	for _, sample := range []Sample{source, packed} {
		if sample.Base64() != want.Base64() {
			t.Fatalf("%T encoded inactive lanes or frames outside the sample",
				sample)
		}
	}

	if source.Tell() != 2 {
		t.Fatal("native conversion moved source cursor")
	}

	for index, values := range []volume.StaticMatrix{frames[0].StaticMatrix, {0.5}, {}} {
		got, err := packed.Read()
		if err != nil || got.Channels != 4 || got.StaticMatrix != values {
			t.Fatalf("frame %d: got %v, %v, want %v",
				index,
				got,
				err,
				values)
		}
	}

	if NewSampleNative(frames, 0, 4).Base64() != "" {
		t.Fatal("zero-length sample encoded backing frames")
	}

	if _, err := DecodeNative(nil); err != ErrIndexOutOfRange {
		t.Fatalf("nil source: %v",
			err)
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
