package modconv

import (
	"bytes"
	"encoding/binary"
	"io"

	modfile "github.com/gotracker/goaudiofile/music/tracked/mod"
	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"

	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/layout"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/song"
)

type modPlayback struct {
	amiga        bool
	startrekker  bool
	noisetracker bool
	proTracker   bool
	pan7Bit      bool
	ignorePan    bool
	invertLoop   bool
}

func detectPlayback(file *modfile.File) modPlayback {
	signature := string(file.Head.Sig[:])
	noiseTracker := IsNoiseTracker(file)
	proTracker := signature == "M.K." || signature == "M!K!" || signature == "PATT"
	for _, sample := range file.Head.Instrument {
		if sample.Len != 0 && sample.LoopEnd == 0 {
			proTracker = false
		}
	}

	var left, extended, invertLoop bool
	startrekker := signature[:3] == "FLT" || signature[:3] == "EXO"
	amiga := !IsWOW(file) && (signature[0] < '1' || signature[0] > '9')
	led, transitions := false, 0
	var maxPan byte
	var active [maxPatternBlocks]bool
	for _, order := range file.Head.Order[:file.Head.SongLen] {
		active[order] = true
	}

	for idx, pattern := range file.Patterns {
		if idx >= len(active) || !active[idx] {
			continue
		}

		for _, row := range pattern {
			for _, cell := range row {
				if (proTracker || amiga) && !noiseTracker && !amigaPeriod(cell.Period()) {
					proTracker, amiga = false, false
				}

				param := byte(cell.EffectParameter())
				switch cell.Effect() {
				case 8:
					maxPan = max(maxPan, param)
					left = left || param < 0x80
					extended = extended || param > 0x8f && param != 0xa4
				case 14:
					if !startrekker && param < 0x10 && led != (param&1 == 0) {
						led = !led
						transitions++
					}

					invertLoop = invertLoop || param > 0xf0
					if param>>4 == 8 {
						maxPan = max(maxPan, param<<4)
					}
				}
			}
		}
	}

	return modPlayback{
		amiga:        amiga && transitions < 7,
		startrekker:  startrekker,
		noisetracker: noiseTracker,
		proTracker:   proTracker,
		pan7Bit:      !noiseTracker && left && !extended && maxPan >= 0x30,
		ignorePan:    proTracker && maxPan < 0x30,
		invertLoop:   invertLoop,
	}
}

