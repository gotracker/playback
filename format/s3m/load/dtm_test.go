package load

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/voice/loop"
)

func dtmTestChunk(tag string, body []byte) []byte {
	raw := binary.BigEndian.AppendUint32([]byte(tag), uint32(len(body)))
	return append(raw, body...)
}

func dtmFixture(format string, stereo bool) []byte {
	raw := make([]byte, 26)
	copy(raw, "D.T.")
	raw[7], raw[11], raw[15], raw[17] = 18, 8, 4, 150
	binary.BigEndian.PutUint32(raw[18:], 16000)
	copy(raw[22:], "Tune")
	raw = append(raw, dtmTestChunk("JUNK", []byte{42})...)
	raw = append(raw, dtmTestChunk("S.Q.", []byte{0, 2, 0, 1, 0, 0, 0, 0, 3, 0})...)
	pattern := []byte{255, 255, 255, 255, 0, 3, 0, 4}
	if format == dtm206 {
		pattern[7] = 16
		pattern = append(pattern, 0, 0, 0, 0)
		track := []byte{
			0, 0, 0, 0, 0, 0x80, 1,
			48, 48, 33, 0, 0, 4,
			0xb0, 0, 0, 0, 0, 3,
			48, 0, 33, 0, 0, 4,
			0xb0, 0, 0, 0, 0, 4,
		}
		pattern = binary.BigEndian.AppendUint16(pattern, uint16(len(track)))
		pattern = append(pattern, track...)
		pattern = append(pattern, 0, 0, 12, 0, 0, 0, 15, 150, 8, 0, 0, 0, 27, 0x24, 4)
	} else {
		first := []byte{0x21, 172, 0x1f, 3}
		if format == dtm204 {
			first = []byte{0x41, 49<<2 | 2, 0x1f, 3}
		}

		pattern = append(pattern, first...)
		pattern = append(pattern, 0, 0, 8, 0xff, 0, 0, 10, 0x47, 0, 0, 1, 0)
		pattern = append(pattern, 0, 0, 5, 0, 0, 0, 6, 0x32, 0, 0, 14, 0x93, 0, 0, 13, 0x12)
	}

	raw = append(raw, dtmTestChunk("DAPT", pattern)...)
	pattern[5] = 0
	raw = append(raw, dtmTestChunk("DAPT", pattern)...)
	raw = append(raw, dtmTestChunk("PATT", append([]byte{0, 2, 0, 2}, format...))...)
	info := make([]byte, 50)
	info[9], info[41], info[43] = 48, 8, 36
	copy(info[18:], "Sample")
	binary.BigEndian.PutUint32(info[46:], 8000)
	pcm := []byte{64, 64, 192, 192, 64, 64, 192, 192}
	if stereo {
		info[40], info[41] = 1, 16
		pcm = bytes.Repeat([]byte{0x40, 0, 0xc0, 0, 0xc0, 0, 0x40, 0}, 4)
	}

	info[7], info[17] = byte(len(pcm)), byte(len(pcm))
	raw = append(raw, dtmTestChunk("DAIT", append([]byte{0, 32}, pcm...))...)
	return append(raw, dtmTestChunk("INST", append([]byte{0x80, 1, 0, 32}, info...))...)
}

