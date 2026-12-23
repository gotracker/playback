package channel

import (
	"github.com/gotracker/playback"
	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/song"
)

type ChannelCommand DataEffect

const (
	MODRetriggerCommand     = 0x80
	MODFineSlideCommand     = 0x81
	MODDeferredTempoCommand = 0x82
	MODPanCommand           = 0x83
	MODSurroundCommand      = 0x84
)

// Factory produces an effect for the provided channel pattern data
func EffectFactory(mem *Memory, data song.ChannelData[s3mVolume.Volume]) playback.Effect {
	if data == nil {
		return nil
	}

	d, _ := data.(Data)
	if !d.What.HasCommand() {
		return nil
	}

	mod := mem.Shared != nil && mem.Shared.ModCompatibility
	if mod {
		switch d.Command {
		case MODPanCommand:
			return modPan(d.Info)
		case MODSurroundCommand:
			return modPan(s3mPanning.Surround)
		case MODDeferredTempoCommand:
			return modTempo(d.Info)
		case MODRetriggerCommand:
			return MODRetrigger{
				Interval: int(d.Info & 0xf),
				HasNote:  d.HasNote() && d.Note < 0xfe,
			}

		case MODFineSlideCommand:
			if d.Info&15 == 0 {
				return nil
			}

			switch d.Info >> 4 {
			case 1:
				return FinePortaUp(0xf0 | d.Info&15)
			case 2:
				return FinePortaDown(0xf0 | d.Info&15)
			case 0xa:
				return FineVolumeSlideUp(d.Info<<4 | 15)
			case 0xb:
				return FineVolumeSlideDown(0xf0 | d.Info&15)
			}
		}
	} else if d.Command != 0 {
		param := mem.LastNonZero(d.Info)
		switch d.Command + '@' {
		case 'E', 'F', 'I', 'J', 'Q', 'R', 'S':
			d.Info = param
		}
	}

	if mem.Shared != nil && mem.Shared.ST321Effects {
		switch d.Command + '@' {
		case 'M', 'N', 'P', 'W', 'X', 'Y', 'Z', '@' + 28:
			return nil
		case 'S':
			switch d.Info >> 4 {
			case 0x8:
				if !mem.Shared.GUSPanning {
					return nil
				}
			case 0x5, 0x6, 0x9, 0xf:
				return nil
			}
		}
	}

	switch d.Command + '@' {
	case '@': // unused
		return nil
	case 'A': // Set Speed
		return SetSpeed(d.Info)
	case 'B': // Pattern Jump
		return OrderJump(d.Info)
	case 'C': // Pattern Break
		return RowJump(d.Info)
	case 'D': // Volume Slide / Fine Volume Slide
		return volumeSlideFactory(mem, d.Command, d.Info)
	case 'E': // Porta Down/Fine Porta Down/Xtra Fine Porta
		xx := d.Info
		x := xx >> 4
		if !mod && x == 0x0F {
			return FinePortaDown(xx)
		} else if !mod && x == 0x0E {
			return ExtraFinePortaDown(xx)
		}

		return PortaDown(d.Info)
	case 'F': // Porta Up/Fine Porta Up/Extra Fine Porta Down
		xx := d.Info
		x := xx >> 4
		if !mod && x == 0x0F {
			return FinePortaUp(xx)
		} else if !mod && x == 0x0E {
			return ExtraFinePortaUp(xx)
		}

		return PortaUp(d.Info)
	case 'G': // Porta to note
		return PortaToNote(d.Info)
	case 'H': // Vibrato
		return Vibrato(d.Info)
	case 'I': // Tremor
		return Tremor(d.Info)
	case 'J': // Arpeggio
		return Arpeggio(d.Info)
	case 'K': // Vibrato+Volume Slide
		return NewVibratoVolumeSlide(mem, d.Command, d.Info)
	case 'L': // Porta+Volume Slide
		return NewPortaVolumeSlide(mem, d.Command, d.Info)
	case 'M':
		if d.Info > 64 {
			return nil
		}

		return mixVolume{'M', d.Info}
	case 'N':
		return mixVolume{'N', mem.channelSlide.Coalesce(d.Info)}
	case 'O': // Sample Offset
		if d.Info == 0 && mem.Shared != nil && mem.Shared.IgnoreOffsetRecall {
			return nil
		}

		return SampleOffset(d.Info)
	case 'P': // Pan Slide
		return PanSlide(mem.panSlide.Coalesce(d.Info))
	case 'Q': // Retrig + Volume Slide
		return RetrigVolumeSlide(d.Info)
	case 'R': // Tremolo
		return Tremolo(d.Info)
	case 'S': // Special
		return specialEffect(mem, d)
	case 'T': // Set Tempo
		return SetTempo(d.Info)
	case 'U': // Fine Vibrato
		return FineVibrato(d.Info)
	case 'V': // Global Volume
		return SetGlobalVolume(d.Info)
	case 'W':
		return mixVolume{'W', mem.globalSlide.Coalesce(d.Info)}
	case 'X':
		if d.Info <= 0x80 || d.Info == 0xa4 {
			return StereoPan(d.Info)
		}

		return nil
	case 'Z', '@' + 28:
		return MIDIMacro(d.Info)
	case 'Y':
		speed, depth := mem.panbrello.CoalesceNibbles(d.Info)
		return playback.Panbrello[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]{Command: 'Y', Param: byte(d.Info), Speed: byte(speed), Depth: byte(depth)}
	default:
	}

	return UnhandledCommand{Command: d.Command, Info: d.Info}
}

