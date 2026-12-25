package plugin

import (
	"encoding/binary"
	"math"
	"slices"
	"testing"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
)

func savedDMO(id uint32, params ...float32) *filter.SavedPlugin {
	saved := &filter.SavedPlugin{Data: make([]byte, 4+len(params)*4)}
	copy(saved.Type[:], "OMXD")
	binary.LittleEndian.PutUint32(saved.Unique[:], id)
	for index, value := range params {
		binary.LittleEndian.PutUint32(saved.Data[4+4*index:], math.Float32bits(value))
	}

	return saved
}

func splitCheck(t *testing.T, saved *filter.SavedPlugin, input []mixing.StereoFrame, rate int) []mixing.StereoFrame {
	t.Helper()
	full, split := make([]mixing.StereoFrame, len(input)), make([]mixing.StereoFrame, len(input))
	context := Context{Rate: rate, BPM: 125}
	NewBuiltin(saved).Process(input, full, context)
	processor := NewBuiltin(saved)
	for start := 0; start < len(input); start += 37 {
		end := min(len(input), start+37)
		processor.Process(input[start:end], split[start:end], context)
	}

	if !slices.Equal(full, split) {
		t.Fatalf("%s: discontinuity across blocks",
			BuiltinName(saved))
	}

	return full
}

func TestDefaultParameters(t *testing.T) {
	saved := savedDMO(0xef011f79, 0.75, float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1)), 1, 0.25)
	valid := saved.Data
	saved.Data = append(valid, 42)
	if got := NewBuiltin(saved).(*compressor).values; !slices.Equal(got, []float32{0.75, 0, 0, 0, 1, 0.25}) {
		t.Fatal("restored parameters", got)
	}

	defaults := NewBuiltin(savedDMO(0xef011f79)).(*compressor).values
	saved.Data = valid[:len(valid)-1]
	if got := NewBuiltin(saved).(*compressor).values; !slices.Equal(got, defaults) {
		t.Fatal("short array changed defaults", got)
	}

	saved.Data = valid
	saved.Data[0] = 1
	if got := NewBuiltin(saved).(*compressor).values; !slices.Equal(got, defaults) {
		t.Fatal("unsupported type changed defaults", got)
	}

	const delay = 499.0 / 1999
	want := filter.EchoFilterSettings{WetDryMix: 0.5, Feedback: 0.5, LeftDelay: delay, RightDelay: delay}
	if got := RestoreEcho(saved.Data, 0x01270000); got != want {
		t.Fatal("unsupported Echo state changed defaults", got)
	}
}

func TestGargle(t *testing.T) {
	input := make([]mixing.StereoFrame, 145)
	for frame := range input {
		input[frame] = mixing.StereoFrame{1, -0.5}
	}

	for _, shape := range []float32{0, 1} {
		got := splitCheck(t, savedDMO(0xdafd8210, 1, shape), input, 9000)
		for frame, pair := range got {
			phase := frame % 9
			want := [...]volume.Volume{0, 0.25, 0.5, 0.75, 1.25, 1, 0.75, 0.5, 0.25}[phase]
			if shape == 1 {
				want = 0
				if phase < 4 {
					want = 1
				}
			}

			if pair != (mixing.StereoFrame{want, -want / 2}) {
				t.Fatalf("shape %v frame %d: %v",
					shape,
					frame,
					pair)
			}
		}
	}
}

func TestCompressor(t *testing.T) {
	input := make([]mixing.StereoFrame, 24000)
	for frame := range input {
		input[frame][1] = 0.003
		if frame >= 4000 && frame < 6000 {
			input[frame][0] = 1
		}
	}
	for _, delay := range []float32{0, 1} {
		got := splitCheck(t, savedDMO(0xef011f79, 0.5, 0, 0, 0.5, 1, delay), input, 48000)
		if got[1][1] != 0 || got[2][1] == 0 || got[4000][1] >= got[3999][1] || got[6000][1] >= got[23000][1] || got[23000][1] < 0.0029 {
			t.Fatalf("delay %v: onset %v peak %v recovery %v",
				delay,
				got[4000],
				got[6000],
				got[23000])
		}
	}
}

