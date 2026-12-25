package load

import (
	"bytes"
	"encoding/binary"
	"testing"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"

	"github.com/gotracker/playback/format/s3m/channel"
	s3mPan "github.com/gotracker/playback/format/s3m/panning"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/voice/pcm"
)

func TestAdLibHeader(t *testing.T) {
	for kind := s3mfile.SCRSType(2); kind <= 7; kind++ {
		for _, level := range []s3mfile.Volume{64, 65, 255} {
			header := &s3mfile.SCRSAdlibHeader{Volume: level}
			header.OPL2.Modulat1, header.OPL2.Carrier1 = 0x4d, 0x97
			scrs := &s3mfile.SCRSFull{SCRS: s3mfile.SCRS{Head: s3mfile.SCRSHeader{Type: kind}, Ancillary: header}}
			inst, err := convertSCRSFullToInstrument(scrs, false, true, nil)
			if err != nil || inst.GetDefaultVolume() != 64 {
				t.Fatalf("type %d volume %d: %v %v",
					kind,
					level,
					inst,
					err)
			}

			patch, melodic := inst.Inst.(*instrument.OPL2)
			if melodic != (kind == 2) {
				t.Fatalf("type %d melodic=%t",
					kind,
					melodic)
			}

			if melodic && (patch.Modulator.GetReg40() != 0x4d || patch.Carrier.GetReg40() != 0x97) {
				t.Fatalf("KSL/TL: %02x %02x",
					patch.Modulator.GetReg40(),
					patch.Carrier.GetReg40())
			}
		}
	}
}

func TestModuleHeaderToHeaderNil(t *testing.T) {
	if _, err := moduleHeaderToHeader(nil); err == nil {
		t.Fatalf("expected error when module header is nil")
	}
}

func TestConvertSCRSFullToInstrumentNilAncillary(t *testing.T) {
	scrs := &s3mfile.SCRSFull{}
	if _, err := convertSCRSFullToInstrument(scrs, false, false, nil); err == nil {
		t.Fatalf("expected error when SCRS ancillary is nil")
	}
}

func TestConvertSCRSFullToInstrumentClampsVolume(t *testing.T) {
	scrs := &s3mfile.SCRSFull{
		SCRS: s3mfile.SCRS{
			Ancillary: &s3mfile.SCRSNoneHeader{Volume: s3mfile.Volume(0x80), C2Spd: s3mfile.HiLo32{Lo: 1234}},
		},
	}

	inst, err := convertSCRSFullToInstrument(scrs, false, false, nil)
	if err != nil {
		t.Fatalf("unexpected error converting SCRS: %v", err)
	}

	if inst.Static.Volume != s3mVolume.MaxVolume {
		t.Fatalf("expected volume clamp to MaxVolume, got %v", inst.Static.Volume)
	}

	if inst.SampleRate != frequency.Frequency(1234) {
		t.Fatalf("expected sample rate 1234, got %v", inst.SampleRate)
	}
}

func TestS3MSoundBlasterFilterIsNotLED(t *testing.T) {
	file := &s3mfile.File{Head: s3mfile.ModuleHeader{Flags: 0x20, TrackerVersion: 0x1301}}
	data, err := convertS3MFileToSong(file, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}

	if !data.UsesSoundBlasterFilter() {
		t.Fatal("ST3 Sound Blaster flag lost")
	}

	for idx, cs := range data.ChannelSettings {
		if !cs.Memory.Shared.LowPassFilterEnable || cs.IsDefaultFilterEnabled() {
			t.Fatalf("channel %d: Sound Blaster flag installed %v",
				idx,
				cs.DefaultFilter)
		}
	}

	header := &s3mfile.SCRSDigiplayerHeader{}
	file.Instruments = []s3mfile.SCRSFull{{SCRS: s3mfile.SCRS{Ancillary: header}}}
	for _, test := range []struct {
		flag, address uint16
		want          bool
	}{
		{0, 0, false},
		{0x20, 1, true},
		{0x20, 0x100, false},
	} {
		file.Head.Flags = test.flag
		header.Reserved28[0], header.Reserved28[1] = byte(test.address), byte(test.address>>8)
		loaded, err := convertS3MFileToSong(file, nil, nil, false)
		if err != nil || loaded.UsesSoundBlasterFilter() != test.want {
			t.Fatalf("flag=%x GUS address=%x: expected filter=%t, err=%v",
				test.flag,
				test.address,
				test.want,
				err)
		}
	}
}

