package load

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/period"
)

func loadDBMEcho(data *layout.Song[period.Hertz], chunk []byte) error {
	shared := data.ChannelSettings[0].Memory.Shared
	shared.Macros = &filter.MacroTable{}
	if chunk == nil {
		return nil
	}

	if len(chunk) < 2 {
		return io.ErrUnexpectedEOF
	}

	count := int(binary.BigEndian.Uint16(chunk))
	if count > len(chunk)-2 {
		return io.ErrUnexpectedEOF
	}

	mask, settings := chunk[2:2+count], chunk[2+count:]
	controls := []byte{'E', 'c', 'h', 'o', 80, 150, 80, 255}
	if len(settings) != 0 {
		if len(settings) < 8 {
			return io.ErrUnexpectedEOF
		}

		for number := range 4 {
			controls[4+number] = settings[2*number+1]
		}
	}

	for lane, disabled := range mask[:min(count, data.GetNumChannels())] {
		if disabled == 0 {
			if data.ChannelPlugins == nil {
				data.ChannelPlugins = make([]uint32, data.GetNumChannels())
			}

			data.ChannelPlugins[lane] = 1
		}
	}

	if data.ChannelPlugins == nil {
		return nil
	}

	const autoSuspend = 0x10
	const name = "DigiBooster Pro Echo"
	saved := &filter.SavedPlugin{Data: controls, Program: -1}
	copy(saved.Type[:], dbmMagic)
	copy(saved.Unique[:], "Echo")
	copy(saved.Library[:], name)
	copy(saved.Name[:], "Echo")
	data.FilterPlugins[0] = filter.Info{Name: name, Slot: filter.SlotMix{Flags: autoSuspend, Gain: 10}, Saved: saved}
	for number := range shared.Macros.Fixed {
		text := fmt.Sprintf("F0F0%02X%02X",
			128+number/32,
			(number%32)*127/32)
		copy(shared.Macros.Fixed[number][:], text)
	}

	return nil
}
