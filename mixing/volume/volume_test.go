package volume

import "testing"

func TestWithOverflowProtectionClamps(t *testing.T) {
	cases := []struct {
		name string
		in   Volume
		exp  float64
	}{
		{"within", 0.5, 0.5},
		{"pos overflow", 2, 1},
		{"neg overflow", -2, -1},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.in.WithOverflowProtection(); got != tt.exp {
				t.Fatalf("WithOverflowProtection() = %v, want %v",
					got,
					tt.exp)
			}
		})
	}
}

func TestToSampleConversions(t *testing.T) {
	v := Volume(0.5)
	if got := v.ToSample(8).(int8); got != 64 {
		t.Fatalf("8-bit sample = %d, want 64",
			got)
	}

	for _, test := range []struct {
		input Volume
		want  int32
	}{
		{-2, -32768},
		{-1, -32768},
		{-0.5, -16384},
		{-1.5 / 32768, -1},
		{-0.5 / 32768, 0},
		{0.5 / 32768, 1},
		{1.5 / 32768, 2},
		{0.5, 16384},
		{1, 32767},
		{2, 32767},
	} {
		typed := test.input.ToSample(16).(int16)
		integer := test.input.ToIntSample(16)
		if int32(typed) != test.want || integer != test.want {
			t.Fatalf("16-bit sample for %g = %d/%d, want %d",
				test.input,
				typed,
				integer,
				test.want)
		}
	}
}

func TestSignedSampleLimits(t *testing.T) {
	for _, bits := range []int{8, 16, 24, 32} {
		limit := int64(1) << (bits - 1)
		for _, input := range []Volume{-2, -1, -0.5, 0, 0.5, 1, 2} {
			want := int32(max(-limit, min(limit-1, int64(float64(input)*float64(limit)))))
			var typed int32
			switch sample := input.ToSample(bits).(type) {
			case int8:
				typed = int32(sample)
			case int16:
				typed = int32(sample)
			case Int24:
				typed = int32(sample.Hi)<<16 | int32(sample.Lo)
			case int32:
				typed = sample
			default:
				t.Fatalf("unexpected %d-bit type %T",
					bits,
					sample)
			}

			if integer := input.ToIntSample(bits); integer != want || typed != want {
				t.Fatalf("%d-bit sample for %g: typed %d, integer %d, want %d",
					bits,
					input,
					typed,
					integer,
					want)
			}
		}
	}
}

func TestToUintSampleConversions(t *testing.T) {
	if got := Volume(0).ToUintSample(8); got != 0x80 {
		t.Fatalf("uint8 sample = %d, want 128", got)
	}
	if got := Volume(1).ToUintSample(8); got != 0xFF {
		t.Fatalf("uint8 sample at max = %d, want 255", got)
	}
}

func TestApplyHelpers(t *testing.T) {
	v := Volume(0.5)
	if got := v.ApplySingle(0.8); got != Volume(0.4) {
		t.Fatalf("ApplySingle = %v, want 0.4", got)
	}

	in := []Volume{1, -1}
	out := v.ApplyMultiple(in)
	if len(out) != 2 || out[0] != 0.5 || out[1] != -0.5 {
		t.Fatalf("ApplyMultiple = %#v, want [0.5 -0.5]", out)
	}
}
