package load

import (
	"bytes"
	"encoding/binary"
	"testing"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	itPanning "github.com/gotracker/playback/format/it/panning"
	itPeriod "github.com/gotracker/playback/format/it/period"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/voice/component"
	"github.com/gotracker/playback/voice/pcm"
)

func sampleFrames(t *testing.T, samples []itfile.FullSample, key int, features ...feature.Feature) pcm.FrameReader {
	t.Helper()
	header := itfile.IMPIInstrument{GlobalVolume: 128}
	header.NoteSampleKeyboard[key] = itfile.NoteSample{Note: 60, Sample: 1}
	converted, err := convertITInstrumentToInstrument(&header, itPeriod.LinearConverter, samples, convertITInstrumentSettings{}, nil, features)
	if err != nil {
		t.Fatal(err)
	}

	data := converted[0].Inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
	if header := samples[0].Header; header.LoopEnd > header.LoopBegin {
		if pos, wrapped := data.Loop.CalcPos(int(header.LoopEnd), data.Sample.Length()); !wrapped || pos != int(header.LoopBegin) {
			t.Fatalf("loop end %d wrapped to %d, want %d",
				header.LoopEnd,
				pos,
				header.LoopBegin)
		}
	}

	return pcm.NewFrameReader(data.Sample)
}

func packedConstantBlock(depth, width, count, delta int) []byte {
	data := make([]byte, (depth+1+width*count+7)/8)
	position := 0
	put := func(value, bits int) {
		for bit := range bits {
			data[position/8] |= byte((value>>bit)&1) << (position % 8)
			position++
		}
	}

	put((1<<depth)|(width-1), depth+1)
	for range count {
		put(delta, width)
	}
	return append(binary.LittleEndian.AppendUint16(nil, uint16(len(data))), data...)
}

func TestMPTMSampleBudget(t *testing.T) {
	short := packedConstantBlock(8, 2, 1, 0)
	stereo := append(short, short...)
	for _, test := range []struct {
		flags  itfile.SampleFlags
		frames uint32
		data   []byte
		budget uint64
	}{
		{itfile.SampleFlagStereo | itfile.SampleFlag16Bit, 4, make([]byte, 16), 32},
		{itfile.SampleFlagCompressed, 64, packedConstantBlock(8, 2, 64, 0), 128},
		{itfile.SampleFlagCompressed | itfile.SampleFlagStereo, 1, stereo, 2 * uint64(len(stereo))},
	} {
		var base bytes.Buffer
		header := itfile.ModuleHeader{SampleCount: 2, TrackerVersion: 0x891}
		offset := itfile.ParaPointer32(binary.Size(header) + 8)
		sample := itfile.Sample{IMPS: [4]byte{'I', 'M', 'P', 'S'}, Flags: itfile.SampleFlagSampleExists | test.flags, Length: test.frames}
		sample.SamplePointer = offset + itfile.ParaPointer32(binary.Size(sample))
		for _, part := range []any{header, [2]itfile.ParaPointer32{offset, offset}, sample, test.data} {
			if err := binary.Write(&base, binary.LittleEndian, part); err != nil {
				t.Fatal(err)
			}
		}

		if err := checkMPTRecords(base.Bytes(), test.budget); err != nil {
			t.Error("exact sample budget", test.flags, err)
		}

		if err := checkMPTRecords(base.Bytes(), test.budget-1); err == nil {
			t.Error("exceeded sample budget", test.flags)
		}
	}
}

func TestMPTMSampleConversionBudget(t *testing.T) {
	header := itfile.IMPIInstrument{GlobalVolume: 128}
	header.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
	header.NoteSampleKeyboard[61] = itfile.NoteSample{Note: 61, Sample: 1}
	samples := []itfile.FullSample{{
		Header: itfile.Sample{Length: 4, Flags: itfile.SampleFlagSampleExists | itfile.SampleFlagStereo},
		Data:   []byte{1, 2, 3, 4, 5, 6, 7, 8},
	}}
	remaining := uint64(16)
	settings := convertITInstrumentSettings{sampleBudget: &remaining}
	for number := range 3 {
		_, err := convertITInstrumentToInstrument(&header, itPeriod.LinearConverter, samples, settings, nil, nil)
		if number < 2 && err != nil {
			t.Fatal("within conversion budget", number, err)
		}

		if number == 2 && err == nil {
			t.Error("accepted repeated conversion over budget")
		}
	}
}

