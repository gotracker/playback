package sampling

import (
	"bytes"
	"io"
	"math"
	"testing"
)

func TestFormatterBounds(t *testing.T) {
	for format := Format8BitUnsigned; format <= Format64BitBEFloat; format++ {
		formatter := GetFormatter(format)
		width := formatter.Size()
		var reference bytes.Buffer
		if err := formatter.Write(&reference, 0.5); err != nil {
			t.Fatal(err)
		}

		want, err := formatter.ReadAt(reference.Bytes(), 0)
		if err != nil {
			t.Fatal(err)
		}

		for _, offset := range []int64{math.MinInt64, -1, 0, 1, math.MaxInt64} {
			for size := 0; size <= width+1; size++ {
				data := bytes.Repeat([]byte{0xa5}, size)
				expected := bytes.Clone(data)
				var wantErr error
				if size < width || offset > int64(size-width) {
					wantErr = io.EOF
				} else {
					copy(expected[max(offset, 0):], reference.Bytes())
				}

				if err := formatter.WriteAt(data, offset, 0.5); err != wantErr || !bytes.Equal(data, expected) {
					t.Fatalf("format %d write at %d in %d bytes: %x, %v; want %x, %v",
						format,
						offset,
						size,
						data,
						err,
						expected,
						wantErr)
				}

				if got, err := formatter.ReadAt(data, offset); err != wantErr || err == nil && got != want {
					t.Fatalf("format %d read at %d in %d bytes: %g, %v; want %g, %v",
						format,
						offset,
						size,
						got,
						err,
						want,
						wantErr)
				}
			}
		}
	}
}
