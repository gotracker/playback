package mixing

import (
	"bytes"
	"math"
	"testing"

	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

type fakePanMixer struct {
	matrix volume.Matrix
	calls  int
}

func (p *fakePanMixer) ApplyToMatrix(mtx volume.Matrix) volume.Matrix {
	p.calls++
	return p.matrix.ApplyToMatrix(mtx)
}

func (p *fakePanMixer) Apply(v volume.Volume) volume.Matrix {
	p.calls++
	return p.matrix.Apply(v)
}

func TestMixableBlocks(t *testing.T) {
	var stereo Mixable[[]StereoFrame] = StereoSum{}
	var matrix Mixable[MixBuffer] = MatrixMix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, 1}}
	var direct MixTarget[[]StereoFrame, []byte] = StereoPCM16LE{}
	var premix MixTarget[MixBuffer, []byte] = PCMOutput{Channels: 2, Gain: 1, Formatter: sampling.GetFormatter(sampling.Format16BitLESigned)}
	frames := []StereoFrame{{0.25, -0.25}, {1, 1}}
	stereo.Mix(frames, []StereoFrame{{0.25, -0.25}})
	buffer := MixBuffer{{Channels: 2, StaticMatrix: volume.StaticMatrix{0.25, -0.25}}, {Channels: 2, StaticMatrix: volume.StaticMatrix{1, 1}}}
	matrix.Mix(buffer, MixBuffer{{Channels: 2, StaticMatrix: volume.StaticMatrix{0.25, -0.25}}})
	want := []byte{42, 0, 0x40, 0, 0xc0, 0xff, 0x7f, 0xff, 0x7f}
	storage := make([]byte, 1, len(want))
	storage[0] = 42
	for _, got := range [][]byte{direct.MixTo(storage, frames), premix.MixTo([]byte{42}, buffer)} {
		if !bytes.Equal(got, want) {
			t.Fatalf("PCM: got %x, want %x",
				got,
				want)
		}
	}
	if !bytes.Equal(storage[:cap(storage)], want) {
		t.Fatal("stereo output did not reuse destination capacity")
	}
}

func cancellationStems(frames int) ChannelData {
	const input, level = 32767.0 / 32768, 1025.0 / 4096
	const rounded = 33586176.0 / MixScale
	unity := &volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, 1}}
	stems := ChannelData{
		{Data: make(MixBuffer, frames), Volume: 1},
		{Data: make(MixBuffer, frames), Volume: 1, PanMatrix: unity},
	}

	for frame := range frames {
		stems[0].Data[frame] = volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{input, -input}}
		stems[1].Data[frame] = volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{-rounded, rounded}}
	}

	ramp := StereoRamp{IntegerMixer: true, target: StereoFrame{level, level}}
	ramp.ApplyStem(&stems[0], unity)
	stems.UseIntegerStems()
	return stems
}

func TestIntegerStemBlockOffsets(t *testing.T) {
	const frames = 2*offsetBlockSize + 5
	stems := cancellationStems(frames)
	var flat MixBuffer
	for _, pos := range []int{math.MinInt, -3, 0, 3, offsetBlockSize, math.MaxInt} {
		stems[0].Pos, stems[1].Pos = pos, pos
		for range 2 {
			flat.Flatten(frames, []ChannelData{stems})
			for index, sample := range flat {
				var want volume.Volume
				if index >= pos && index < pos+frames {
					want = -1.0 / MixScale
				}

				if sample.Get(0) != want || sample.Get(1) != -want {
					t.Fatalf("offset %d, frame %d: %v, want %g and %g",
						pos,
						index,
						sample,
						want,
						-want)
				}
			}
		}
	}
}

func BenchmarkIntegerStemBlocks(b *testing.B) {
	const frames = 8 * offsetBlockSize
	row := []ChannelData{cancellationStems(frames)}
	flat := make(MixBuffer, frames)
	b.ReportAllocs()
	for b.Loop() {
		flat.Flatten(frames, row)
	}
}

func TestMonoDownmix(t *testing.T) {
	frames := []StereoFrame{{0.5, 0.5}, {1, -1}, {0.5, 0}, {-1, 0.5}}
	want := []int32{16384, 0, 8192, -8192}
	for index, frame := range frames {
		for _, channels := range []int{2, 4} {
			mono := frame.ToChannels(channels).AsMono()
			if mono.Channels != 1 || mono.Get(0).ToIntSample(16) != want[index] {
				t.Fatalf("%d channels, frame %d: %v",
					channels,
					index,
					mono)
			}
		}
	}

	quad := volume.Matrix{Channels: 4, StaticMatrix: volume.StaticMatrix{1, 0, -0.5, 0.25}}
	if got := quad.AsMono().Get(0); got != 0.1875 {
		t.Fatalf("unequal front/rear: %g",
			got)
	}

	for lane := range 4 {
		impulse := volume.Matrix{Channels: 4}
		impulse.Set(lane, 1)
		stereo := impulse.AsStereo()
		if stereo.Get(lane%2) != 0.5 || stereo.Get(1-lane%2) != 0 || impulse.AsMono().Get(0) != 0.25 || impulse.ToChannels(4) != impulse {
			t.Fatalf("quad lane %d: stereo %v, mono %v, quad %v",
				lane,
				stereo,
				impulse.AsMono(),
				impulse.ToChannels(4))
		}
	}

	mono := volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{1}}
	if got := mono.AsStereo().AsMono().Get(0); got != volume.StereoCoeff {
		t.Fatalf("equal-power upmix followed by mono: %g",
			got)
	}
}