func TestDTMVersions(t *testing.T) {
	for _, version := range []struct {
		name, format string
		rate, speed  int
	}{
		{"PT", dtmPT, 16000, 3},
		{"2.04", dtm204, 8000, 3},
		{"2.06", dtm206, 16000, 4},
	} {
		t.Run(version.name, func(t *testing.T) {
			loaded, err := DTM(bytes.NewReader(dtmFixture(version.format, false)), nil)
			if err != nil {
				t.Fatal(err)
			}

			data := loaded.(*layout.Song)
			if data.Name != "Tune" || !slices.Equal(data.OrderList, []index.Pattern{3, 0}) || data.RestartOrder != 1 || data.InitialTempo != 4 || data.InitialBPM != 150 || data.NumChannels != 2 || data.ChannelSettings[1].InitialPanning != panning.FromMOD(192) {
				t.Fatal("DTM sequence, restart, pan or timing")
			}

			if len(data.Patterns) != 4 || len(data.Patterns[3]) != 4 || len(data.Patterns[0]) != 4 || len(data.Instruments) != 33 {
				t.Fatal("DTM sparse pattern or instrument numbers")
			}

			inst := data.Instruments[32]
			if int(inst.SampleRate) != version.rate || inst.Static.Name != "Sample" || inst.Static.Volume != 48 {
				t.Fatalf("wrong sample or tuning: %v", inst.SampleRate)
			}

			pattern := data.Patterns[3]
			first, second := pattern[0].(layout.Row), pattern[1].(layout.Row)
			if first[0].Note != 0x40 || first[0].Instrument != 33 || version.format != dtmPT && first[0].Volume != 48 {
				t.Fatalf("incorrect note, instrument or volume: %v", first[0])
			}

			if version.format == dtm206 {
				if first[0].Info != 0xd1 || first[1].Info != 150 || second[0].Info != 0xc1 || pattern[2].(layout.Row)[1].Command != 'Q'-'@' || !note.IsStop(pattern[3].(dtmRow).PlaybackChannel(0).GetNote()) {
					t.Fatal("2.06 tick positions, extended delay or channel alignment")
				}

				frames := dsmRender(t, data, 4)
				if len(frames) != 1600 || slices.ContainsFunc(frames[:400], func(frame mixing.StereoFrame) bool { return frame != (mixing.StereoFrame{}) }) {
					t.Fatal("2.06 delayed attack was not silent for one tick")
				}
			} else if first[0].Command != 'A'-'@' || first[1].Info != 128 || second[0].Info != 0x40 || second[1].HasCommand() || pattern[2].(layout.Row)[0].HasCommand() || pattern[2].(layout.Row)[1].Info != 0x30 || pattern[3].(layout.Row)[0].Command != 'Q'-'@' {
				t.Fatal("DTM row effects, zero memory or nibble priority")
			}

			if frames := amfPlayRow(t, loaded, version.speed); frames != version.speed*800 {
				t.Fatalf("unexpected first-row length: %d", frames)
			}
		})
	}
}

