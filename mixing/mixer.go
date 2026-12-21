package mixing

import (
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

// Mixer is a manager for mixing multiple single- and multi-channel samples into a single multi-channel output stream
type Mixer struct {
	Channels           int
	DisableBlockVoices bool
	Telemetry          *Telemetry
	scratch            *mixerScratch
}

type mixerScratch struct {
	mono  monoBuffer
	multi blockBuffer
}

func (m *Mixer) blockScratch() *mixerScratch {
	if m.scratch == nil {
		if m.Telemetry != nil {
			m.Telemetry.BufferGrowth++
		}

		m.scratch = new(mixerScratch)
	}
	return m.scratch
}

// NewMixBuffer returns a mixer buffer with a number of channels
// of preallocated sample data
func (m Mixer) NewMixBuffer(samples int) MixBuffer {
	return make(MixBuffer, samples)
}

// GetDefaultMixerVolume returns the default mixer volume value based on the number of mixed channels
// not to be confused with the number of output channels
func GetDefaultMixerVolume(numMixedChannels int) volume.Volume {
	return 1.0 / volume.Volume(numMixedChannels)
}

func (data *MixBuffer) Flatten(samplesLen int, row []ChannelData) {
	data.Reset(samplesLen)
	var width stereoWidth
	applyWidth := false
	for _, rdata := range row {
		for _, cdata := range rdata {
			if cdata.hasWidth {
				width, applyWidth = cdata.outputWidth, true
			}

			if cdata.Flush != nil {
				cdata.Flush()
			}

			if len(cdata.Data) > 0 {
				volMtx := cdata.PanMatrix.Apply(cdata.Volume)
				data.Add(cdata.Pos, cdata.Data, volMtx)
			}
		}
	}

	if applyWidth {
		for idx, sample := range *data {
			if sample.Channels == 2 || sample.Channels == 4 {
				(*data)[idx] = width.applyMatrix(sample)
			}
		}
	}
}

func (m Mixer) Flatten(samplesLen int, row []ChannelData, mixerVolume volume.Volume, sampleFormat sampling.Format) []byte {
	var data MixBuffer
	data.Flatten(samplesLen, row)
	return data.AppendPCM(nil, m.Channels, mixerVolume, sampling.GetFormatter(sampleFormat))
}

// FlattenToInts runs a flatten on the channel data into separate channel data of int32 variety
// these int32s still respect the bitsPerSample size
func (m Mixer) FlattenToInts(channels, samplesLen, bitsPerSample int, row []ChannelData, mixerVolume volume.Volume) [][]int32 {
	var data MixBuffer
	data.Flatten(samplesLen, row)
	return data.ToIntStream(channels, samplesLen, bitsPerSample, mixerVolume)
}

// FlattenTo will to a final saturation mix of all the row's channel data into a single output buffer
func (m Mixer) FlattenTo(resultBuffers [][]byte, channels, samplesLen int, row []ChannelData, mixerVolume volume.Volume, sampleFormat sampling.Format) {
	var data MixBuffer
	data.Flatten(samplesLen, row)
	data.ToRenderDataWithBufs(resultBuffers, samplesLen, mixerVolume, sampling.GetFormatter(sampleFormat))
}