func convertMODPatternToS3M(mp *modfile.Pattern, mode modPlayback, wide song.Pattern) (*s3mfile.PackedPattern, error) {
	w := &bytes.Buffer{}

	for rowNum, row := range mp {
		worthwhileChannels := 0
		unpackedChannels := make(layout.Row, len(row))
		for c, chn := range row {
			sampleNumber := chn.Instrument()
			samplePeriod := chn.Period()
			effect := chn.Effect()
			effectParameter := channel.DataEffect(chn.EffectParameter())

			u := &unpackedChannels[c]
			*u = channel.Data{
				What:       s3mfile.PatternFlags(c & 0x1F),
				Note:       s3mfile.EmptyNote,
				Instrument: sampleNumber,
				Volume:     s3mVolume.Volume(s3mfile.EmptyVolume),
				Command:    uint8(0),
				Info:       channel.DataEffect(0),
			}

			if sampleNumber != 0 || samplePeriod != 0 && samplePeriod != 0xfff {
				u.What |= s3mfile.PatternFlagNote
				u.Note = modPeriodToNote(samplePeriod * 4)
			}
			if effect != 0 || effectParameter != 0 {
				u.Info = effectParameter
				switch effect {
				case 0xF: // Set Speed / Tempo
					u.What |= s3mfile.PatternFlagCommand
					if mode.startrekker {
						u.Command = 'A' - '@'
						u.Info = min(u.Info, 31)
					} else if mode.noisetracker || u.Info < 0x20 {
						u.Command = 'A' - '@' // Set Speed
					} else if mode.proTracker {
						u.Command = channel.MODDeferredTempoCommand
					} else {
						u.Command = 'T' - '@' // Tempo
					}
				case 0xB: // Pattern Jump
					u.What |= s3mfile.PatternFlagCommand
					u.Command = 'B' - '@'
				case 0xD: // Pattern Break
					u.What |= s3mfile.PatternFlagCommand
					u.Command = 'C' - '@'
					if mode.noisetracker {
						u.Info = 0
					}

				case 0xA: // Volume Slide
					u.What |= s3mfile.PatternFlagCommand
					u.Command = 'D' - '@'
				case 0x2: // Porta Down
					u.What |= s3mfile.PatternFlagCommand
					u.Command = 'E' - '@'
				case 0x1: // Porta Up
					u.What |= s3mfile.PatternFlagCommand
					u.Command = 'F' - '@'
				case 0x3: // Porta to Note
					u.What |= s3mfile.PatternFlagCommand
					u.Command = 'G' - '@'
				case 0x4: // Vibrato
					u.What |= s3mfile.PatternFlagCommand
					u.Command = 'H' - '@'
				case 0x0: // Arpeggio
					u.What |= s3mfile.PatternFlagCommand
					u.Command = 'J' - '@'
				case 0x6: // Vibrato+VolSlide
					u.What |= s3mfile.PatternFlagCommand
					u.Command = 'K' - '@'
				case 0x5: // Porta+VolSlide
					u.What |= s3mfile.PatternFlagCommand
					u.Command = 'L' - '@'
				case 0x9: // Sample Offset
					u.What |= s3mfile.PatternFlagCommand
					u.Command = 'O' - '@'
				case 0x7: // Tremolo
					u.What |= s3mfile.PatternFlagCommand
					u.Command = 'R' - '@'
				case 0xC: // Set Volume
					u.What |= s3mfile.PatternFlagVolume
					u.Volume = s3mVolume.Volume(u.Info)
				case 0x8: // Set Pan (mod-style)
					if mode.ignorePan {
						break
					}

					u.What |= s3mfile.PatternFlagCommand
					u.Command = channel.MODPanCommand
					if mode.pan7Bit {
						if effectParameter == 0xa4 {
							u.Command = channel.MODSurroundCommand
						} else {
							u.Info = channel.DataEffect(min(255, int(effectParameter)*2))
						}
					}
				}

				if effect == 0xE && !mode.startrekker {
					// special
					switch effectParameter >> 4 {
					case 0x1, 0x2, 0xA, 0xB: // Fine Vol/Porta slides
						u.What |= s3mfile.PatternFlagCommand
						u.Command = channel.MODFineSlideCommand
					case 0x9: // Retrig+VolSlide
						u.What |= s3mfile.PatternFlagCommand
						u.Command = channel.MODRetriggerCommand
						u.Info = channel.DataEffect(effectParameter & 0x0F)
					case 0x0: // Set Filter on/off
						u.What |= s3mfile.PatternFlagCommand
						u.Command = 'S' - '@'
						u.Info = channel.DataEffect(0x00 | (effectParameter & 0x0F))
					case 0x3: // Set Glissando on/off
						u.What |= s3mfile.PatternFlagCommand
						u.Command = 'S' - '@'
						u.Info = channel.DataEffect(0x10 | (effectParameter & 0x0F))
					case 0x5: // Set FineTune
						if samplePeriod == 0 {
							break
						}

						u.What |= s3mfile.PatternFlagCommand
						u.Command = 'S' - '@'
						u.Info = 0x20 | ((effectParameter & 15) ^ 8)
					case 0x4: // Set Vibrato Waveform
						u.What |= s3mfile.PatternFlagCommand
						u.Command = 'S' - '@'
						u.Info = channel.DataEffect(0x30 | (effectParameter & 0x0F))
					case 0x7: // Set Tremolo Waveform
						u.What |= s3mfile.PatternFlagCommand
						u.Command = 'S' - '@'
						u.Info = channel.DataEffect(0x40 | (effectParameter & 0x0F))
					case 0x8: // Set Pan Position
						if mode.ignorePan {
							break
						}

						u.What |= s3mfile.PatternFlagCommand
						u.Command = 'S' - '@'
						u.Info = channel.DataEffect(0x80 | (effectParameter & 0x0F))
					case 0x6: // Pattern Loop
						u.What |= s3mfile.PatternFlagCommand
						u.Command = 'S' - '@'
						u.Info = channel.DataEffect(0xB0 | (effectParameter & 0x0F))
					case 0xC: // Note Cut
						u.What |= s3mfile.PatternFlagCommand
						u.Command = 'S' - '@'
						u.Info = channel.DataEffect(0xC0 | (effectParameter & 0x0F))
					case 0xD: // Note Delay
						u.What |= s3mfile.PatternFlagCommand
						u.Command = 'S' - '@'
						u.Info = channel.DataEffect(0xD0 | (effectParameter & 0x0F))
					case 0xE: // Pattern Delay
						u.What |= s3mfile.PatternFlagCommand
						u.Command = 'S' - '@'
						u.Info = channel.DataEffect(0xE0 | (effectParameter & 0x0F))
					case 0xF: // Funk Repeat
						u.What |= s3mfile.PatternFlagCommand
						u.Command = 'S' - '@'
						u.Info = channel.DataEffect(0xF0 | (effectParameter & 0x0F))
					}
				}
			}

			if u.What.HasNote() || u.What.HasCommand() || u.What.HasVolume() {
				worthwhileChannels = c + 1
			}
		}

		if wide != nil {
			for ch := 32; ch < worthwhileChannels; ch++ {
				unpackedChannels[ch].MODChannel = uint8(ch)
			}

			wide[rowNum] = unpackedChannels[:worthwhileChannels]
		}

		for c, u := range unpackedChannels {
			if c >= min(32, worthwhileChannels) {
				break
			}

			if u.What.HasNote() || u.What.HasCommand() || u.What.HasVolume() {
				if err := binary.Write(w, binary.LittleEndian, u.What); err != nil {
					return nil, err
				}
				if u.What.HasNote() {
					if err := binary.Write(w, binary.LittleEndian, u.Note); err != nil {
						return nil, err
					}
					if err := binary.Write(w, binary.LittleEndian, u.Instrument); err != nil {
						return nil, err
					}
				}
				if u.What.HasVolume() {
					if err := binary.Write(w, binary.LittleEndian, u.Volume); err != nil {
						return nil, err
					}
				}
				if u.What.HasCommand() {
					if err := binary.Write(w, binary.LittleEndian, u.Command); err != nil {
						return nil, err
					}
					if err := binary.Write(w, binary.LittleEndian, u.Info); err != nil {
						return nil, err
					}
				}
			}
		}
		if err := binary.Write(w, binary.LittleEndian, uint8(0)); err != nil {
			return nil, err
		}
	}

	pattern := s3mfile.PackedPattern{
		Length: uint16(w.Len() + 2),
		Data:   w.Bytes(),
	}

	return &pattern, nil
}

