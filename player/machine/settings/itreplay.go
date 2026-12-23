package settings

import "github.com/gotracker/playback/song"

type ITReplay struct {
	IgnoreHighOffset    bool
	NoVolumeSwing       bool
	NoTempoSlides       bool
	BasicVolumeColumn   bool
	NoFilterMacros      bool
	NoInstrumentFilters bool
	ClassicFilters      bool
	RestartPortaSample  bool
	LegacyMultiSample   bool
	LegacyCombinedPorta bool
}

func (replay ITReplay) prepare(data song.Data) song.Data {
	if source, ok := data.(interface{ ITPlaybackCopy(ITReplay) song.Data }); ok {
		return source.ITPlaybackCopy(replay)
	}

	return data
}
