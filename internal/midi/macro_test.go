package midi

import (
	"bytes"
	"errors"
	"slices"
	"testing"
)

func TestMessageStatusChanges(t *testing.T) {
	for _, test := range []struct {
		name string
		data []byte
		want [][]byte
	}{
		{
			name: "system common cancels running status",
			data: []byte{0x90, 60, 64, 0xf2, 1, 2, 61, 65},
			want: [][]byte{{0x90, 60, 64}, {0xf2, 1, 2}},
		},
		{
			name: "external SysEx cancels running status",
			data: []byte{0x90, 60, 64, 0xf0, 0x7d, 0xf8, 0xf7, 61, 65},
			want: [][]byte{{0x90, 60, 64}, {0xf8}, {0xf0, 0x7d, 0xf7}},
		},
		{
			name: "internal commands preserve running status",
			data: []byte{0x90, 60, 64, 0xf0, 0xf0, 0, 32, 0xf0, 0xf1, 0xf8, 1, 61, 65},
			want: [][]byte{{0x90, 60, 64}, {0xf0, 0xf0, 0, 32}, {0xf0, 0xf1, 0xf8, 1}, {0x90, 61, 65}},
		},
		{
			name: "note off interrupts note on",
			data: []byte{0x90, 60, 0x80, 60, 0, 61, 0},
			want: [][]byte{{0x80, 60, 0}, {0x80, 61, 0}},
		},
		{
			name: "clock preserves partial message until next status",
			data: []byte{0xf2, 1, 0xf8, 0xc2, 0xf6, 60, 64},
			want: [][]byte{{0xf8}, {0xf6}},
		},
		{
			name: "note off interrupts unterminated SysEx",
			data: []byte{0xf0, 0x7d, 1, 0x80, 60, 0},
			want: [][]byte{{0xf0, 0x7d, 1, 0xf7}, {0x80, 60, 0}},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var got [][]byte
			err := Messages(test.data, func(message []byte) error {
				got = append(got, bytes.Clone(message))
				return nil
			})
			if err != nil || !slices.EqualFunc(got, test.want, bytes.Equal) {
				t.Fatalf("messages: %x, want %x, error %v",
					got,
					test.want,
					err)
			}
		})
	}
}

func TestInterleavedRealtime(t *testing.T) {
	data := []byte{
		0x90, 60, 0xf8, 64, 0xfa, 61, 0xfe, 65,
		0xc1, 0xfb, 2, 3,
		0xf2, 4, 0xfc, 5,
		0xf0, 0x7d, 0xf8, 6, 0xf7,
		0xf0, 0xf0, 0xf8, 7,
		0x80, 60, 0xf8,
	}

	want := [][]byte{
		{0xf8}, {0x90, 60, 64}, {0xfa}, {0xfe}, {0x90, 61, 65},
		{0xfb}, {0xc1, 2}, {0xc1, 3},
		{0xfc}, {0xf2, 4, 5},
		{0xf8}, {0xf0, 0x7d, 6, 0xf7},
		{0xf0, 0xf0, 0xf8, 7},
		{0xf8},
	}

	original := bytes.Clone(data)
	var got [][]byte
	err := Messages(data, func(message []byte) error {
		got = append(got, bytes.Clone(message))
		return nil
	})
	if err != nil || !slices.EqualFunc(got, want, bytes.Equal) || !bytes.Equal(data, original) {
		t.Fatalf("messages: %x, want %x, error %v",
			got,
			want,
			err)
	}

	stop := errors.New("stop")
	err = Messages(data, func(message []byte) error {
		if !bytes.Equal(message, []byte{0xf8}) {
			t.Fatalf("expected clock before note, got %x", message)
		}

		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatalf("expected receiver error, got %v",
			err)
	}
}