func TestMixerFlattenAppliesPanAndVolume(t *testing.T) {
	pan := &fakePanMixer{matrix: volume.Matrix{StaticMatrix: volume.StaticMatrix{1, 0.5}, Channels: 2}}
	flushCalls := 0
	row := []ChannelData{
		{
			{
				Data: MixBuffer{
					{StaticMatrix: volume.StaticMatrix{1, 1}, Channels: 2},
					{StaticMatrix: volume.StaticMatrix{2, 2}, Channels: 2},
				},
				PanMatrix: pan,
				Volume:    0.5,
				Pos:       0,
				Flush:     func() { flushCalls++ },
			},
		},
	}

	m := Mixer{Channels: 2}
	out := m.Flatten(2, row, 1, sampling.Format8BitUnsigned)

	expected := []byte{0xBF, 0x9F, 0xFF, 0xBF}
	if !bytes.Equal(out, expected) {
		t.Fatalf("unexpected mixed data: got %v want %v", out, expected)
	}
	if flushCalls != 1 {
		t.Fatalf("flush should be invoked once, got %d", flushCalls)
	}
	if pan.calls != 1 {
		t.Fatalf("pan Apply should be called once, got %d", pan.calls)
	}
}

func TestReusableFlatten(t *testing.T) {
	pan := &fakePanMixer{matrix: volume.Matrix{StaticMatrix: volume.StaticMatrix{1, 0.5}, Channels: 2}}
	flushes := 0
	row := []ChannelData{
		{
			{
				Data: MixBuffer{
					{
						StaticMatrix: volume.StaticMatrix{-0.75, 0.25},
						Channels:     2,
					},
				},
				PanMatrix: pan,
				Pos:       1,
				Volume:    0.5,
				Flush:     func() { flushes++ },
			},
		},
	}

	var scratch MixBuffer
	var pcm []byte
	for _, size := range []int{3, 960, 2, 129} {
		scratch.Flatten(size, row)
		for _, format := range []sampling.Format{
			sampling.Format8BitSigned,
			sampling.Format8BitUnsigned,
			sampling.Format16BitLESigned,
			sampling.Format32BitLEFloat,
			sampling.Format64BitBEFloat,
		} {
			formatter := sampling.GetFormatter(format)
			var reference bytes.Buffer
			for _, frame := range scratch {
				stereo := frame.Apply(0.75).ToChannels(2)
				for _, sample := range stereo.StaticMatrix[:2] {
					if err := formatter.Write(&reference, sample); err != nil {
						t.Fatal(err)
					}
				}
			}

			pcm = scratch.AppendPCM(pcm[:0], 2, 0.75, formatter)
			legacy := scratch.ToRenderData(size, 2, 0.75, formatter)
			if !bytes.Equal(pcm, reference.Bytes()) || !bytes.Equal(legacy, reference.Bytes()) {
				t.Fatalf("PCM mismatch for format %v, size %d",
					format,
					size)
			}
		}
	}

	if flushes != 4 || pan.calls != 4 || scratch[0].Channels != 0 || scratch[1].Get(0) != -0.375 {
		t.Fatal("unexpected flush, pan or accumulation")
	}

	formatter := sampling.GetFormatter(sampling.Format16BitLESigned)
	ints := make([][]int32, 2)
	for lane := range ints {
		ints[lane] = make([]int32, 960)
	}

	if allocs := testing.AllocsPerRun(50, func() {
		scratch.Flatten(960, row)
		pcm = scratch.AppendPCM(pcm[:0], 2, 0.75, formatter)
		PCMOutput{Channels: 2, Gain: 0.75, Formatter: formatter}.writeBuffers([][]byte{pcm[:2], pcm[2:]}, scratch)
		scratch.WriteInts(ints, 16, 0.75)
	}); allocs != 0 {
		t.Fatalf("warmed conversion allocated %g objects", allocs)
	}
}