func TestMPTMSampleConversionSizes(t *testing.T) {
	sample := itfile.Sample{Length: 8, Flags: itfile.SampleFlagSampleExists}
	if cost := sampleConversionBytes(sample, 1, nil); cost != 0 {
		t.Error("shared mono PCM", cost)
	}

	unchanged := feature.PreConvertSamples{Enabled: true, DesiredFormat: pcm.SampleDataFormat8BitUnsigned}
	wider := feature.PreConvertSamples{Enabled: true, DesiredFormat: pcm.SampleDataFormat64BitLEFloat}
	signed := feature.PreConvertSamples{Enabled: true, DesiredFormat: pcm.SampleDataFormat8BitSigned}
	disabled := feature.PreConvertSamples{DesiredFormat: pcm.SampleDataFormatNative}
	for _, test := range []struct {
		features []feature.Feature
		want     uint64
	}{
		{[]feature.Feature{unchanged}, 0},
		{[]feature.Feature{wider, unchanged, disabled}, 0},
		{[]feature.Feature{wider, signed, disabled}, 8},
		{[]feature.Feature{unchanged, wider}, 64},
	} {
		if cost := sampleConversionBytes(sample, 1, test.features); cost != test.want {
			t.Error("effective mono conversion", test.features, cost, test.want)
		}
	}

	sample.Flags |= itfile.SampleFlagCompressed | itfile.SampleFlag16Bit
	if cost := sampleConversionBytes(sample, 1, nil); cost != 16 {
		t.Error("compressed PCM", cost)
	}

	if cost := sampleConversionBytes(sample, 1, []feature.Feature{wider, signed}); cost != 16 {
		t.Error("overridden conversion of compressed PCM", cost)
	}

	for format, want := range map[pcm.SampleDataFormat]uint64{
		pcm.SampleDataFormat8BitSigned:   16,
		pcm.SampleDataFormatNative:       32,
		pcm.SampleDataFormat64BitLEFloat: 64,
	} {
		features := []feature.Feature{feature.PreConvertSamples{Enabled: true, DesiredFormat: format}}
		if cost := sampleConversionBytes(sample, 1, features); cost != want {
			t.Error("preconverted PCM", format, cost, want)
		}
	}
}

func TestITLoopBounds(t *testing.T) {
	for _, bounds := range [][2]uint32{{4, 2}, {3, 3}, {5, 9}, {7, 8}} {
		var sample itfile.FullSample
		sample.Header.Length, sample.Header.Flags = 5, 0xb1
		sample.Header.LoopBegin, sample.Header.LoopEnd = 2, 99
		sample.Header.SustainLoopBegin, sample.Header.SustainLoopEnd = bounds[0], bounds[1]
		sample.Data = []byte{129, 130, 131, 132, 133}
		var inst instrument.Instrument[period.Linear, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]
		var payload instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning]
		if err := addSampleInfoToConvertedInstrument(&inst, &payload, &sample, 1, convertITInstrumentSettings{}, nil); err != nil {
			t.Fatal(err)
		}

		var current component.Sampler[period.Linear, itVolume.FineVolume, itVolume.Volume]
		current.Setup(component.SamplerSettings[period.Linear, itVolume.FineVolume, itVolume.Volume]{Sample: payload.Sample, WholeLoop: payload.Loop, SustainLoop: payload.SustainLoop, MixVolume: 128})
		current.Attack()
		if payload.SustainLoop.Enabled() || payload.Loop.Length() != 3 || !current.SupportsMono() {
			t.Fatalf("invalid sustain %v changed valid ordinary loop",
				bounds)
		}

		var dst [5]volume.Volume
		current.RenderMono(dst[:], sampling.Pos{Pos: 4}, 1)
		for frame, source := range []int{4, 2, 3, 4, 2} {
			if got := current.GetSample(sampling.Pos{Pos: source}).Get(0); got == 0 || got != dst[frame] || got != current.GetSample(sampling.Pos{Pos: 4 + frame}).Get(0) {
				t.Fatalf("%v frame %d: %v want %v",
					bounds,
					frame,
					dst,
					got)
			}
		}
	}
}

