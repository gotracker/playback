package plugin

import (
	"math"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
)

type roomDelay struct {
	buffer      []float32
	cursor, tap int
}

func (line *roomDelay) read(offset int) float32 {
	return line.buffer[(line.cursor+offset)%len(line.buffer)]
}

type roomReverb struct {
	parameters
	rate, quality                     int
	dirty, remain                     bool
	previous                          mixing.StereoFrame
	lines                             [19]roomDelay
	history                           [19]float32
	early                             [2][6]int
	coeff                             [13][2]float32
	lateLevel                         [2]float32
	roomFilter, diffusion, earlyLevel float32
}

func (room *roomReverb) SetParameter(index int, value float32) bool {
	if index == 12 {
		value = float32(math.Round(float64(normalized(value)*3))) / 3
	}

	room.dirty = true
	return room.parameters.SetParameter(index, value)
}

func (room *roomReverb) reset(rate int) {
	room.rate, room.pending, room.remain = rate, 0, false
	room.history, room.previous = [19]float32{}, mixing.StereoFrame{}
	for index, ms := range [...]int{67, 62, 53, 43, 32, 22, 75, 69, 60, 48, 36, 25, 0, 3, 3, 407, 400, 10, 10} {
		length := rate * ms / 1000
		if index < 12 {
			length += 5
		} else if index == 15 || index == 16 {
			length++
		}

		length = max(length, 1)
		room.lines[index] = roomDelay{buffer: make([]float32, length), tap: length - 1}
	}
}

func (room *roomReverb) configure(rate int) {
	params := room.values
	room.quality = int(math.Round(float64(params[12] * 3)))
	if room.quality&2 == 0 {
		rate /= 2
	}

	if rate != room.rate {
		room.reset(rate)
	}

	room.dirty = false
	sampleRate := float32(rate)
	room.diffusion = params[9] * 100 * (0.618034 / 100)
	level := func(gain float32) float32 {
		return min(1, float32(math.Pow(10, float64(((params[0]*10000-10000)+gain)/2000))))
	}

	room.earlyLevel = level(params[5]*11000-10000) * 0.761
	high := float32(math.Pow(10, float64((params[1]*10000-10000)/1000)))
	frequency := 20 + params[11]*19980
	room.roomFilter = 0
	if high != 1 {
		cosine := min(float32(math.Cos(float64(frequency*(2*float32(math.Pi))/sampleRate))), 0.9999)
		disc := cosine*(high*high*cosine*4) + high*8 - high*high*4 - high*cosine*8
		room.roomFilter = normalized((cosine*(high+high) - 2 + float32(math.Sqrt(float64(max(disc, 0))))) / (high + high - 2))
	}

	initial, delay := params[6]*0.3, max(params[8]*0.1, 0.005)
	for index, ratio := range [...]float32{1, 1, 0, 0.1078, 0.1768, 0.2727, 0.3953, 0.5386, 0.6899, 0.8306, 0.94, 0.98} {
		room.early[index%2][index/2] = int((delay*ratio + initial) * sampleRate)
	}

	room.early[0][0] = int((delay + initial + 0.007) * sampleRate)
	density := min((params[10]*100/100+0.1)*0.9091, 1)
	for index := range 6 {
		factor := float32(math.Pow(float64(float32(0.93)), float64(index*(index+1)/2)))
		room.lines[index].tap = int(density * 67 / 1000 * sampleRate * factor)
		room.lines[6+index].tap = int(density * 75 / 1000 * sampleRate * factor)
	}

	room.lines[12].tap = int(0.01 * sampleRate)
	room.lines[13].tap, room.lines[14].tap = int(0.00325*sampleRate), int(0.00353*sampleRate)
	ratio := 0.1 + params[4]*1.9
	angle := 2 * float32(math.Pi) / sampleRate * frequency
	if ratio > 1 {
		angle = math.Pi
	}

	var energy [13]float32
	for index := range room.coeff {
		gain := float32(math.Pow(10, float64(float32(room.lines[index].tap)/sampleRate*(-60)/(0.1+params[3]*19.9)/20)))
		curve := (float32(math.Pow(float64(gain), float64(2-2/ratio))) - 1) / (1 - float32(math.Cos(float64(angle))))
		var damping float32
		if curve != 0 && math.Abs(float64(curve)) <= math.MaxFloat32 {
			linear := -2*curve - 2
			root := float32(math.Sqrt(float64(max(0, linear*linear-curve*curve*4))))
			damping = (root - linear) / (curve + curve)
			if math.Abs(float64(damping)) > 1 {
				damping = (-linear - root) / (curve + curve)
			}

			if math.IsNaN(float64(damping)) {
				damping = 0
			}
		}

		room.coeff[index] = [2]float32{gain, damping}
		diff := room.diffusion * room.diffusion
		power := gain * gain
		energy[index] = diff + power/(1-diff*power)*(1-diff)*(1-diff)
	}

	var total [2]float32
	product := [2]float32{1, 1}
	for stage, weight := range [...]float32{0.0225, 0.04, 0.1225, 0.1444, 0.1444, 0.1444} {
		if (stage == 2 || stage == 3) && room.quality&1 == 0 {
			continue
		}

		for side := range 2 {
			if stage == 4 {
				product[side] *= room.coeff[12][0] * room.coeff[12][0]
			}

			product[side] *= energy[side*6+5-stage]
			channel := side
			if stage == 4 {
				channel = 1 - side
			}

			total[channel] += product[side] * weight
		}
	}

	for side := range 2 {
		room.lateLevel[side] = level(params[7]*12000-10000) * float32(math.Sqrt(float64((1-(product[0]+product[1])*0.5)/total[side])))
	}
}