func TestDTMHighPatternNumbers(t *testing.T) {
	raw := dtmFixture(dtm204, false)
	orders := raw[bytes.Index(raw, []byte("S.Q."))+16:]
	orders[0], orders[1] = 254, 255
	first := raw[bytes.Index(raw, []byte("DAPT"))+8:]
	second := raw[bytes.LastIndex(raw, []byte("DAPT"))+8:]
	first[5], second[5] = 254, 255
	second[11] = 5
	loaded, err := DTM(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	for position, speed := range []byte{3, 5} {
		number := data.OrderList[position]
		if number >= index.NextPattern || byte(data.Patterns[number][0].(layout.Row)[0].Info) != speed {
			t.Fatalf("order %d lost its pattern: %v", position, data.OrderList)
		}
	}

	if frames := amfPlayRow(t, data, 3); frames != 2400 {
		t.Fatalf("first DTM high pattern rendered %d frames", frames)
	}
}

func TestDTMSequentialSamples(t *testing.T) {
	raw := dtmFixture(dtm204, false)
	indexed, err := DTM(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	for pos := 0; ; {
		next := bytes.Index(raw[pos:], []byte("DAPT"))
		if next == -1 {
			break
		}

		pos += next + 8 + 8
		raw[pos+1] &^= 3
	}

	raw[bytes.Index(raw, []byte("DAIT"))+9] = 0
	start := bytes.Index(raw, []byte("INST"))
	info := append([]byte{0, 1}, raw[start+12:]...)
	raw = append(raw[:start], dtmTestChunk("INST", info)...)
	sequential, err := DTM(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	want := dsmRender(t, indexed, 3)
	if sequential.NumInstruments() != 1 || !slices.Equal(dsmRender(t, sequential, 3), want) {
		t.Fatal("sequential sample mapping did not play the same PCM as the indexed bank")
	}

	binary.BigEndian.PutUint32(raw[len(raw)-4:], 16000)
	transposed, err := DTM(bytes.NewReader(raw), nil)
	if err != nil || slices.Equal(dsmRender(t, transposed, 3), want) {
		t.Fatalf("2.04 sample rate had no effect on playback: %v", err)
	}
}

func TestDTMStereoTuning(t *testing.T) {
	raw := dtmFixture(dtm204, true)
	raw[len(raw)-50+8] = 0xf8
	raw[15], raw[17] = 0, 0
	settings := make([]byte, 280)
	settings[2], settings[9], settings[87], settings[217], settings[219] = 128, 180, 192, 64, 128
	raw = append(raw, dtmTestChunk("SV19", settings)...)
	loaded, err := DTM(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	if data.InitialTempo != 6 || data.InitialBPM != 125 || data.Timing.Fraction != 5000 || data.ChannelSettings[0].InitialPanning != panning.FromMOD(0) || data.ChannelSettings[1].InitialPanning != panning.FromMOD(255) || data.GlobalVolume != 48 || data.ChannelSettings[0].InitialVolume != 32 {
		t.Fatal("DTM defaults, fractional tempo or SV19 mixer fields")
	}

	inst := data.Instruments[32]
	pcm := inst.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
	repeat, ok := pcm.SustainLoop.(*loop.Normal)
	if !ok || repeat.End != 8 || pcm.Sample.Length() != 8 || inst.SampleRate != 7551 {
		t.Fatalf("DTM stereo frame count, loop or signed finetune: %v", inst.SampleRate)
	}

	if frame, err := pcm.Sample.Read(); err != nil || frame.Get(0) != 0.5 || frame.Get(1) != -0.5 {
		t.Fatal("big-endian interleaved stereo sample")
	}

	if frames := amfPlayRow(t, data, 3); frames != 2868 {
		t.Fatalf("fractional tempo rendered %d frames", frames)
	}
}

func TestDTMExtendedDelay(t *testing.T) {
	module := dtmModule{format: dtm206, speed: 4, channels: 1}
	raw := []byte{255, 255, 255, 255, 0, 0, 1, 8, 0, 0, 0, 0, 0, 13, 0, 0, 0, 0, 0, 0x81, 1, 48, 64, 1, 0, 0, 4, 0}
	pattern, err := module.pattern(raw)
	if err != nil || len(pattern) != 66 || pattern[64].(layout.Row)[0].Info != 0xd1 {
		t.Fatalf("257-tick delay: %v", err)
	}

	raw[13] = 6
	if _, err := module.pattern(raw); err == nil {
		t.Fatal("delay byte escaped its track")
	}
}

func TestDTMReject(t *testing.T) {
	raw := dtmFixture(dtm206, false)
	sequence := bytes.Index(raw, []byte("S.Q."))
	pattern := bytes.Index(raw, []byte("DAPT"))
	properties := bytes.Index(raw, []byte("PATT"))
	for offset, value := range map[int]byte{0: 'X', 7: 13, 9: 1, sequence: 'X', sequence + 16: 255, pattern + 4: 255, pattern + 15: 0, pattern + 20: 255, properties + 9: 33, properties + 15: '7', len(raw) - 50 + 4: 255} {
		bad := slices.Clone(raw)
		bad[offset] = value
		if _, err := DTM(bytes.NewReader(bad), nil); err == nil {
			t.Fatalf("accepted corrupt DTM at %d", offset)
		}
	}

	for _, end := range []int{21, 25, pattern + 11, len(raw) - 1} {
		if _, err := DTM(bytes.NewReader(raw[:end]), nil); err == nil {
			t.Fatalf("accepted truncated DTM at %d", end)
		}
	}

	mod := make([]byte, 1084+1024)
	copy(mod[1080:], "FA04")
	if _, err := DTM(bytes.NewReader(mod), nil); err == nil {
		t.Fatal("FAxx MOD misidentified as chunked DTM")
	}
}