func TestS3MInitialTiming(t *testing.T) {
	for _, test := range []struct {
		writer             uint16
		speed, bpm         uint8
		wantSpeed, wantBPM int
	}{
		{0x1301, 255, 32, 6, 125}, {0x5123, 255, 32, 255, 32},
		{0x1320, 0, 31, 6, 125}, {0x5123, 0, 31, 6, 32},
		{0x1320, 254, 33, 254, 33}, {0x5123, 254, 33, 254, 33},
	} {
		file := &s3mfile.File{Head: s3mfile.ModuleHeader{TrackerVersion: test.writer, UltraClickRemoval: 16, InitialSpeed: test.speed, InitialTempo: test.bpm}}
		data, err := convertS3MFileToSong(file, nil, nil, false)
		if err != nil {
			t.Fatal(err)
		}

		if data.InitialTempo != test.wantSpeed || data.InitialBPM != test.wantBPM {
			t.Fatalf("%+v: got speed %d BPM %d",
				test,
				data.InitialTempo,
				data.InitialBPM)
		}
	}
}

func TestS3MGUSVoices(t *testing.T) {
	for _, test := range []struct {
		writer uint16
		count  uint8
		want   int
	}{
		{0x1301, 32, 16},
		{0x1310, 24, 24},
		{0x1320, 32, 32},
		{0x1321, 0, 16},
		{0x1321, 1, 14},
		{0x1321, 255, 32},
		{0x5123, 24, 16},
	} {
		file := &s3mfile.File{Head: s3mfile.ModuleHeader{TrackerVersion: test.writer, UltraClickRemoval: test.count}}
		data, err := convertS3MFileToSong(file, nil, nil, false)
		if err != nil {
			t.Fatal(err)
		}

		if got := data.GUSVoices(); got != test.want {
			t.Errorf("writer %04x, UltraClick %d: got %d voices, want %d",
				test.writer,
				test.count,
				got,
				test.want)
		}
	}
}

func TestS3MFMProfiles(t *testing.T) {
	for _, test := range []struct {
		version, extended uint16
		master, pcm, fm   byte
		deferSlide, real  bool
	}{
		{0x1301, 0, 0xc0, 64, 36, false, false},
		{0x1303, 0, 0xc0, 64, 36, true, false},
		{0x1303, 0, 64, 47, 26, true, false},
		{0x4100, 0, 0xc0, 64, 36, true, false},
		{0x4050 + 3298, 0, 0xb0, 48, 64, false, false},
		{0x4050 + 3299, 0, 0xb0, 48, 36, false, false},
		{0x4fff, 3298, 48, 35, 47, false, false},
		{0x4fff, 3299, 0x80, 48, 36, false, false},
		{0x5128, 0, 64, 64, 36, false, true},
		{0x5129, 0, 64, 64, 36, false, false},
		{0x5131, 0x12, 64, 64, 36, false, false},
		{0x5131, 0x13, 64, 64, 36, true, false},
	} {
		file := &s3mfile.File{Head: s3mfile.ModuleHeader{TrackerVersion: test.version, MixingVolume: s3mfile.Volume(test.master)}}
		binary.LittleEndian.PutUint16(file.Head.Reserved34[:], test.extended)
		data, err := convertS3MFileToSong(file, nil, nil, false)
		if err != nil {
			t.Fatal(err)
		}

		shared := data.ChannelSettings[0].Memory.Shared
		if byte(data.MixingVolume) != test.pcm || byte(data.FMVolume) != test.fm || shared.DeferOPLPorta != test.deferSlide || shared.OPLRealRetrig != test.real {
			t.Fatalf("%+v: gains %d %d, settings %+v",
				test,
				data.MixingVolume,
				data.FMVolume,
				shared)
		}
	}
}

