package mixing

import (
	"bytes"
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