func BenchmarkPCMOutput(bench *testing.B) {
	const frames = 960
	pairs := make([]StereoFrame, frames)
	matrices := make(MixBuffer, frames)
	for index := range pairs {
		value := volume.Volume(index%257-128) / 128
		pairs[index] = StereoFrame{value, -value}
		matrices[index] = pairs[index].ToChannels(2)
	}

	pcm16 := sampling.GetFormatter(sampling.Format16BitLESigned)
	bench.Run("Premix16", func(bench *testing.B) {
		out := PCMOutput{Channels: 2, Gain: 0.75, Formatter: pcm16}
		dst := make([]byte, 0, frames*4)
		bench.ReportAllocs()
		for bench.Loop() {
			dst = out.MixTo(dst[:0], matrices)
		}
	})
	for _, test := range []struct {
		name string
		out  StereoPCMOutput
	}{
		{"StereoFloat32", StereoPCMOutput{Channels: 2, Formatter: sampling.GetFormatter(sampling.Format32BitLEFloat)}},
		{"Quad16", StereoPCMOutput{Channels: 4, Formatter: pcm16}},
	} {
		bench.Run(test.name, func(bench *testing.B) {
			dst := make([]byte, 0, frames*test.out.Channels*test.out.Formatter.Size())
			bench.ReportAllocs()
			for bench.Loop() {
				dst = test.out.MixTo(dst[:0], pairs)
			}
		})
	}
}

func TestMixerFlattenToInts(t *testing.T) {
	pan := &fakePanMixer{matrix: volume.Matrix{StaticMatrix: volume.StaticMatrix{1, 0.5}, Channels: 2}}
	row := []ChannelData{
		{
			{
				Data: MixBuffer{
					{StaticMatrix: volume.StaticMatrix{1, 1}, Channels: 2},
					{StaticMatrix: volume.StaticMatrix{2, 2}, Channels: 2},
				},
				PanMatrix: pan,
				Volume:    0.5,
				Pos:       0,
			},
		},
	}

	m := Mixer{Channels: 2}
	out := m.FlattenToInts(2, 2, 16, row, 1)

	if len(out) != 2 {
		t.Fatalf("expected 2 output channels, got %d",
			len(out))
	}

	expectedLeft := []int32{16384, 32767}
	expectedRight := []int32{8192, 16384}

	if !bytes.Equal(int32ToBytes(out[0]), int32ToBytes(expectedLeft)) {
		t.Fatalf("unexpected left channel: got %v want %v",
			out[0],
			expectedLeft)
	}

	if !bytes.Equal(int32ToBytes(out[1]), int32ToBytes(expectedRight)) {
		t.Fatalf("unexpected right channel: got %v want %v",
			out[1],
			expectedRight)
	}
}

func TestMixerFlattenToChannelLayout(t *testing.T) {
	row := []ChannelData{
		{
			{
				Data: MixBuffer{
					{Channels: 2, StaticMatrix: volume.StaticMatrix{0.5, -0.25}},
				},
				PanMatrix: volume.Matrix{
					Channels:     2,
					StaticMatrix: volume.StaticMatrix{1, 1},
				},
				Volume: 1,
				Pos:    1,
			},
		},
	}

	mixer := Mixer{Channels: 2}
	for _, channels := range []int{1, 2, 4} {
		for _, format := range []sampling.Format{sampling.Format8BitUnsigned, sampling.Format16BitLESigned, sampling.Format64BitBEFloat} {
			want := Mixer{Channels: channels}.Flatten(3, row, 0.75, format)
			for split := 0; split <= len(want); split++ {
				got := bytes.Repeat([]byte{0xa5}, len(want))
				mixer.FlattenTo([][]byte{got[:split:split], nil, got[split:]}, channels, 3, row, 0.75, format)
				if !bytes.Equal(got, want) {
					t.Fatalf("channels %d, format %v, split %d: got %x, want %x",
						channels,
						format,
						split,
						got,
						want)
				}
			}
		}
	}
}

func TestMixerFlattenToBuffers(t *testing.T) {
	pan := &fakePanMixer{matrix: volume.Matrix{StaticMatrix: volume.StaticMatrix{1, 0.5}, Channels: 2}}
	row := []ChannelData{
		{
			{
				Data: MixBuffer{
					{StaticMatrix: volume.StaticMatrix{1, 1}, Channels: 2},
					{StaticMatrix: volume.StaticMatrix{2, 2}, Channels: 2},
				},
				PanMatrix: pan,
				Volume:    0.5,
				Pos:       0,
			},
		},
	}

	bufA := make([]byte, 2)
	bufB := make([]byte, 2)

	m := Mixer{Channels: 2}
	m.FlattenTo([][]byte{bufA, bufB}, 2, 2, row, 1, sampling.Format8BitUnsigned)

	expectedA := []byte{0xBF, 0x9F}
	expectedB := []byte{0xFF, 0xBF}

	if !bytes.Equal(bufA, expectedA) {
		t.Fatalf("unexpected first buffer: got %v want %v", bufA, expectedA)
	}
	if !bytes.Equal(bufB, expectedB) {
		t.Fatalf("unexpected second buffer: got %v want %v", bufB, expectedB)
	}
}

// int32ToBytes provides a stable comparison helper without float rounding differences.
func int32ToBytes(in []int32) []byte {
	buf := bytes.Buffer{}
	for _, v := range in {
		// big endian is fine; we just need byte stability for comparison
		buf.Write([]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
	}
	return buf.Bytes()
}
