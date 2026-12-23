package settings

import (
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/player/render"
)

type Platform string

const (
	PlatformDefault    Platform = ""
	PlatformA500       Platform = "a500"
	PlatformA1200      Platform = "a1200"
	PlatformGUS        Platform = "gus"
	PlatformGUSMax     Platform = "gus-max"
	PlatformGUSPnP     Platform = "gus-pnp"
	PlatformPAS        Platform = "pas"
	PlatformPAS16      Platform = "pas16"
	PlatformSB1        Platform = "sb1"
	PlatformSB2        Platform = "sb2"
	PlatformSBPro1     Platform = "sb-pro-1"
	PlatformSBPro2     Platform = "sb-pro-2"
	PlatformSB16       Platform = "sb16"
	PlatformAWE32      Platform = "awe32"
	PlatformAWE64      Platform = "awe64"
	PlatformAdLib      Platform = "adlib"
	PlatformAdLibGold  Platform = "adlib-gold"
	PlatformWSS        Platform = "wss"
	PlatformES488      Platform = "es488"
	PlatformES688      Platform = "es688"
	PlatformES1488     Platform = "es1488"
	PlatformESS        Platform = "ess"
	PlatformES1868     Platform = "es1868"
	PlatformES1869     Platform = "es1869"
	PlatformES1968     Platform = "es1968"
	PlatformCrystal    Platform = "crystal"
	PlatformSoundscape Platform = "soundscape"
	PlatformCovox      Platform = "covox"
	PlatformDisney     Platform = "disney"
)

func (platform Platform) IsGUS() bool {
	switch platform {
	case PlatformGUS, PlatformGUSMax, PlatformGUSPnP:
		return true
	}

	return false
}

func (platform Platform) UsesST3SoundBlaster() bool {
	switch platform {
	case PlatformDefault, PlatformSBPro1, PlatformSBPro2, PlatformSB16:
		return true
	}

	return false
}

func (platform Platform) HasFM() bool {
	switch platform {
	case PlatformA500, PlatformA1200, PlatformES1968, PlatformCovox, PlatformDisney:
		return false
	}

	return !platform.IsGUS()
}

func (platform Platform) PCM(voices int) (clock, divisor, bits int, mono bool) {
	switch platform {
	case PlatformGUS, PlatformGUSMax:
		return 617400, min(32, max(14, voices)), 16, false
	case PlatformES488, PlatformES1488:
		return 44100, 1, 12, true
	case PlatformES1868:
		return 795444, 18, 16, false
	case PlatformGUSPnP, PlatformPAS16, PlatformAWE32, PlatformAWE64, PlatformES688, PlatformESS, PlatformSB16:
		return 44100, 1, 16, false
	case PlatformSBPro1, PlatformSBPro2:
		return 1000000, 46, 8, false
	case PlatformWSS, PlatformES1869, PlatformES1968, PlatformCrystal, PlatformSoundscape:
		return 48000, 1, 16, false
	case PlatformPAS:
		return 44100, 1, 8, false
	case PlatformAdLibGold:
		return 44100, 1, 12, false
	case PlatformAdLib:
		return 44100, 1, 0, true
	case PlatformSB1:
		return 1000000, 46, 8, true
	case PlatformSB2:
		return 1000000, 23, 8, true
	case PlatformCovox:
		return 22050, 1, 8, true
	case PlatformDisney:
		return 7000, 1, 8, true
	}

	return 0, 0, 0, false
}

func (platform Platform) PaulaModel() sampling.PaulaModel {
	switch platform {
	case PlatformA500:
		return sampling.PaulaA500
	case PlatformA1200:
		return sampling.PaulaA1200
	default:
		return sampling.PaulaOff
	}
}

func (platform Platform) newOutput(_ *UserSettings, voices int) render.AudioOutput {
	return render.AudioOutput{DAC: mixing.NewCardDAC(platform.PCM(voices))}
}

func (s *UserSettings) ApplyPlatformDefaults() {
	if s.Platform == s.appliedPlatform {
		return
	}

	if s.appliedPlatform.IsGUS() {
		if s.Resampler == gusLinear {
			s.Resampler = s.beforeGUS
		}

		s.beforeGUS = nil
	}

	s.appliedPlatform = s.Platform
	s.Platform.hardware().applyDefaults(s)
}

func (platform Platform) applyDefaults(s *UserSettings) {
	s.Paula = platform.PaulaModel()
	switch platform {
	case PlatformSB16, PlatformSBPro2, PlatformAWE32, PlatformAWE64, PlatformPAS16,
		PlatformAdLibGold, PlatformWSS, PlatformCrystal,
		PlatformES688, PlatformES1488, PlatformESS, PlatformES1868, PlatformES1869:
		s.OpenMPTOPL3 = true
	default:
		s.OpenMPTOPL3 = false
	}

	s.DualOPL2 = s.Platform == PlatformSBPro1 || s.Platform == PlatformPAS
	s.OPL2Rhythm = false
	s.SBProStereo = s.Platform == PlatformSBPro1 || s.Platform == PlatformSBPro2
	s.SoundBlasterFilter = s.SBProStereo
}
