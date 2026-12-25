package load

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/voice/loop"
)

func gdmFixture(origin byte) []byte {
	raw := make([]byte, 157)
	copy(raw, "GDM\xfeOrigin")
	copy(raw[68:], "\r\n\x1aGMFS\x01\x00")
	copy(raw[81:], []byte{0, 15, 16, 8, 255})
	copy(raw[113:], []byte{55, 4, 121, origin})
	put := binary.LittleEndian.PutUint32
	put(raw[118:], uint32(len(raw)))
	raw[122], raw[127] = 3, 1
	raw = append(raw, 1, 0xfe, 0, 0xff)
	put(raw[128:], uint32(len(raw)))
	sample := make([]byte, 62)
	copy(sample, "Wave")
	copy(sample[32:], "W.RAW")
	put(sample[45:], 8)
	put(sample[53:], 9)
	binary.LittleEndian.PutUint16(sample[58:], 8424)
	sample[57], sample[60], sample[61] = 5, 48, 15
	raw = append(raw, sample...)
	put(raw[123:], uint32(len(raw)))
	raw = append(raw, 6, 0, 0x20, 0x45, 1, 0)
	pattern := []byte{
		0x60, 0xc1, 1, 15, 3, 0x41, 31, 150, 0x42, 1, 0xf2, 0x43, 18, 0x45, 0,
		0x40, 0x30, 0x37, 12, 35, 0x41, 0x24, 0x24, 30, 0x8f, 0x42, 5, 0x43, 0x43, 30, 1, 0,
		0x40, 14, 0x85, 0x41, 13, 12, 0x42, 11, 2, 0,
	}
	raw = binary.LittleEndian.AppendUint16(raw, uint16(len(pattern)+2))
	raw = append(raw, pattern...)
	put(raw[132:], uint32(len(raw)))
	return append(raw, 192, 192, 192, 192, 64, 64, 64, 64)
}

func TestGDMOrigins(t *testing.T) {
	for number, name := range []string{"mod", "mtm", "s3m", "669", "far", "ult", "stm", "med", "psm"} {
		t.Run(name, func(t *testing.T) {
			loaded, err := GDM(bytes.NewReader(gdmFixture(byte(number+1))), nil)
			if err != nil {
				t.Fatal(err)
			}

			data := loaded.(*layout.Song)
			if data.System.(gdmSystem).OriginalFormat() != name || data.Name != "Origin" || data.NumChannels != 4 || data.GlobalVolume != 55 || data.InitialBPM != 121 || data.InitialTempo != 4 {
				t.Fatal("GDM origin or timing")
			}

			if !slices.Equal(data.OrderList, []index.Pattern{1, index.NextPattern, 0, index.InvalidPattern}) || len(data.Patterns) != 2 {
				t.Fatal("GDM jump positions changed")
			}

			for lane, want := range []panning.Panning{panning.FromMOD(8), panning.FromMOD(248), panning.Surround, panning.FromMOD(136)} {
				if data.ChannelSettings[lane].InitialPanning != want {
					t.Fatalf("incorrect pan for channel %d", lane)
				}
			}

			mod := name == "mod" || name == "med"
			shared := data.ChannelSettings[0].Memory.Shared
			if data.Amiga != (name == "mod") || data.IsMOD() != (mod || name == "mtm") || shared.ST3 != (name == "s3m") || shared.ST2Vibrato != (name == "stm") {
				t.Fatal("incorrect GDM playback mode")
			}

			inst := data.Instruments[0]
			pcm := inst.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
			repeat, ok := pcm.SustainLoop.(*loop.Normal)
			if !ok || repeat.End != 8 || inst.Static.Volume != 48 || data.IsMOD() && inst.SampleRate != 8413 || !data.IsMOD() && inst.SampleRate != 8424 {
				t.Fatal("GDM sample loop, volume or rate")
			}

			if frame, err := pcm.Sample.Read(); err != nil || frame.Get(0) != 0.5 {
				t.Fatal("incorrect unsigned PCM")
			}

			first := data.Patterns[1][0].(layout.Row)
			if first[0].Note != 0x40 || first[0].Instrument != 1 || first[2].Command != 'F'-'@' || first[2].Info != 0xdf && name != "mod" || first[2].Info != 0xf2 && name == "mod" {
				t.Fatal("incorrect note or slide")
			}

			second := data.Patterns[1][1].(layout.Row)
			if second[0].Volume != 35 || second[2].Info != 0x40 || second[3].Info != 0x91 {
				t.Fatal("GDM volume, slide nibble or surround")
			}

			if mod {
				if first[3].Command != channel.MODRetriggerCommand || first[3].Info != 5 || second[0].HasCommand() || second[1].Command != 'S'-'@' || second[1].Info != 0x8f {
					t.Fatal("MOD retrigger or single effect column")
				}
			} else if first[3].Command != 'Q'-'@' || first[3].Info != 0x45 || second[0].Command != 'J'-'@' || second[1].Command != 'H'-'@' || second[1].Volume != 192 {
				t.Fatal("paired GDM effects lost volume or pan")
			}

			third := data.Patterns[1][2].(layout.Row)
			if third[0].Info != 0xe5 || third[1].Info != 0x12 || third[2].Command != 'B'-'@' || third[2].Info != 2 {
				t.Fatal("GDM extra-fine slide, break or order jump")
			}

			if frames := amfPlayRow(t, data, 3); frames != 2400 {
				t.Fatalf("GDM speed and tempo rendered %d frames", frames)
			}
		})
	}
}