var (
	finetuneC4SampleRates = [...]s3mfile.C2SPD{
		8363, 8413, 8463, 8529, 8581, 8651, 8723, 8757,
		7895, 7941, 7985, 8046, 8107, 8169, 8232, 8280,
	}
)

var (
	modPeriodTable = [...]modfile.Period{
		27392, 25856, 24384, 23040, 21696, 20480, 19328, 18240, 17216, 16256, 15360, 14496,
		13696, 12928, 12192, 11520, 10848, 10240, 9664, 9120, 8608, 8128, 7680, 7248,
		6848, 6464, 6096, 5760, 5424, 5120, 4832, 4560, 4304, 4064, 3840, 3624,
		3424, 3232, 3048, 2880, 2712, 2560, 2416, 2280, 2152, 2032, 1920, 1812,
		1712, 1616, 1524, 1440, 1356, 1280, 1208, 1140, 1076, 1016, 960, 906,
		856, 808, 762, 720, 678, 640, 604, 570, 538, 508, 480, 453,
		428, 404, 381, 360, 339, 320, 302, 285, 269, 254, 240, 226,
		214, 202, 190, 180, 170, 160, 151, 143, 135, 127, 120, 113,
		107, 101, 95, 90, 85, 80, 75, 71, 67, 63, 60, 56,
		// unsupported
		53, 50, 47, 45, 42, 40, 37, 35, 33, 31, 30, 28,
		26, 25, 23, 22, 21, 20, 18, 17, 16, 15, 15, 14,
	}
)

