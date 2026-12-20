package flac

import (
	"bytes"
	"testing"

	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/voice/pcm"
	codec "github.com/mewkiz/flac"
	"github.com/mewkiz/flac/frame"
	"github.com/mewkiz/flac/meta"
)

func TestStreamInheritsFLACBitDepth(t *testing.T) {
	var encoded bytes.Buffer
	info := &meta.StreamInfo{SampleRate: 48000, NChannels: 1, BitsPerSample: 16, NSamples: 16, BlockSizeMin: 16, BlockSizeMax: 16}
	enc, err := codec.NewEncoder(&encoded, info)
	if err != nil {
		t.Fatal(err)
	}

	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}

	constantFrameWithInheritedDepth := []byte{
		0xff, 0xf8, 0x6a, 0x00, 0x00, 0x0f, 0x5b,
		0x00, 0x40, 0x00, 0x62, 0x1d,
	}

	encoded.Write(constantFrameWithInheritedDepth)
	stream, _, err := NewStream(bytes.NewReader(encoded.Bytes()), 0, pcm.StreamConfig{})
	if err != nil {
		t.Fatal(err)
	}

	defer stream.Close()
	if err := stream.Prime(t.Context(), 0); err != nil {
		t.Fatal(err)
	}

	want := volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{.5}}
	for index := range 16 {
		got, err := stream.ReadFrame(index)
		if err != nil || got != want {
			t.Fatalf("frame %d: got %v (%v), want %v", index, got, err, want)
		}
	}
}

func TestStreamSeeksAcrossFLACBlocks(t *testing.T) {
	var encoded bytes.Buffer
	info := &meta.StreamInfo{SampleRate: 48000, NChannels: 2, BitsPerSample: 16, NSamples: 192, BlockSizeMin: 64, BlockSizeMax: 64}
	enc, err := codec.NewEncoder(&encoded, info)
	if err != nil {
		t.Fatal(err)
	}

	var want [192]volume.Matrix
	for start := 0; start < len(want); start += 64 {
		block := &frame.Frame{Header: frame.Header{BlockSize: 64, SampleRate: 48000, Channels: frame.ChannelsLR, BitsPerSample: 16}}
		for lane := range 2 {
			samples := make([]int32, 64)
			for idx := range samples {
				samples[idx] = int32((start+idx)*128 - lane*32768)
				want[start+idx].Channels = 2
				want[start+idx].StaticMatrix[lane] = volume.Volume(samples[idx]) / 32768
			}

			block.Subframes = append(block.Subframes, &frame.Subframe{SubHeader: frame.SubHeader{Pred: frame.PredVerbatim}, Samples: samples, NSamples: 64})
		}

		if err := enc.WriteFrame(block); err != nil {
			t.Fatal(err)
		}
	}

	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}

	stream, rate, err := NewStream(bytes.NewReader(encoded.Bytes()), 0, pcm.StreamConfig{PageFrames: 47, Pages: 2})
	if err != nil {
		t.Fatal(err)
	}

	defer stream.Close()
	if rate != 48000 || stream.Length() != len(want) || stream.Channels() != 2 {
		t.Fatal("incorrect FLAC metadata")
	}

	for _, first := range []int{0, 47, 94, 141, 188, 47, 0, 188} {
		if err := stream.Prime(t.Context(), first); err != nil {
			t.Fatal(err)
		}

		for idx := first; idx < min(first+47, len(want)); idx++ {
			got, err := stream.ReadFrame(idx)
			if err != nil || got != want[idx] {
				t.Fatalf("frame %d: got %v (%v), want %v",
					idx,
					got,
					err,
					want[idx])
			}
		}
	}
}
