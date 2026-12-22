package pcm

import (
	"math"
	"testing"

	"github.com/gotracker/playback/mixing/volume"
)

func TestGetSampleBytes(t *testing.T) {
	cases := []struct {
		fmt SampleDataFormat
		exp int
	}{
		{SampleDataFormat8BitUnsigned, 1},
		{SampleDataFormat8BitSigned, 1},
		{SampleDataFormat16BitLEUnsigned, 2},
		{SampleDataFormat16BitBESigned, 2},
		{SampleDataFormat32BitLEFloat, 4},
		{SampleDataFormat64BitBEFloat, 8},
		{SampleDataFormatNative, 1},
	}

	for _, tt := range cases {
		if got := getSampleBytes(tt.fmt); got != tt.exp {
			t.Fatalf("fmt %v => %d, want %d", tt.fmt, got, tt.exp)
		}
	}
}

func TestConvertToSampleRange(t *testing.T) {
	for format := SampleDataFormat8BitUnsigned; format <= SampleDataFormat64BitBEFloat; format++ {
		scale := volume.Volume(32768)
		if getSampleBytes(format) == 1 {
			scale = 128
		}

		frames := []volume.Matrix{
			{Channels: 4, StaticMatrix: volume.StaticMatrix{-2, -1, 1, 2}},
			{Channels: 4, StaticMatrix: volume.StaticMatrix{-1.5 / scale, -.5 / scale, .5 / scale, 1.5 / scale}},
			{Channels: 1, StaticMatrix: volume.StaticMatrix{.5, 1, 1, 1}},
		}

		source := NewSampleNative(frames, len(frames), 4)
		converted, err := ConvertTo(source, format)
		if err != nil || converted.Format() != format {
			t.Fatalf("format %d: %v",
				format,
				err)
		}

		want := []volume.StaticMatrix{frames[0].StaticMatrix, frames[1].StaticMatrix, {.5}}
		if format <= SampleDataFormat16BitBESigned {
			want[0] = volume.StaticMatrix{-1, -1, 1 - 1/scale, 1 - 1/scale}
			want[1] = volume.StaticMatrix{-1 / scale, 0, 0, 1 / scale}
			if format == SampleDataFormat8BitUnsigned || format == SampleDataFormat16BitLEUnsigned || format == SampleDataFormat16BitBEUnsigned {
				want[1][0], want[1][1] = -2/scale, -1/scale
			}
		}

		for index, expected := range want {
			got, err := converted.Read()
			if err != nil || got.Channels != 4 || got.StaticMatrix != expected {
				t.Fatalf("format %d frame %d: %v, want %v, err %v",
					format,
					index,
					got,
					expected,
					err)
			}
		}
	}
}

func TestConvertToBounds(t *testing.T) {
	for _, source := range []Sample{nil, NewSampleNative(nil, -1, 1), NewSampleNative(nil, 1, 0), NewSampleNative(nil, 1, 5), NewSampleNative(nil, math.MaxInt, 4), NewSampleNative(nil, 1, 1)} {
		if _, err := ConvertTo(source, SampleDataFormat16BitLESigned); err == nil {
			t.Fatalf("accepted invalid source %v",
				source)
		}
	}
	if _, err := ConvertTo(NewSampleNative(nil, 0, 1), SampleDataFormatNative); err == nil {
		t.Fatal("invalid target accepted for empty sample")
	}
}
