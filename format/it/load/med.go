package load

import (
	"errors"
	"io"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/common"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

func MED(reader io.Reader, features []feature.Feature) (song.Data, error) {
	bank, selected, err := readMED(reader, features)
	if err != nil {
		return nil, err
	}

	orders, err := selected.orders()
	if err != nil {
		return nil, err
	}

	patterns, channels, err := selected.patterns(&orders)
	if err != nil {
		return nil, err
	}

	bpm, timing := medInitialTempo(selected.settings)
	if bpm == 0 {
		return nil, errors.New("MED: invalid initial tempo")
	}

	file := itfile.File{OrderList: orders.list}
	file.Head.OrderCount = uint16(len(orders.list))
	file.Head.Flags = itfile.IMPMFlagStereo | itfile.IMPMFlagUseInstruments | itfile.IMPMFlagOldEffects | itfile.IMPMFlagEFGLinking
	file.Head.TrackerVersion = 0x0214
	file.Head.InitialSpeed = max(1, min(selected.settings[265], 32))
	file.Head.InitialTempo = byte(min(bpm, 255))
	file.Head.GlobalVolume = 128
	if master := selected.settings[282]; master != 0 {
		file.Head.GlobalVolume = itfile.FineVolume(min(master, 64) * 2)
	}

	props := common.OpenMPTProperties{Channels: uint16(channels), DefaultBPM: bpm, Timing: timing}
	if err := selected.channels(&file.Head, &props, channels); err != nil {
		return nil, err
	}

	if err := bank.instruments(&file, features); err != nil {
		return nil, err
	}

	linear := common.ResolveLinearSlides(false, features)
	loaded, err := convertItFileToTypedSong[period.Hertz](&file, features, linear, nil, itExtensions{properties: props})
	if err != nil {
		return nil, err
	}

	loaded.Name, loaded.Patterns = selected.name, patterns
	for lane := range loaded.ChannelSettings {
		loaded.ChannelSettings[lane].Memory.OffsetWithoutInstrument = true
	}

	if len(bank.synths) != 0 {
		settings := *loaded.MS
		settings.VoiceFactory = &medVoiceFactory{synths: bank.synths}
		loaded.MS = &settings
	}

	return loaded, nil
}

func (module *medSong) channels(head *itfile.ModuleHeader, props *common.OpenMPTProperties, channels int) error {
	const defaultPreamp = 32
	preamp := defaultPreamp
	volumes := module.settings[266:282]
	var pans []byte
	if module.version >= 2 {
		tracks := medWord(module.settings[16:])
		volumes = nil
		if offset := medOffset(module.settings[12:]); offset != 0 {
			volumes = medRange(module.data, offset, tracks)
			if volumes == nil {
				return errors.New("MED: invalid track volumes")
			}
		}

		if adjust := medWord(module.settings[28:]); adjust != 0 {
			preamp = (preamp*min(adjust, 800) + 50) / 100
		}

		const freePanFlag = 2
		freePan := module.settings[264]&medMixer != 0 && medOffset(module.settings[24:])&freePanFlag != 0
		if freePan {
			preamp /= 2
		}

		if offset := medOffset(module.settings[20:]); offset != 0 && (freePan || module.version == 3) {
			pans = medRange(module.data, offset, tracks)
			if pans == nil {
				return errors.New("MED: invalid track panning")
			}
		}
	}

	head.MixingVolume = itfile.FineVolume(min(preamp, 128))
	props.SamplePreAmp.Set(uint32(preamp))
	for lane := range channels {
		head.ChannelVol[lane] = 64
		if lane < len(volumes) {
			head.ChannelVol[lane] = itfile.Volume(min(volumes[lane], 64))
		}

		if lane < len(pans) {
			pan := min(max(int(int8(pans[lane])), -16), 16)
			head.ChannelPan[lane] = itfile.PanValue((pan + 16) * 2)
		} else if lane%4 == 1 || lane%4 == 2 {
			head.ChannelPan[lane] = 64
		}
	}

	return nil
}
