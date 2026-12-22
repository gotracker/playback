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

func (data MixBuffer) addIntegerStems(stems ChannelData) {
	for start := 0; start < len(data); start += offsetBlockSize {
		var sums [offsetBlockSize]mixFrame
		end := min(start+offsetBlockSize, len(data))
		for _, stem := range stems {
			if len(stem.Data) == 0 || stem.Volume == 0 {
				continue
			}

			gain := stem.PanMatrix.Apply(stem.Volume)
			for index := max(start, stem.Pos); index < min(end, stem.Pos+len(stem.Data)); index++ {
				pair := gain.ApplyToMatrix(stem.Data[index-stem.Pos]).AsStereo()
				sums[index-start][0] += int32(pair.Get(0) * MixScale)
				sums[index-start][1] += int32(pair.Get(1) * MixScale)
			}

			for _, residual := range stem.residuals {
				index := stem.Pos + residual.frame
				if index < start || index >= end || residual.frame >= len(stem.Data) || gain.Get(residual.lane) != 1 {
					continue
				}

				value := stem.Data[residual.frame].Get(residual.lane)
				if value == volume.Volume(residual.units)/MixScale {
					sums[index-start][residual.lane] += residual.units - int32(value*MixScale)
				}
			}
		}

		for index, pair := range sums[:end-start] {
			data[start+index].Accumulate(volume.Matrix{
				Channels:     2,
				StaticMatrix: volume.StaticMatrix{volume.Volume(pair[0]) / MixScale, volume.Volume(pair[1]) / MixScale},
			})
		}
	}
}

func (data *MixBuffer) Flatten(samplesLen int, row []ChannelData) {
	data.Reset(samplesLen)
	var width stereoWidth
	applyWidth := false
	for _, rdata := range row {
		first := 0
		for index, cdata := range rdata {
			if cdata.hasWidth {
				width, applyWidth = cdata.outputWidth, true
			}

			if cdata.Flush != nil {
				cdata.Flush()
			}

			if cdata.integerStem {
				if index+1 == len(rdata) || !rdata[index+1].integerStem {
					data.addIntegerStems(rdata[first : index+1])
				}

				continue
			}

			first = index + 1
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