func TestS3MDriverAddresses(t *testing.T) {
	for _, test := range []struct {
		writer, first, second uint16
		st3, soundBlaster     bool
		preamp                int
	}{
		{0x1300, 0, 0, true, true, 64},
		{0x1303, 0, 0, false, false, 64},
		{0x1320, 0, 0, false, false, 64},
		{0x1320, 0, 1, true, true, 64},
		{0x1303, 1, 2, true, false, 48},
		{0x1320, 0x100, 1, true, false, 48},
		{0x5123, 1, 2, false, false, 64},
	} {
		file := &s3mfile.File{Head: s3mfile.ModuleHeader{TrackerVersion: test.writer, UltraClickRemoval: 16, MixingVolume: 0xc0}}
		file.Head.InitialSpeed = 255
		const rate = 100000
		for _, address := range []uint16{test.first, test.second} {
			header := &s3mfile.SCRSDigiplayerHeader{Length: s3mfile.HiLo32{Lo: 1}}
			header.C2Spd = s3mfile.HiLo32{Hi: rate >> 16, Lo: rate & 0xffff}
			binary.LittleEndian.PutUint16(header.Reserved28[:], address)
			file.Instruments = append(file.Instruments, s3mfile.SCRSFull{SCRS: s3mfile.SCRS{Ancillary: header}, Sample: []byte{1}})
		}

		data, err := convertS3MFileToSong(file, nil, nil, false)
		if err != nil {
			t.Fatal(err)
		}

		shared := data.ChannelSettings[0].Memory.Shared
		if shared.ST3 != test.st3 || shared.SoundBlaster != test.soundBlaster || int(data.MixingVolume) != test.preamp {
			t.Fatalf("%+v: ST3=%t SoundBlaster=%t PCM=%d",
				test,
				shared.ST3,
				shared.SoundBlaster,
				data.MixingVolume)
		}

		wantRate, speed, bpm := rate, 255, 32
		if test.st3 {
			wantRate, speed, bpm = 65535, 6, 125
		}

		if int(data.Instruments[0].SampleRate) != wantRate || data.InitialTempo != speed || data.InitialBPM != bpm {
			t.Fatalf("%+v: rate=%v speed=%d BPM=%d",
				test,
				data.Instruments[0].SampleRate,
				data.InitialTempo,
				data.InitialBPM)
		}
	}
}

