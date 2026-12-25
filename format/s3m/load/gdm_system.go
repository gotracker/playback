package load

import (
	"github.com/gotracker/playback/format/s3m/layout"
	s3mPeriod "github.com/gotracker/playback/format/s3m/period"
	"github.com/gotracker/playback/format/s3m/settings"
	"github.com/gotracker/playback/system"
)

const (
	gdmMOD = iota + 1
	gdmMTM
	gdmS3M
	gdm669
	gdmFAR
	gdmULT
	gdmSTM
	gdmMED
	gdmPSM
)

type gdmSystem struct {
	system.ClockableSystem
	origin uint16
}

func (mode gdmSystem) OriginalFormat() string {
	return [...]string{"", "mod", "mtm", "s3m", "669", "far", "ult", "stm", "med", "psm"}[mode.origin]
}

func (mode gdmSystem) modColumns() bool {
	return mode.origin == gdmMOD || mode.origin == gdmMED
}

func (mode gdmSystem) configure(data *layout.Song, amiga bool) {
	data.System = mode
	data.Amiga = amiga
	shared := data.ChannelSettings[0].Memory.Shared
	shared.ModCompatibility = mode.modColumns() || mode.origin == gdmMTM
	shared.AmigaLimits = amiga
	shared.ST3 = mode.origin == gdmS3M
	shared.ST2Vibrato = mode.origin == gdmSTM
	if amiga {
		data.MS = settings.GetMachineSettings(true)
	}
}

func (mode gdmSystem) rate(hertz uint16) uint32 {
	if !mode.modColumns() && mode.origin != gdmMTM {
		return uint32(hertz)
	}

	rates := [...]uint16{8363, 8424, 8485, 8547, 8608, 8671, 8734, 8797, 7894, 7951, 8009, 8067, 8125, 8184, 8244, 8303}
	for fine, rate := range rates {
		if rate == hertz {
			return uint32(s3mPeriod.CalcFinetuneC4SampleRate(byte(fine) ^ 8))
		}
	}

	return uint32(s3mPeriod.DefaultC4SampleRate)
}
