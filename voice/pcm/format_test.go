package pcm

import (
	"encoding/base64"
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

func TestRawBase64(t *testing.T) {
	for format := SampleDataFormat8BitUnsigned; format <= SampleDataFormat64BitBEFloat; format++ {
		for channels := 1; channels <= len(volume.StaticMatrix{}); channels++ {
			stride := channels * getSampleBytes(format)
			data := make([]byte, stride*4+1)
			for index := range data {
				data[index] = byte(31*index + 9)
			}

			sample := NewSample(data, 2, channels, format)
			sample.Seek(1)
			want := base64.StdEncoding.EncodeToString(data[:2*stride])
			if sample.Base64() != want || sample.Tell() != 1 {
				t.Fatalf("format %d channels %d: trailing data or changed cursor",
					format,
					channels)
			}

			truncated := NewSample(data[:3*stride-1], math.MaxInt, channels, format)
			if truncated.Base64() != want || NewSample(data, 0, channels, format).Base64() != "" {
				t.Fatalf("format %d channels %d: incorrect complete frame bounds",
					format,
					channels)
			}

			decoded, err := DecodeBase64(channels, format, want)
			if err != nil || decoded.Format() != format || decoded.Channels() != channels || decoded.Length() != 2 || decoded.Base64() != want {
				t.Fatalf("format %d channels %d: round trip failed: %v",
					format,
					channels,
					err)
			}

			if NewSampleFromBase64(channels, format, want).Base64() != want {
				t.Fatal("legacy constructor changed the payload")
			}
		}
	}
}

func TestDecodeBase64Bounds(t *testing.T) {
	for _, test := range []struct {
		channels int
		format   SampleDataFormat
		encoded  string
	}{
		{0, SampleDataFormat8BitSigned, ""},
		{-1, SampleDataFormat8BitSigned, ""},
		{math.MaxInt, SampleDataFormat64BitLEFloat, ""},
		{1, SampleDataFormatNative, ""},
		{2, SampleDataFormat64BitBEFloat + 1, ""},
		{1, SampleDataFormat8BitSigned, "!"},
		{2, SampleDataFormat16BitLESigned, "AQI="},
		{1, SampleDataFormat16BitLESigned, "AQ=="},
	} {
		if sample, err := DecodeBase64(test.channels, test.format, test.encoded); sample != nil || err == nil {
			t.Fatalf("accepted %+v", test)
		}
	}

	empty, err := DecodeBase64(2, SampleDataFormat16BitLESigned, "")
	if err != nil || empty.Length() != 0 || empty.Base64() != "" {
		t.Fatalf("empty sample: %v",
			err)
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