func modPeriodToNote(period modfile.Period) s3mfile.Note {
	if period == 0 || period == 0xfff*4 {
		return s3mfile.EmptyNote
	}

	nearest := len(modPeriodTable) - 1
	for idx, value := range modPeriodTable {
		if period >= value {
			nearest = idx
			if idx > 0 && modPeriodTable[idx-1]-period < period-value {
				nearest--
			}

			break
		}
	}

	return s3mfile.Note(nearest/12<<4 | nearest%12)
}

func splitLength(value int) s3mfile.HiLo32 {
	return s3mfile.HiLo32{Lo: uint16(value), Hi: uint16(value >> 16)}
}

func convertMODInstrumentToS3M(num int, inst *modfile.InstrumentHeader, samp []uint8, channels int) (*s3mfile.SCRSFull, error) {
	loopLen := inst.LoopEnd.Value()
	start := inst.LoopStart.Value()
	if loopLen > 2 && start+loopLen > len(samp) && start/2+loopLen <= len(samp) {
		start /= 2
	}

	if len(samp) == 2 {
		samp = nil
	}

	end := min(start+loopLen, len(samp))
	if end-start < 4 || channels == 4 && start == 0 && end <= 8 && end < len(samp) {
		start, end = 0, 0
	}

	anc := s3mfile.SCRSDigiplayerHeader{
		Length: splitLength(len(samp)),
		C2Spd: s3mfile.HiLo32{
			Lo: uint16(finetuneC4SampleRates[inst.FineTune&0xF]),
		},
		Volume:    s3mfile.Volume(inst.Volume),
		LoopBegin: splitLength(start),
		LoopEnd:   splitLength(end),
	}

	if end > start {
		anc.Flags |= s3mfile.SCRSFlagsLooped
	}

	scrs := s3mfile.SCRSFull{
		SCRS: s3mfile.SCRS{
			Head: s3mfile.SCRSHeader{
				Type:     s3mfile.SCRSTypeDigiplayer,
				Filename: [12]byte{'i', 'n', 's', 't', '0' + byte(num+1)/10, '0' + byte(num+1)%10, '.', 'b', 'i', 'n'},
			},
			Ancillary: &anc,
		},
	}

	copy(anc.SampleName[:], inst.Name[:])

	scrs.Sample = samp
	return &scrs, nil
}

// Read reads a MOD file from the reader `r` and creates an internal S3M File representation
func Read(r io.Reader) (*s3mfile.File, error) {
	file, _, err := ReadWithRestart(r)
	return file, err
}

func ReadWithRestart(r io.Reader) (*s3mfile.File, uint8, error) {
	file, restart, _, err := ReadWithPlayback(r)
	return file, restart, err
}

func ReadWithPlayback(r io.Reader) (*s3mfile.File, uint8, bool, error) {
	file, restart, options, err := ReadWithOptions(r)
	return file, restart, options.ProTracker, err
}

type PlaybackOptions struct {
	Amiga        bool
	ProTracker   bool
	OneShot      bool
	InvertLoop   bool
	WidePatterns []song.Pattern
}

