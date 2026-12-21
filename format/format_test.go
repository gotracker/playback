package format

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

type testProbe struct {
	Format
	name  string
	calls *[]string
}

func (probe *testProbe) LoadFromReader(reader io.Reader, _ []feature.Feature) (song.Data, error) {
	*probe.calls = append(*probe.calls, probe.name)
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}

	if string(data) == probe.name || probe.name == "mod" && (string(data) == "unic" || string(data) == "nru") {
		return nil, nil
	}

	return nil, errors.New(probe.name)
}

func TestFormatProbeOrder(t *testing.T) {
	original := supportedFormats
	t.Cleanup(func() { supportedFormats = original })
	var calls []string
	entry := func(name string, suffixes ...string) formatEntry {
		return formatEntry{suffixes, &testProbe{name: name, calls: &calls}}
	}

	supportedFormats = []formatEntry{
		entry("xtracker", "dmf"),
		entry("dsik", "dsm"),
		entry("asylum", "amf"),
		entry("dsmi", "amf", "dmf"),
		entry("dynamic", "dsm"),
		entry("unic", "unic"),
		entry("nru", "nru"),
		entry("mod", "mod"),
	}

	for _, test := range []struct {
		hint, content string
		want          []string
	}{
		{"AmF", "dsmi", []string{"asylum", "dsmi"}},
		{".dMF", "dsmi", []string{"xtracker", "dsmi"}},
		{"DsM", "dynamic", []string{"dsik", "dynamic"}},
		{"AMF", "asylum", []string{"asylum"}},
		{"MOD", "unic", []string{"mod"}},
	} {
		calls = nil
		reader := bytes.NewReader([]byte("prefix" + test.content))
		if _, err := reader.Seek(6, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		_, _, err := LoadFromReader(test.hint, reader)
		if err != nil || !slices.Equal(calls, test.want) {
			t.Fatalf("hint %s: %v, %v",
				test.hint,
				calls,
				err)
		}
	}

	path := filepath.Join(t.TempDir(), "ambiguous.mod")
	for _, content := range []string{"unic", "nru", "mod"} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}

		for attempt := range 8 {
			calls = nil
			_, file, err := Load(path)
			if err != nil || file.(*testProbe).name != content {
				t.Fatalf("attempt %d path %s: %v, %v",
					attempt,
					content,
					calls,
					err)
			}

			order := slices.Clone(calls)
			calls = nil
			_, stream, err := LoadFromReader("", bytes.NewReader([]byte(content)))
			if err != nil || file != stream || !slices.Equal(calls, order) {
				t.Fatalf("attempt %d stream %s: %v, %v",
					attempt,
					content,
					calls,
					err)
			}
		}
	}

	reader := bytes.NewReader([]byte("unsupported"))
	if _, _, err := LoadFromReader("amf", reader); err == nil || err.Error() != "asylum" || reader.Len() != len("unsupported") {
		t.Fatalf("failed explicit probe: %v, %d bytes remaining",
			err,
			reader.Len())
	}
}

type failedRewind struct{ *bytes.Reader }

func (reader failedRewind) Seek(offset int64, whence int) (int64, error) {
	if whence == io.SeekStart {
		return 0, io.ErrClosedPipe
	}

	return reader.Reader.Seek(offset, whence)
}

func TestFormatProbeMOD(t *testing.T) {
	path := filepath.Join("..", "test", "ode_to_protracker.mod")
	file, loader, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	for _, hint := range []string{"", "MoD", ".MOD"} {
		reader := bytes.NewReader(append([]byte("prefix"), raw...))
		if _, err := reader.Seek(6, io.SeekStart); err != nil {
			t.Fatal(err)
		}

		stream, detected, err := LoadFromReader(hint, reader)
		if err != nil || detected != loader || stream.GetName() != file.GetName() || stream.GetNumChannels() != file.GetNumChannels() || stream.NumInstruments() != file.NumInstruments() || !slices.Equal(stream.GetOrderList(), file.GetOrderList()) {
			t.Fatalf("hint %q: path %T and stream %T differ: %v",
				hint,
				loader,
				detected,
				err)
		}
	}

	if _, _, err := LoadFromReader("", failedRewind{bytes.NewReader(raw)}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("rewind error: %v",
			err)
	}
}

func TestLoadFromReaderUnknownFormat(t *testing.T) {
	_, _, err := LoadFromReader("zzz", bytes.NewReader(nil))
	if err == nil || err.Error() != "unsupported format" {
		t.Fatalf("expected unsupported format error, got %v", err)
	}
}

func TestLoadFromReaderNoFormatFallsThrough(t *testing.T) {
	_, _, err := LoadFromReader("", bytes.NewReader([]byte("not a module")))
	if err == nil {
		t.Fatalf("expected error for unsupported data")
	}
	if err.Error() != "unsupported format" {
		t.Fatalf("expected unsupported format error, got %v", err)
	}
}

func TestLoadNonexistentFileReturnsNotExist(t *testing.T) {
	_, _, err := Load("this_file_should_not_exist_12345.s3m")
	if err == nil {
		t.Fatalf("expected error for missing file")
	}
	if !os.IsNotExist(err) {
		t.Fatalf("expected os.IsNotExist, got %v", err)
	}
}

func TestLoadUnsupportedFormatFromExistingFile(t *testing.T) {
	f, err := os.CreateTemp("", "unsupported*.bin")
	if err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}
	name := f.Name()
	_, _ = f.WriteString("not a module")
	_ = f.Close()
	t.Cleanup(func() { _ = os.Remove(name) })

	_, _, err = Load(name)
	if err == nil {
		t.Fatalf("expected unsupported format error")
	}
	if err.Error() != "unsupported format" {
		t.Fatalf("expected unsupported format, got %v", err)
	}
}
