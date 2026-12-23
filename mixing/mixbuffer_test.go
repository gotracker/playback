package mixing

import (
	"bytes"
	"testing"
	"testing/synctest"

	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

type gatedSampleStream chan struct{}

func (release gatedSampleStream) GetSample(sampling.Pos) volume.Matrix {
	<-release
	return volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{0.5}}
}

func TestMixBufferFlushWaitsForLastSample(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		buffer := make(MixBuffer, 1)
		queue, flush := buffer.C()
		release := make(gatedSampleStream)
		queue <- SampleMixIn{
			Sample:    sampling.NewSampler(release, sampling.Pos{}, 1),
			StaticVol: 1,
			PanMatrix: volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{1}},
			MixLen:    1,
		}

		synctest.Wait()
		flushed := make(chan struct{})
		go func() {
			flush()
			close(flushed)
		}()
		synctest.Wait()
		select {
		case <-flushed:
			t.Error("flush returned while the final sample was blocked")
		default:
		}

		close(release)
		<-flushed
		flush()
		if got := buffer[0].Get(0); got != 0.5 {
			t.Fatalf("last sample: got %g, want 0.5",
				got)
		}
	})
}

func TestMixBufferAddBounds(t *testing.T) {
	src := MixBuffer{
		{Channels: 1, StaticMatrix: volume.StaticMatrix{1}},
		{Channels: 1, StaticMatrix: volume.StaticMatrix{2}},
		{Channels: 1, StaticMatrix: volume.StaticMatrix{3}},
	}

	gain := volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{0.5}}
	for pos, want := range map[int][2]volume.Volume{
		-4: {},
		-3: {},
		-1: {1, 1.5},
		0:  {0.5, 1},
		1:  {0, 0.5},
		2:  {},
		3:  {},
	} {
		dst := make(MixBuffer, 2)
		dst.Add(pos, src, gain)
		if got := [2]volume.Volume{dst[0].Get(0), dst[1].Get(0)}; got != want {
			t.Fatalf("offset %d: got %v, want %v",
				pos,
				got,
				want)
		}
	}

	MatrixMix(gain).Mix(nil, src)
}

func TestMixBufferZeroChannelFrames(t *testing.T) {
	gain := volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, 1}}
	signal := volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{0.25, -0.5}}
	src := make(MixBuffer, 3)
	src[1] = signal
	dst := MixBuffer{{}, {}, signal}

	MatrixMix(gain).Mix(dst, src)
	if dst[0] != (volume.Matrix{}) || dst[1] != signal || dst[2] != signal {
		t.Fatalf("mix with empty frames: got %+v",
			dst)
	}

	src.Reset(len(src))
	dst.Add(0, src, gain)
	if dst[0] != (volume.Matrix{}) || dst[1] != signal || dst[2] != signal {
		t.Fatalf("adding reset buffer changed destination: %+v",
			dst)
	}
}

func TestZeroChannelPremix(t *testing.T) {
	gain := volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, 1}}
	src := make(MixBuffer, 3)
	src[1] = volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{0.25, -0.5}}
	stems := ChannelData{{Data: src, PanMatrix: &gain, Volume: 1}}
	bus := StereoMixer{Frames: make([]StereoFrame, len(src))}
	if err := bus.AddPremix(stems[0]); err != nil {
		t.Fatal(err)
	}

	stems.UseIntegerStems()
	var flat MixBuffer
	flat.Flatten(len(src), []ChannelData{stems})
	for index, want := range []StereoFrame{{}, {0.25, -0.5}, {}} {
		pair := StereoFrame{flat[index].Get(0), flat[index].Get(1)}
		if bus.Frames[index] != want || pair != want {
			t.Fatalf("frame %d: direct %v, integer %v, want %v",
				index,
				bus.Frames[index],
				pair,
				want)
		}
	}
}