func ReadWithOptions(r io.Reader) (*s3mfile.File, uint8, PlaybackOptions, error) {
	mf, err := ReadSource(r)
	if err != nil {
		return nil, 0, PlaybackOptions{}, err
	}

	return Convert(mf)
}

func Convert(mf *modfile.File) (*s3mfile.File, uint8, PlaybackOptions, error) {
	// assume we've got a valid channel number at this pattern:row
	numCh := len(mf.Patterns[0][0])

	f := s3mfile.File{
		Head: s3mfile.ModuleHeader{
			Name:                  [28]byte{},
			Reserved1C:            0x1A, // 0x1A = magic
			Type:                  16,   // 16 = ST3 module
			OrderCount:            uint16(mf.Head.SongLen),
			InstrumentCount:       31,
			PatternCount:          uint16(len(mf.Patterns)),
			Flags:                 0x0010, // amigaLimits (0x0010)
			TrackerVersion:        0x1300, // 0x1300 = specific version to support above flags
			FileFormatInformation: 1,      // 1 = signed samples
			SCRM:                  [4]byte{'S', 'C', 'R', 'M'},
			GlobalVolume:          s3mfile.DefaultVolume,
			InitialSpeed:          6,
			InitialTempo:          125,
			MixingVolume:          s3mfile.Volume(0x30) | s3mfile.Volume(0x80), // default mixing volume (0x30) for a converted mod in st3, stereo enabled (0x80)
			UltraClickRemoval:     uint8(numCh) * 2,
			DefaultPanValueFlag:   252, // load pan settings
		},
	}

	copy(f.Head.Name[:], mf.Head.Name[:])

	f.OrderList = mf.Head.Order[:int(mf.Head.SongLen)]

	for i := 0; i < 32; i++ {
		if i >= numCh {
			f.ChannelSettings[i] = 255
			continue
		}

		// MODs process in 0 -> max channel order, so shove them all in the left category in order
		f.ChannelSettings[i] = s3mfile.MakeChannelSetting(true, s3mfile.ChannelCategoryPCMLeft, i)

		if i%4 == 0 || i%4 == 3 {
			f.Panning[i] = s3mfile.DefaultPanningLeft
		} else {
			f.Panning[i] = s3mfile.DefaultPanningRight
		}
	}

	mode := detectPlayback(mf)
	var wide []song.Pattern
	if numCh > len(f.ChannelSettings) {
		wide = make([]song.Pattern, len(mf.Patterns))
	}

	f.Patterns = make([]s3mfile.PackedPattern, f.Head.PatternCount)
	for i, p := range mf.Patterns {
		var rows song.Pattern
		if wide != nil {
			rows = make(song.Pattern, len(p))
			wide[i] = rows
		}

		pattern, err := convertMODPatternToS3M(&p, mode, rows)
		if err != nil {
			return nil, 0, PlaybackOptions{}, err
		}

		if pattern == nil {
			continue
		}

		f.Patterns[i] = *pattern
	}

	f.Instruments = make([]s3mfile.SCRSFull, len(mf.Samples))
	for instNum, inst := range mf.Head.Instrument {
		scrs, err := convertMODInstrumentToS3M(instNum, &inst, mf.Samples[instNum], numCh)
		if err != nil {
			return nil, 0, PlaybackOptions{}, err
		}

		if scrs == nil {
			scrs = &s3mfile.SCRSFull{}
		}

		f.Instruments[instNum] = *scrs
	}

	restart := mf.Head.RestartPos
	if restart >= mf.Head.SongLen || restart == 0x78 && numCh == 4 {
		restart = 0
	}

	opt := PlaybackOptions{
		Amiga:        mode.amiga,
		WidePatterns: wide,
		ProTracker:   mode.proTracker,
		OneShot:      mode.ignorePan && mf.Head.RestartPos != 0x7f,
		InvertLoop:   mode.invertLoop,
	}

	return &f, restart, opt, nil
}
