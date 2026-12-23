package settings

import (
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/song"
)

type hardware interface {
	applyDefaults(*UserSettings)
	newOutput(*UserSettings, int) render.AudioOutput
	newFilter(song.Data, *UserSettings) render.PCMFilter
}

func (platform Platform) hardware() hardware {
	switch platform {
	case PlatformA500, PlatformA1200:
		return amigaHardware{platform}
	case PlatformGUS, PlatformGUSMax, PlatformGUSPnP:
		return gusHardware{platform}
	default:
		return platform
	}
}

func (Platform) newFilter(data song.Data, user *UserSettings) render.PCMFilter {
	if enabled, set := user.SoundBlasterFilterOverride.Get(); set {
		if source, ok := data.(interface{ SupportsSoundBlasterFilter() bool }); ok && enabled && source.SupportsSoundBlasterFilter() {
			return new(render.SoundBlasterFilter)
		}
	} else if source, ok := data.(interface{ UsesSoundBlasterFilter() bool }); ok && user.SoundBlasterFilter && source.UsesSoundBlasterFilter() {
		return new(render.SoundBlasterFilter)
	}

	return nil
}