func TestGDMWideLoop(t *testing.T) {
	load := func(start, end uint32) *layout.Song {
		t.Helper()
		raw := gdmFixture(gdmS3M)
		sample := raw[binary.LittleEndian.Uint32(raw[128:]):]
		sample[57] |= 2
		binary.LittleEndian.PutUint32(sample[49:], start)
		binary.LittleEndian.PutUint32(sample[53:], end)
		loaded, err := GDM(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		return loaded.(*layout.Song)
	}

	frames := load(1, 5)
	converted := load(2, 9)
	for _, data := range []*layout.Song{frames, converted} {
		pcm := data.Instruments[0].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		repeat, ok := pcm.SustainLoop.(*loop.Normal)
		if !ok || pcm.Sample.Length() != 4 || repeat.Begin != 1 || repeat.End != 4 {
			t.Fatalf("incorrect 16-bit loop: %+v", pcm.SustainLoop)
		}
	}

	if !slices.Equal(dsmRender(t, frames, 3), dsmRender(t, converted, 3)) {
		t.Fatal("frame and byte loop bounds produced different audio")
	}
}

func TestGDMOrderMarkers(t *testing.T) {
	for _, origin := range []byte{gdmMOD, gdmS3M} {
		raw := gdmFixture(origin)
		raw[157] = 0
		loaded, err := GDM(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		if frames := amfPlayRow(t, loaded, 4); frames != 4*(120000/121) {
			t.Fatalf("GDM initial speed/BPM rendered %d frames", frames)
		}

		stmCheckEnd(t, loaded, 2*64*4)
	}
}

func TestGDMPanAndLimits(t *testing.T) {
	for _, origin := range []byte{gdmMOD, gdmS3M} {
		raw := gdmFixture(origin)
		raw[226] = 0x21
		left, err := GDM(bytes.NewReader(raw), nil)
		if err != nil || left.(*layout.Song).Amiga {
			t.Fatalf("out-of-range Amiga note: %v", err)
		}

		raw[161+57] |= 8
		right, err := GDM(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		if slices.Equal(dsmRender(t, left, 3), dsmRender(t, right, 3)) {
			t.Fatal("sample pan did not override channel pan")
		}
	}
}

func TestGDMReject(t *testing.T) {
	raw := gdmFixture(gdmS3M)
	for offset, value := range map[int]byte{3: 0, 70: 0, 71: 0, 75: 2, 76: 1, 81: 255, 116: 0, 117: 1, 121: 255, 123: 161, 157: 4, 161 + 48: 255, 223: 255, 225: 63, 229: 5} {
		bad := slices.Clone(raw)
		bad[offset] = value
		if _, err := GDM(bytes.NewReader(bad), nil); err == nil {
			t.Fatalf("accepted invalid GDM field at %d", offset)
		}
	}

	for _, end := range []int{75, 157, 222, len(raw) - 1} {
		if _, err := GDM(bytes.NewReader(raw[:end]), nil); err == nil {
			t.Fatalf("accepted truncated GDM at %d", end)
		}
	}
}
