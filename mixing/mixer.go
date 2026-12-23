package mixing

import (
	"slices"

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
			if len(stem.Data) == 0 || stem.Volume == 0 || stem.Pos >= end || stem.Pos <= start-len(stem.Data) {
				continue
			}

			gain := stem.PanMatrix.Apply(stem.Volume)
			for index := max(start, stem.Pos); index < min(end, stem.Pos+len(stem.Data)); index++ {
				sample := stem.Data[index-stem.Pos]
				if sample.Channels == 0 {
					continue
				}

				pair := gain.ApplyToMatrix(sample).AsStereo()
				sums[index-start][0] += int64(pair.Get(0) * MixScale)
				sums[index-start][1] += int64(pair.Get(1) * MixScale)
			}

			residuals := stem.residuals
			if len(residuals) > 0 && stem.Pos+residuals[0].frame < start {
				first, _ := slices.BinarySearchFunc(residuals, start-stem.Pos, compareResidualFrame)
				residuals = residuals[first:]
			}

			for _, residual := range residuals {
				index := stem.Pos + residual.frame
				if index >= end || residual.frame >= len(stem.Data) {
					break
				}

				if gain.Get(residual.lane) != 1 {
					continue
				}

				value := stem.Data[residual.frame].Get(residual.lane)
				if value == volume.Volume(residual.units)/MixScale {
					sums[index-start][residual.lane] += residual.units - int64(value*MixScale)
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
	var width outputWidth[MixBuffer]
	for _, rdata := range row {
		first := 0
		for index, cdata := range rdata {
			if cdata.outputWidth.apply != nil {
				width = cdata.outputWidth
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

	if width.gain != 0 && (len(width.prefix) > 0 || width.gain != 1) {
		for index := range *data {
			level := width.gain
			if index < len(width.prefix) {
				level = width.prefix[index]
			}

			sample := &(*data)[index]
			for lane := 0; lane < sample.Channels; lane++ {
				units := integerProduct(sample.StaticMatrix[lane], level)
				sample.StaticMatrix[lane] = volume.Volume(units) / MixScale
			}
		}
	}

	width.process(*data)
	if width.gain != 0 && width.gain != 1 {
		for index := range *data {
			(*data)[index] = (*data)[index].Apply(1 / width.gain)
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

// FlattenTo writes interleaved PCM across the supplied buffers in order.
func (m Mixer) FlattenTo(resultBuffers [][]byte, channels, samplesLen int, row []ChannelData, mixerVolume volume.Volume, sampleFormat sampling.Format) {
	var data MixBuffer
	data.Flatten(samplesLen, row)
	out := PCMOutput{Channels: channels, Gain: mixerVolume, Formatter: sampling.GetFormatter(sampleFormat)}
	out.writeBuffers(resultBuffers, data)
}