func (room *roomReverb) diffuse(index int, sample float32) float32 {
	line := &room.lines[index]
	tap := line.read(line.tap)
	room.history[index] = (room.history[index]-tap)*room.coeff[index][1] + tap
	result := room.history[index]*room.coeff[index][0] + sample*room.diffusion
	line.buffer[line.cursor] = sample - result*room.diffusion
	return result
}

func (room *roomReverb) step(input mixing.StereoFrame) mixing.StereoFrame {
	var early, late [2]float32
	weights := [2][5]float32{{0.68, -0.5, -0.62, -0.5, -0.62}, {0.707, -0.6, -0.5, -0.6, -0.5}}
	for side, sample := range input {
		room.history[12+side] = (room.history[12+side]-float32(sample))*room.roomFilter + float32(sample)
		line := &room.lines[15+side]
		line.buffer[line.cursor] = room.history[12+side]
		for index, weight := range weights[side] {
			early[side] += weight * line.read(room.early[side][index+1])
		}

		if room.quality&1 != 0 {
			pass := &room.lines[13+side]
			value := pass.read(pass.tap) + early[side]*0.618034
			pass.buffer[pass.cursor] = early[side] - value*0.618034
			early[side] = value
		}

		room.history[15+side] += line.read(room.early[side][0])
	}

	left, right := -room.history[15]*0.707, room.history[16]*0.707
	for side, signal := range [2]float32{left + right, left - right} {
		base := side * 6
		for stage, weight := range [...]float32{-0.15, -0.2, 0.35, -0.38} {
			if stage == 2 && room.quality&1 == 0 {
				break
			}

			signal = room.diffuse(base+5-stage, signal)
			late[side] += weight * signal
		}

		line := &room.lines[17+side]
		line.buffer[line.cursor] = signal
		value := line.read(line.tap) * room.coeff[12][0]
		room.history[17+side] = (room.history[17+side]-value)*room.coeff[12][1] + value
		signal = room.diffuse(base+1, room.history[17+side])
		late[1-side] += signal * 0.38
		room.history[15+side] = room.diffuse(base, signal)
		late[side] -= room.history[15+side] * 0.38
	}

	for index := range room.lines {
		line := &room.lines[index]
		line.cursor--
		if line.cursor < 0 {
			line.cursor = len(line.buffer) - 1
		}
	}

	return mixing.StereoFrame{volume.Volume(early[0]*room.earlyLevel + late[0]*room.lateLevel[0]), volume.Volume(early[1]*room.earlyLevel + late[1]*room.lateLevel[1])}
}

func (room *roomReverb) Process(input, output []mixing.StereoFrame, context Context) {
	if room.dirty || room.rate != context.Rate>>(1-(room.quality>>1)) {
		room.configure(context.Rate)
	}

	for frame, pair := range input {
		room.pending = max(0, room.pending-1)
		if room.remain {
			output[frame], room.remain = room.previous, false
			continue
		}

		if pair != (mixing.StereoFrame{}) {
			room.pending = int(float32(context.Rate) * (0.61 + 39.8*room.values[3]) * max(1, 0.1+1.9*room.values[4]))
		}

		result := room.step(pair)
		if room.quality&2 == 0 {
			output[frame] = mixing.StereoFrame{(result[0] + room.previous[0]) * 0.5, (result[1] + room.previous[1]) * 0.5}
			room.previous, room.remain = result, true
		} else {
			output[frame] = result
		}
	}
}
