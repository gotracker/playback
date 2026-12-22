package mixing

import (
	"slices"
	"sync"

	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

// MixBuffer is a buffer of premixed volume data intended to
// be eventually sent out to the sound output device after
// conversion to the output format
type MixBuffer []volume.Matrix

func (m *MixBuffer) Reset(samples int) {
	*m = slices.Grow((*m)[:0], samples)[:samples]
	clear(*m)
}

func (m MixBuffer) AppendPCM(dst []byte, channels int, gain volume.Volume, formatter sampling.Formatter) []byte {
	return PCMOutput{Channels: channels, Gain: gain, Formatter: formatter}.MixTo(dst, m)
}

// C returns a channel and a function that flushes any outstanding mix-ins and closes the channel
func (m *MixBuffer) C() (chan<- SampleMixIn, func()) {
	ch := make(chan SampleMixIn, 32)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for d := range ch {
			m.MixInSample(d)
		}
	}()
	return ch, sync.OnceFunc(func() {
		close(ch)
		<-done
	})
}

// MixInSample mixes in a single sample entry into the mix buffer
func (m *MixBuffer) MixInSample(d SampleMixIn) {
	pos := d.MixPos
	for i := 0; i < d.MixLen; i++ {
		dry := d.Sample.GetSample()
		samp := dry.Apply(d.StaticVol)
		mixed := d.PanMatrix.ApplyToMatrix(samp)
		(*m)[pos].Accumulate(mixed)
		pos++
		d.Sample.Advance()
	}
}

// Add will mix in another MixBuffer's data
func (m *MixBuffer) Add(pos int, rhs MixBuffer, volMtx volume.Matrix) {
	if len(rhs) != 0 {
		MatrixMix(volMtx).Mix((*m)[pos:], rhs)
	}
}

// ToRenderData converts a mixbuffer into a byte stream intended to be
// output to the output sound device
func (m *MixBuffer) ToRenderData(samples int, channels int, mixerVolume volume.Volume, formatter sampling.Formatter) []byte {
	return m.AppendPCM(nil, channels, mixerVolume, formatter)
}

// ToIntStream converts a mixbuffer into an int stream intended to be
// output to the output sound device
func (m *MixBuffer) ToIntStream(outputChannels int, samples int, bitsPerSample int, mixerVolume volume.Volume) [][]int32 {
	data := make([][]int32, outputChannels)
	for c := range data {
		data[c] = make([]int32, samples)
	}
	m.WriteInts(data, bitsPerSample, mixerVolume)
	return data
}

func (m MixBuffer) WriteInts(dst [][]int32, bitsPerSample int, gain volume.Volume) {
	for idx, frame := range m {
		mixed := frame.Apply(gain).ToChannels(len(dst))
		for channel := range dst {
			dst[channel][idx] = mixed.Get(channel).ToIntSample(bitsPerSample)
		}
	}
}

// ToRenderDataWithBufs converts a mixbuffer into a byte stream intended to be
// output to the output sound device
func (m *MixBuffer) ToRenderDataWithBufs(outBuffers [][]byte, samples int, mixerVolume volume.Volume, formatter sampling.Formatter) {
	PCMOutput{Gain: mixerVolume, Formatter: formatter}.writeBuffers(outBuffers, *m)
}
