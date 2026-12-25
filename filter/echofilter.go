package filter

import (
	"math"
	"slices"

	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing/volume"
)

type EchoFilterSettings struct {
	WetDryMix  float32
	Feedback   float32
	LeftDelay  float32
	RightDelay float32
	PanDelay   float32
}

func (settings EchoFilterSettings) normalized() EchoFilterSettings {
	settings.WetDryMix = echoParameter(settings.WetDryMix)
	settings.Feedback = echoParameter(settings.Feedback)
	settings.LeftDelay = echoParameter(settings.LeftDelay)
	settings.RightDelay = echoParameter(settings.RightDelay)
	settings.PanDelay = float32(math.Round(float64(echoParameter(settings.PanDelay))))
	return settings
}

func (settings EchoFilterSettings) GetParameter(index int) (float32, bool) {
	params := settings.normalized()
	values := [...]float32{params.WetDryMix, params.Feedback, params.LeftDelay, params.RightDelay, params.PanDelay}
	if index < 0 || index >= len(values) {
		return 0, false
	}

	return values[index], true
}

func (settings *EchoFilterSettings) SetParameter(index int, value float32) bool {
	params := [...]*float32{&settings.WetDryMix, &settings.Feedback, &settings.LeftDelay, &settings.RightDelay, &settings.PanDelay}
	if index < 0 || index >= len(params) {
		return false
	}

	*params[index] = echoParameter(value)
	return true
}

type EchoFilterFactory struct {
	Reserved00 [4]byte
	EchoFilterSettings
}

func echoParameter(value float32) float32 {
	if value < 0 || math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
		return 0
	}

	return min(value, 1)
}

func (e *EchoFilterFactory) Factory() Factory {
	return func(instrument frequency.Frequency) Filter {
		echo := EchoFilter{
			EchoFilterSettings: e.EchoFilterSettings,
		}
		return &echo
	}
}

type echoFilterDelayInfo struct {
	buf   []volume.Volume
	delay int
}

//===========

type EchoFilter struct {
	EchoFilterSettings
	initialFeedback volume.Volume
	writePos        int
	pending         int
	delay           [2]echoFilterDelayInfo // L,R
	playbackRate    frequency.Frequency
}

func (e *EchoFilter) SetPlaybackRate(playback frequency.Frequency) {
	if e.playbackRate == playback {
		return
	}

	e.playbackRate = playback
	e.writePos, e.pending = 0, 0
	for side := range e.delay {
		e.delay[side].buf = make([]volume.Volume, max(1, int(float32(playback)*2)))
	}

	e.ApplySettings(e.EchoFilterSettings)
}

func (e *EchoFilter) ApplySettings(settings EchoFilterSettings) {
	e.EchoFilterSettings = settings.normalized()
	e.initialFeedback = volume.Volume(math.Sqrt(float64(1.0 - (e.Feedback * e.Feedback))))

	playbackRate := float32(e.playbackRate)
	bufferSize := len(e.delay[0].buf)

	for c, delayMs := range [2]float32{e.LeftDelay, e.RightDelay} {
		e.delay[c].delay = max(1, int((1+1999*delayMs)/1000*playbackRate))
	}

	if e.PanDelay == 1 && e.delay[0].delay == bufferSize {
		e.delay[0].delay = 0
	}
}

func (e *EchoFilter) Clone() Filter {
	clone := *e
	for i := range clone.delay {
		clone.delay[i].buf = slices.Clone(e.delay[i].buf)
	}

	return &clone
}

func (e *EchoFilter) ResetHistory() {
	e.writePos, e.pending = 0, 0
	for channel := range e.delay {
		clear(e.delay[channel].buf)
	}
}

func (e *EchoFilter) PendingFrames() int { return e.pending }

func (e *EchoFilter) Filter(dry volume.Matrix) volume.Matrix {
	e.filterChannels(dry.StaticMatrix[:dry.Channels])
	return dry
}

func (e *EchoFilter) FilterStereo(pair [2]volume.Volume) [2]volume.Volume {
	e.filterChannels(pair[:])
	return pair
}

func (e *EchoFilter) filterChannels(samples []volume.Volume) {
	bufferLen := len(e.delay[0].buf)
	if len(samples) == 0 || bufferLen == 0 {
		return
	}

	wetMix := volume.Volume(e.WetDryMix)
	dryMix := 1 - wetMix
	feedback := volume.Volume(e.Feedback)
	crossEcho := e.PanDelay > 0.5

	e.pending = max(0, e.pending-1)

	if e.writePos == bufferLen {
		e.writePos = 0
	}

	for channel, input := range samples {
		samples[channel] = dryMix.ApplySingle(input)
		if channel >= len(e.delay) {
			continue
		}

		readChannel := channel
		if crossEcho {
			readChannel = 1 - channel
		}
		read := &e.delay[readChannel]
		write := &e.delay[channel]

		readPos := e.writePos - read.delay
		if readPos < 0 {
			readPos += bufferLen
		}

		chnDelay := read.buf[readPos]

		chnOutput := input * e.initialFeedback
		chnOutput += chnDelay * feedback
		if math.Abs(float64(chnOutput)) < 1e-24 {
			chnOutput = 0
		} else if wetMix > 0 {
			e.pending = max(e.pending, write.delay)
		}

		write.buf[e.writePos] = chnOutput

		samples[channel] += chnDelay * wetMix
	}

	e.writePos++
}

func (e *EchoFilter) UpdateEnv(val uint8) {

}