func TestDMOFilters(t *testing.T) {
	for _, rate := range []int{24000, 48000} {
		for _, frequency := range []int{500, 6000} {
			for _, level := range []float64{0.01, 0.25, 1} {
				input := make([]mixing.StereoFrame, 4096)
				for frame := range input {
					input[frame][0] = volume.Volume(level * math.Sin(2*math.Pi*float64(frame*frequency)/float64(rate)))
				}

				for _, gain := range []float32{0, 0.5, 1} {
					got := splitCheck(t, savedDMO(0x120ced89, (float32(frequency)-80)/15920, 0.3, gain), input, rate)
					var energy, dry float64
					for frame := 2048; frame < len(input); frame++ {
						if got[frame][1] != 0 {
							t.Fatal("EQ stereo leak")
						}

						energy += float64(got[frame][0] * got[frame][0])
						dry += float64(input[frame][0] * input[frame][0])
					}

					if math.Abs(10*math.Log10(energy/dry)-float64(gain-0.5)*30) > 0.01 {
						t.Fatalf("EQ level ratio %v",
							energy/dry)
					}
				}

				saved := savedDMO(0xef114c90, 0.8, 0.7, 0.9, 0.3, 0.4)
				got := splitCheck(t, saved, input, rate)
				processor := NewBuiltin(saved).(*distortion)
				processor.Process(input, input, Context{Rate: rate})
				if !slices.Equal(got, input) || got[1][0] == 0 || got[1][1] != 0 {
					t.Fatal("distortion level or stereo history")
				}

				processor.PositionChanged()
				clear(input)
				processor.Process(input, got, Context{Rate: rate})
				if !slices.Equal(got, input) {
					t.Fatal("distortion state not reset")
				}
			}
		}
	}

	equalizer := NewBuiltin(savedDMO(0x120ced89, 1, 1, 1)).(*paramEQ)
	equalizer.Process([]mixing.StereoFrame{{1, 0}}, make([]mixing.StereoFrame, 1), Context{Rate: 48000})
	equalizer.Process(nil, nil, Context{Rate: 24000})
	if equalizer.values[0] != float32(7920.0/15920) || equalizer.state != ([2][4]float32{}) {
		t.Fatal("EQ rate clamp or history")
	}
}

func TestModulatedDelay(t *testing.T) {
	impulse := make([]mixing.StereoFrame, 512)
	impulse[0][0] = 1
	for _, feedback := range []float32{0, 1} {
		for _, test := range []struct {
			id      uint32
			version uint32
			tap     int
			stereo  bool
		}{
			{0xefe6629c, 0, 162, false},
			{0xefca3d92, 0x01270041, 34, true},
			{0xefca3d92, 0x01270042, 34, false},
			{0xefca3d92, 0x01300045, 34, false},
			{0xefca3d92, 0x01300046, 34, true},
		} {
			saved := savedDMO(test.id, 1, 0, 0, 0, 0, feedback, 1)
			saved.Version = test.version
			frames := splitCheck(t, saved, impulse, 8000)
			want := mixing.StereoFrame{0.5, 0.5}
			if test.stereo {
				want = mixing.StereoFrame{1, 0}
			}

			if frames[test.tap] != want || frames[2*test.tap][0] != want[0]*volume.Volume((feedback*198-99)/100) {
				t.Fatalf("%+v: first %v feedback %v",
					test,
					frames[test.tap],
					frames[2*test.tap])
			}
		}
	}

	saved := savedDMO(0xefca3d92, 0, 0, 0, 0, 0, 0, 0)
	if got := splitCheck(t, saved, impulse, 8000); got[0][0] != 0 || got[2][0] != 1 {
		t.Fatal("modern dry delay")
	}

	copy(saved.Library[:], "Flanger (Legacy)")
	if got := splitCheck(t, saved, impulse, 8000); got[0][0] != 1 {
		t.Fatal("legacy name")
	}

	tone := make([]mixing.StereoFrame, 8192)
	for frame := range tone {
		tone[frame][0] = volume.Volume(math.Sin(float64(frame) * 0.2))
	}

	for _, shape := range []float32{0, 1} {
		var previous []mixing.StereoFrame
		for phase := range 5 {
			got := splitCheck(t, savedDMO(0xefe6629c, 1, 0.8, 0.5, shape, float32(phase)/4, 0.5, 0.4), tone, 48000)
			if slices.Equal(got, previous) || (got[5000][0] == got[5000][1]) != (phase == 2) {
				t.Fatalf("shape %v phase %d",
					shape,
					phase)
			}

			previous = got
		}
	}
}
