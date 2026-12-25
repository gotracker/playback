package settings

import "github.com/gotracker/playback/song"

type FMMode uint8

const (
	FMOff FMMode = iota
	FMOPL2
	FMDualOPL2
	FMRhythm
	FMOPL3
)

func (user *UserSettings) prepareFM(data song.Data) (song.Data, FMMode) {
	var rhythm bool
	if source, ok := data.(interface{ OPL2RhythmCopy() (song.Data, bool) }); ok && user.OPL2Rhythm {
		data, rhythm = source.OPL2RhythmCopy()
	}

	switch {
	case !user.Platform.HasFM() || !data.IsOPL2Enabled():
		return data, FMOff
	case rhythm:
		return data, FMRhythm
	case user.DualOPL2:
		return data, FMDualOPL2
	case user.OpenMPTOPL3:
		return data, FMOPL3
	default:
		if arrangement, ok := data.(interface{ RequiresOPL3() bool }); ok && arrangement.RequiresOPL3() {
			return data, FMOPL3
		}

		return data, FMOPL2
	}
}