func TestIntegerOutputBounds(t *testing.T) {
	frames := []StereoFrame{{0.5, -0.25}, {1, -1}}
	src := MixBuffer{
		{Channels: 2, StaticMatrix: volume.StaticMatrix{1, -0.5}},
		{Channels: 2, StaticMatrix: volume.StaticMatrix{2, -2}},
	}

	var direct MixTarget[[]StereoFrame, [][]int32] = StereoIntOutput{BitsPerSample: 16}
	var premix MixTarget[MixBuffer, [][]int32] = IntOutput{BitsPerSample: 16, Gain: 0.5}
	for _, write := range []func([][]int32){
		func(dst [][]int32) { direct.MixTo(dst, frames) },
		func(dst [][]int32) { premix.MixTo(dst, src) },
		func(dst [][]int32) { src.WriteInts(dst, 16, 0.5) },
	} {
		write(nil)
		dst := [][]int32{{42, 42}, nil}
		write(dst)
		if dst[0][0] != 42 {
			t.Fatal("wrote a partial frame with an empty right lane")
		}

		dst[1] = []int32{42}
		write(dst)
		if dst[0][0] != 16384 || dst[1][0] != -8192 || dst[0][1] != 42 {
			t.Fatalf("uneven lanes: %v",
				dst)
		}

		quad := [][]int32{{42}, {42, 42}, {42}, {42}}
		write(quad)
		if quad[0][0] != 16384 || quad[1][0] != -8192 || quad[1][1] != 42 || quad[2][0] != 16384 || quad[3][0] != -8192 {
			t.Fatalf("quad lanes: %v",
				quad)
		}
	}

	if got := src.ToIntStream(2, 1, 16, 0.5); len(got[0]) != 1 || got[0][0] != 16384 || got[1][0] != -8192 {
		t.Fatalf("short integer stream: %v",
			got)
	}
}

func TestFragmentedPCMOutput(t *testing.T) {
	src := MixBuffer{
		{Channels: 2, StaticMatrix: volume.StaticMatrix{-0.754, 0.128}},
		{Channels: 2, StaticMatrix: volume.StaticMatrix{1.25, -1}},
	}

	for format := sampling.Format8BitUnsigned; format <= sampling.Format64BitBEFloat; format++ {
		formatter := sampling.GetFormatter(format)
		want := src.AppendPCM(nil, 2, 1, formatter)
		storage := make([]byte, len(want))
		buffers := make([][]byte, len(want))
		for index := range storage {
			buffers[index] = storage[index : index+1 : index+1]
		}

		allocs := testing.AllocsPerRun(50, func() {
			src.ToRenderDataWithBufs(buffers, len(src), 1, formatter)
		})
		if allocs != 0 || !bytes.Equal(storage, want) {
			t.Fatalf("format %d: %g allocations, got %x, want %x",
				format,
				allocs,
				storage,
				want)
		}

		clear(storage)
		src.ToRenderDataWithBufs(buffers, len(src), 1, struct{ sampling.Formatter }{formatter})
		if !bytes.Equal(storage, want) {
			t.Fatalf("formatter without EncodeSample, format %d: got %x, want %x",
				format,
				storage,
				want)
		}
	}
}

func TestToRenderDataWithBufs(t *testing.T) {
	src := MixBuffer{
		{Channels: 1, StaticMatrix: volume.StaticMatrix{0.5}},
		{Channels: 2, StaticMatrix: volume.StaticMatrix{-1, 0.25}},
	}

	formatter := sampling.GetFormatter(sampling.Format16BitLESigned)
	want := []byte{0, 0x20, 0, 0xc0, 0, 0x10}
	src.ToRenderDataWithBufs(nil, len(src), 0.5, formatter)
	for size := 0; size <= len(want)+1; size++ {
		storage := bytes.Repeat([]byte{0xa5}, len(want)+1)
		buffers := [][]byte{nil}
		for index := range size {
			buffers = append(buffers, storage[index:index+1], nil)
		}

		src.ToRenderDataWithBufs(buffers, len(src), 0.5, formatter)
		written := min(size, len(want))
		if !bytes.Equal(storage[:written], want[:written]) || storage[written] != 0xa5 {
			t.Fatalf("capacity %d: got %x, want prefix %x with untouched suffix",
				size,
				storage,
				want[:written])
		}
	}
}