func specialEffect(mem *Memory, data Data) playback.Effect {
	switch data.Info >> 4 {
	case 0x0: // Set Filter on/off
		return EnableFilter(data.Info)
	case 0x1:
		return playback.Glissando[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning](data.Info)
	case 0x2: // Set FineTune
		return SetFinetune(data.Info)
	case 0x3: // Set Vibrato Waveform
		return SetVibratoWaveform(data.Info)
	case 0x4: // Set Tremolo Waveform
		return SetTremoloWaveform(data.Info)
	case 0x5: // Panbrello
		return playback.Panbrello[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]{Command: 'S', Param: byte(data.Info)}
	case 0x6: // Fine Pattern Delay
		return FinePatternDelay(data.Info)
	case 0x7: // unused
		return nil
	case 0x8: // Set Pan Position
		return SetPanPosition(data.Info)
	case 0x9: // Sound Control
		return soundControlEffect(data)
	case 0xA: // Stereo Control
		return StereoControl(data.Info)
	case 0xB: // Pattern Loop
		return PatternLoop(data.Info)
	case 0xC: // Note Cut
		return NoteCut(data.Info)
	case 0xD: // Note Delay
		return NoteDelay(data.Info)
	case 0xE: // Pattern Delay
		return PatternDelay(data.Info)
	case 0xF:
		if mem.Shared != nil && mem.Shared.ModCompatibility {
			return invertLoop(data.Info & 15)
		}

		return SetActiveMacro(data.Info)
	default:
	}
	return UnhandledCommand{Command: data.Command, Info: data.Info}
}

type continuedSlide struct{ playback.Effect }

func (e continuedSlide) String() string { return e.TraceData() }

func (e continuedSlide) Tick(ch index.Channel, m machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], tick int) error {
	if tick == 0 {
		return nil
	}

	return m.DoInstructionTick(ch, e.Effect)
}

func volumeSlideFactory(mem *Memory, cd uint8, ce DataEffect) playback.Effect {
	if mem.Shared != nil && mem.Shared.ModCompatibility {
		if ce&0xf0 != 0 {
			return VolumeSlideUp(ce)
		}

		return VolumeSlideDown(ce)
	}

	xy := mem.LastNonZero(ce)
	x, y := xy>>4, xy&0x0f
	var slide playback.Effect
	switch {
	case y == 15 && x != 0:
		slide = FineVolumeSlideUp(xy)
	case x == 15 && y != 0:
		slide = FineVolumeSlideDown(xy)
	case y == 0:
		slide = VolumeSlideUp(xy)
	default:
		slide = VolumeSlideDown(xy)
	}

	if mem.Shared != nil && mem.Shared.ST3 && (cd == 'K'-'@' || cd == 'L'-'@') {
		return continuedSlide{slide}
	}

	return slide
}

func soundControlEffect(data Data) playback.Effect {
	switch data.Info & 0xF {
	case 0x0, 0x1: // Surround Off/On
		// only S91 is supported directly by S3M (OpenMPT has additional surround commands)
		return SurroundOn(data.Info)
	case 0x8, 0x9: // Reverb Off/On
		return playback.ReverbSend[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]{Command: 'S', Enabled: data.Info == 0x99}
	case 0xA: // Center Surround
	case 0xB: // Quad Surround
	case 0xC: // Global Filters
	case 0xD: // Local Filters
	case 0xE: // Play Forward
	case 0xF: // Play Backward
	}
	return UnhandledCommand{Command: data.Command, Info: data.Info}
}