func TestITPackedSamples(t *testing.T) {
	for _, depth := range []int{8, 16} {
		block := 0x8000 / (depth / 8)
		for _, frames := range []int{8, block + 3} {
			for _, double := range []bool{false, true} {
				head := itfile.ModuleHeader{IMPM: [4]byte{'I', 'M', 'P', 'M'}, TrackerVersion: 0x215, SampleCount: 1}
				ptr := itfile.ParaPointer32(binary.Size(head) + 4)
				sample := itfile.Sample{IMPS: [4]byte{'I', 'M', 'P', 'S'}, Length: uint32(frames), Flags: itfile.SampleFlagSampleExists | itfile.SampleFlagCompressed | itfile.SampleFlagStereo}
				copy(sample.Filename[:], "test.raw")
				sample.SamplePointer = ptr + itfile.ParaPointer32(binary.Size(sample))
				if depth == 16 {
					sample.Flags |= itfile.SampleFlag16Bit
				}

				if double {
					sample.ConvertFlags = itfile.ConvertFlagSampleDelta
				}

				var raw bytes.Buffer
				for _, part := range []any{head, ptr, sample} {
					if err := binary.Write(&raw, binary.LittleEndian, part); err != nil {
						t.Fatal(err)
					}
				}

				for _, delta := range []int{1, -1} {
					for start := 0; start < frames; start += block {
						raw.Write(packedConstantBlock(depth, 2, min(block, frames-start), delta))
					}
				}

				file, err := itfile.Read(&raw)
				if err != nil {
					t.Fatal(err)
				}

				reader := sampleFrames(t, file.Samples, 60)
				for frame := range frames {
					step := frame%block + 1
					if double {
						step = step * (step + 1) / 2
					}

					got, err := reader.ReadFrame(frame)
					if err != nil || got.Channels != 2 {
						t.Fatalf("frame %d: %v, err=%v",
							frame,
							got,
							err)
					}

					for lane, sign := range []int{1, -1} {
						want := volume.Volume(int8(sign*step)) / 128
						if depth == 16 {
							want = volume.Volume(int16(sign*step)) / 32768
						}

						if got.StaticMatrix[lane] != want {
							t.Fatalf("%d-bit double=%v frame %d lane %d: got %v, want %v",
								depth,
								double,
								frame,
								lane,
								got.StaticMatrix[lane],
								want)
						}
					}
				}
			}
		}
	}
}

func TestITPackedWidths(t *testing.T) {
	for width := 8; width <= 15; width++ {
		block := packedConstantBlock(16, width, 2, -2)
		got, err := unpackSample(block, 2, 2, 1, false)
		if err != nil || !bytes.Equal(got, []byte{0xfe, 0xff, 0xfc, 0xff}) {
			t.Fatalf("width %d: %x, err=%v",
				width,
				got,
				err)
		}
	}

	for _, bad := range [][]byte{
		{},
		{0},
		{0, 0},
		{3, 0, 1},
		{1, 0, 1, 1, 0, 0},
		{2, 0, 255, 1},
	} {
		if _, err := unpackSample(bad, 1, 1, 1, false); err == nil {
			t.Fatalf("accepted malformed block %x",
				bad)
		}
	}
}