func TestS3MWriterChannels(t *testing.T) {
	for _, version := range []uint16{0x1300, 0x1301, 0x1303, 0x1320, 0x5123} {
		for _, address := range []byte{1, 2} {
			pcmHeader := &s3mfile.SCRSDigiplayerHeader{Length: s3mfile.HiLo32{Lo: 1}, Reserved28: [2]byte{address}}
			file := &s3mfile.File{Head: s3mfile.ModuleHeader{TrackerVersion: version, UltraClickRemoval: 16, MixingVolume: 0xc0}, Instruments: []s3mfile.SCRSFull{{SCRS: s3mfile.SCRS{Ancillary: pcmHeader}, Sample: []byte{1}}}}
			file.ChannelSettings = [32]s3mfile.ChannelSetting{0, 8, 16, 24}
			file.Panning = [32]s3mfile.PanningFlags{0x2f, 0x20, 0x20, 0x2f}
			data, err := convertS3MFileToSong(file, nil, nil, false)
			if err != nil {
				t.Fatal(err)
			}

			for idx, want := range []s3mPan.Panning{15, 0, 0, 15} {
				cs := data.ChannelSettings[idx]
				if idx >= 2 && (cs.Category != s3mfile.ChannelCategoryOPL2Melody || int(cs.GetOPLChannel()) != (idx-2)*8) {
					t.Fatalf("header %d: category %d slot %d",
						file.ChannelSettings[idx],
						cs.Category,
						cs.GetOPLChannel())
				}

				if cs.Memory.SuppressEndedRetrigger() != (version != 0x5123 && address == 1) {
					t.Fatalf("writer %04x address %d: wrong retrigger rule",
						version,
						address)
				}

				if idx >= 2 && version != 0x5123 {
					want = s3mPan.DefaultPanning
				}

				if cs.GetInitialPanning() != want {
					t.Fatalf("writer %04x channel %d pan %d want %d",
						version,
						idx,
						cs.GetInitialPanning(),
						want)
				}

				var legacy s3mPan.Panning
				if idx < 2 && version < 0x1320 && address == 1 {
					legacy = []s3mPan.Panning{3, 12}[idx]
				}

				if cs.Memory.LegacyStereoPan != legacy {
					t.Fatalf("writer %04x address %d channel %d: legacy pan %d",
						version,
						address,
						idx,
						cs.Memory.LegacyStereoPan)
				}

				for _, inst := range []uint8{0, 1} {
					event := channel.Data{What: s3mfile.PatternFlagCommand | s3mfile.PatternFlagNote, Note: 0x40, Instrument: inst, Command: 'O' - '@'}
					cs.Memory.SampleOffset(2)
					if ignored := channel.EffectFactory(&cs.Memory, event) == nil; ignored != (version <= 0x1301) {
						t.Fatalf("writer %04x instrument %d: ignored O00=%v",
							version,
							inst,
							ignored)
					}
				}
			}
		}
	}
}

func TestS3MLoopBounds(t *testing.T) {
	for _, bounds := range [][3]uint16{
		{0, 1, 0},
		{1, 2, 1},
		{0, 2, 2},
		{3, 2, 0},
		{4, 4, 0},
		{2, 20, 2},
	} {
		header := s3mfile.SCRSDigiplayerHeader{Length: s3mfile.HiLo32{Lo: 4}, Flags: s3mfile.SCRSFlagsLooped, LoopBegin: s3mfile.HiLo32{Lo: bounds[0]}, LoopEnd: s3mfile.HiLo32{Lo: bounds[1]}}
		converted, err := scrsDp30ToInstrument(&s3mfile.SCRSFull{Sample: []byte{1, 2, 3, 4}}, &header, true, true, nil)
		if err != nil {
			t.Fatal(err)
		}

		payload := converted.Inst.(*instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning])
		if payload.SustainLoop.Enabled() != (bounds[2] != 0) || bounds[2] != 0 && payload.SustainLoop.Length() != int(bounds[2]) {
			t.Fatalf("%v: %v",
				bounds,
				payload.SustainLoop)
		}
	}
}

