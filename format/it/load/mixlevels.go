package load

import (
	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/common"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/song"
)

const (
	mixOriginal uint32 = iota
	mixRC1
	mixRC2
	mixRC3
	mixCompatible
	mixCompatibleFT2
)

func modPlugMix(head *itfile.ModuleHeader) bool {
	writer, compat := head.TrackerVersion, head.TrackerCompatVersion
	if writer&0xf000 == 0x5000 {
		return string(head.Reserved3C[:]) == "OMPT"
	}

	if writer == 0x0888 || compat == 0x0888 {
		return true
	}

	if head.Reserved3C != [4]byte{} {
		return false
	}

	return writer == 0x0217 && compat == 0x0200 ||
		writer == 0x0214 && compat == 0x0202 ||
		writer == 0x0300 && compat == 0x0300 && head.OrderCount == 256 && head.PanningSeparation == 128 && head.PitchWheelDepth == 0
}

func itMixLevels(head *itfile.ModuleHeader, props common.OpenMPTProperties, channels int, headerVolume itVolume.FineVolume) (panning.MixProfile, *song.SampleMix) {
	level, stored := props.MixLevels.Get()
	if !stored {
		level = mixCompatible
		if modPlugMix(head) {
			level = mixOriginal
		}
	} else if level > mixCompatibleFT2 {
		level = mixOriginal
	}

	preamp, stored := props.SamplePreAmp.Get()
	if !stored {
		preamp = uint32(headerVolume)
	}

	const maxPreAmp = 2000
	preamp = min(preamp, maxPreAmp)

	switch level {
	case mixOriginal, mixRC1, mixRC2:
		const globalPreAmp, outputScale = 128, 512
		attenuation := [...]uint32{
			96, 96, 96, 112, 128, 136, 144, 152,
			160, 164, 168, 172, 176, 180, 184, 188,
		}
		master := globalPreAmp * preamp / 64
		master = (master << 7) / attenuation[min(max(channels, 1), 31)/2]

		return panning.Original, &song.SampleMix{
			PreAmp:                volume.Volume(master) / outputScale,
			GlobalVolumeOnSamples: level != mixRC2,
			LegacyGlobalRamp:      level == mixRC2,
		}
	case mixRC3:
		return panning.SoftBalance, &song.SampleMix{PreAmp: volume.Volume(preamp) / 64}
	case mixCompatibleFT2:
		return panning.CompatibleFT2, &song.SampleMix{PreAmp: volume.Volume(preamp) / 128}
	default:
		return panning.Compatible, &song.SampleMix{PreAmp: volume.Volume(preamp) / 128}
	}
}