func TestITStereoPlanes(t *testing.T) {
	for _, wide := range []bool{false, true} {
		for _, delta := range []bool{false, true} {
			head := itfile.ModuleHeader{IMPM: [4]byte{'I', 'M', 'P', 'M'}, TrackerVersion: 0x215, SampleCount: 1}
			ptr := itfile.ParaPointer32(binary.Size(head) + 4)
			sample := itfile.Sample{IMPS: [4]byte{'I', 'M', 'P', 'S'}, Length: 3, Flags: itfile.SampleFlagSampleExists | itfile.SampleFlagStereo, ConvertFlags: itfile.ConvertFlagSignedSamples}
			sample.Flags |= 0x10
			sample.LoopBegin, sample.LoopEnd = 1, 3
			sample.SamplePointer = ptr + itfile.ParaPointer32(binary.Size(sample))
			copy(sample.Filename[:], "test.raw")
			planes := []byte{1, 3, 7, 254, 251, 247}
			if delta {
				sample.ConvertFlags |= itfile.ConvertFlagSampleDelta
				planes = []byte{1, 2, 4, 254, 253, 252}
			}

			if wide {
				sample.Flags |= itfile.SampleFlag16Bit
			}

			var raw bytes.Buffer
			for _, part := range []any{head, ptr, sample} {
				if err := binary.Write(&raw, binary.LittleEndian, part); err != nil {
					t.Fatal(err)
				}
			}

			for _, value := range planes {
				if wide {
					raw.WriteByte(0)
				}

				raw.WriteByte(value)
			}

			file, err := itfile.Read(&raw)
			if err != nil {
				t.Fatal(err)
			}

			for _, native := range []bool{false, true} {
				reader := sampleFrames(t, file.Samples, 60, feature.PreConvertSamples{Enabled: native, DesiredFormat: pcm.SampleDataFormatNative})
				for frame, want := range [][2]volume.Volume{{1, -2}, {3, -5}, {7, -9}} {
					got, err := reader.ReadFrame(frame)
					if err != nil || got.Channels != 2 || got.StaticMatrix[0] != want[0]/128 || got.StaticMatrix[1] != want[1]/128 {
						t.Fatalf("wide=%v delta=%v native=%v frame %d: %v, %v",
							wide,
							delta,
							native,
							frame,
							got,
							err)
					}
				}
			}
		}
	}
}

func TestITRawSamples(t *testing.T) {
	for _, test := range []struct {
		flags itfile.ConvertFlags
		data  []byte
		want  []int16
	}{
		{itfile.ConvertFlagBigEndian, []byte{0, 0, 0x80, 0, 0xff, 0xff}, []int16{-32768, 0, 32767}},
		{itfile.ConvertFlagBigEndian | itfile.ConvertFlagSignedSamples, []byte{0x80, 0, 0, 1, 0x7f, 0xff}, []int16{-32768, 1, 32767}},
		{itfile.ConvertFlagByteDelta, []byte{1, 2, 4, 8, 0xf0, 0}, []int16{0x301, 0xf07, -1}},
		{itfile.ConvertFlagSampleDelta, []byte{1, 0, 2, 0, 0xfc, 0xff}, []int16{1, 3, -1}},
	} {
		samples := []itfile.FullSample{
			{
				Header: itfile.Sample{
					Length:       3,
					Flags:        itfile.SampleFlag16Bit,
					ConvertFlags: test.flags,
				},
				Data: bytes.Clone(test.data),
			},
		}

		for _, key := range []int{60, 61, 61, 60} {
			reader := sampleFrames(t, samples, key)
			for frame, want := range test.want {
				got, err := reader.ReadFrame(frame)
				if err != nil || got.StaticMatrix[0] != volume.Volume(want)/32768 {
					t.Fatalf("flags %x key %d frame %d: %v, want %d, err=%v",
						test.flags,
						key,
						frame,
						got,
						want,
						err)
				}
			}

			if !bytes.Equal(samples[0].Data, test.data) {
				t.Fatal("source data changed")
			}
		}
	}
}