func TestS3MStereoPlanes(t *testing.T) {
	for _, wide := range []bool{false, true} {
		header := s3mfile.ModuleHeader{SCRM: [4]byte{'S', 'C', 'R', 'M'}, InstrumentCount: 1, FileFormatInformation: 1}
		sample := s3mfile.SCRSDigiplayerHeader{Length: s3mfile.HiLo32{Lo: 3}, Flags: s3mfile.SCRSFlagsStereo | s3mfile.SCRSFlagsLooped, MemSeg: s3mfile.ParaPointer24{Lo: 12}, SCRS: [4]byte{'S', 'C', 'R', 'S'}}
		sample.LoopBegin.Lo, sample.LoopEnd.Lo = 1, 3
		planes := []byte{1, 3, 7, 254, 251, 247}
		if wide {
			sample.Flags |= s3mfile.SCRSFlags16Bit
			planes = []byte{0, 1, 0, 3, 0, 7, 0, 254, 0, 251, 0, 247}
		}

		var raw bytes.Buffer
		for _, part := range []any{header, [32]s3mfile.ChannelSetting{}, s3mfile.ParaPointer16(7), [14]byte{}, s3mfile.SCRSHeader{Type: s3mfile.SCRSTypeDigiplayer}, sample, planes} {
			if err := binary.Write(&raw, binary.LittleEndian, part); err != nil {
				t.Fatal(err)
			}
		}

		file, err := s3mfile.Read(bytes.NewReader(raw.Bytes()))
		if err != nil {
			t.Fatal(err)
		}

		for _, native := range []bool{false, true} {
			features := []feature.Feature{feature.PreConvertSamples{Enabled: native, DesiredFormat: pcm.SampleDataFormatNative}}
			data, err := convertS3MFileToSong(file, nil, features, false)
			if err != nil {
				t.Fatal(err)
			}

			payload := data.Instruments[0].Inst.(*instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning])
			reader := pcm.NewFrameReader(payload.Sample)
			for frame, want := range [][2]volume.Volume{{1, -2}, {3, -5}, {7, -9}, {3, -5}} {
				pos, _ := payload.SustainLoop.CalcPos(frame, payload.Sample.Length())
				got, err := reader.ReadFrame(pos)
				if err != nil || got.Channels != 2 || got.StaticMatrix[0] != want[0]/128 || got.StaticMatrix[1] != want[1]/128 {
					t.Fatalf("wide=%v native=%v frame %d: %v, %v",
						wide,
						native,
						frame,
						got,
						err)
				}
			}
		}
	}
}

func TestS3MLongSampleAndRates(t *testing.T) {
	for _, writer := range []struct {
		version uint16
		address byte
		st3     bool
	}{
		{0x1320, 1, true},
		{0x1320, 0, false},
		{0x5123, 0, false},
	} {
		for _, low := range []uint16{0, 1} {
			rate := s3mfile.HiLo32{Hi: 1, Lo: low}
			digi := &s3mfile.SCRSDigiplayerHeader{Length: s3mfile.HiLo32{Hi: 1, Lo: 4}, LoopBegin: s3mfile.HiLo32{Lo: 65534}, LoopEnd: s3mfile.HiLo32{Hi: 1, Lo: 3}, Flags: s3mfile.SCRSFlagsLooped, C2Spd: rate}
			digi.Reserved28[0] = writer.address
			file := &s3mfile.File{
				Head: s3mfile.ModuleHeader{
					TrackerVersion:    writer.version,
					UltraClickRemoval: 16,
				},
				Instruments: []s3mfile.SCRSFull{
					{SCRS: s3mfile.SCRS{Ancillary: digi}, Sample: make([]byte, 65540)},
					{SCRS: s3mfile.SCRS{Head: s3mfile.SCRSHeader{Type: s3mfile.SCRSTypeOPL2Melody}, Ancillary: &s3mfile.SCRSAdlibHeader{C2Spd: rate}}},
				},
			}

			data, err := convertS3MFileToSong(file, nil, nil, false)
			if err != nil {
				t.Fatal(err)
			}

			pcmInst, fmInst := data.Instruments[0], data.Instruments[1]
			wantPCM := frequency.Frequency(65536 + int(low))
			wantFM := wantPCM
			if writer.st3 {
				wantPCM = 65535
				wantFM = []frequency.Frequency{8363, 1024}[low]
			}

			payload := pcmInst.Inst.(*instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPan.Panning])
			pos, wrapped := payload.SustainLoop.CalcPos(65539, 65540)
			if pcmInst.GetLength().Pos != 65540 || !wrapped || pos != 65534 || pcmInst.SampleRate != wantPCM || fmInst.SampleRate != wantFM {
				t.Fatalf("writer %+v: length %v, wrap %d/%v, PCM %v FM %v",
					writer,
					pcmInst.GetLength(),
					pos,
					wrapped,
					pcmInst.SampleRate,
					fmInst.SampleRate)
			}
		}
	}
}

func TestMODLoaderRejectsInvalidData(t *testing.T) {
	if _, err := MOD(bytes.NewReader([]byte("bad")), nil); err == nil {
		t.Fatalf("expected error for invalid MOD data")
	}
}
