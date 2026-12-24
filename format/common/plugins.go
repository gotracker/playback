package common

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	itblock "github.com/gotracker/goaudiofile/music/tracked/it/block"
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/plugin"
)

func PluginSlot(id itblock.BlockIdent) (int, bool) {
	if reader, ok := any(id).(interface{ PluginSlot() (int, bool) }); ok {
		return reader.PluginSlot()
	}

	if id[0] != 'F' || id[1] != 'X' || id[2] < '0' || id[2] > '9' || id[3] < '0' || id[3] > '9' {
		return 0, false
	}

	return int(id[2]-'0')*10 + int(id[3]-'0'), true
}

func PluginInfo(slot *itblock.FX, version uint32) filter.Info {
	info, err := DecodeFilter(slot, version)
	if err != nil {
		info.Name = "unavailable"
	}

	info.Slot = filter.SlotMix{Flags: slot.RoutingFlags, Mode: slot.MixMode, Gain: uint8(slot.GainFactor), Output: slot.OutputRouting}
	info.Saved = &filter.SavedPlugin{
		PluginID: filter.PluginID{Type: slot.PluginType, Unique: slot.UniqueID},
		Shell:    binary.LittleEndian.Uint32(slot.Reserved10[:4]),
		Version:  version,
		Name:     slot.UserPluginName,
		Library:  slot.LibraryName,
		Program:  -1,
		Data:     bytes.Clone(slot.Data),
	}

	if name := plugin.BuiltinName(info.Saved); name != "" {
		info.Name = name
	}

	return info
}

func DecodeFilter(slot *itblock.FX, version uint32) (filter.Info, error) {
	if slot.PluginType != itblock.PluginTypeDMO || binary.LittleEndian.Uint32(slot.UniqueID[:]) != 0xef3e932c {
		return filter.Info{}, fmt.Errorf("unsupported effect %x:%x",
			slot.PluginType,
			slot.UniqueID)
	}

	var echo filter.EchoFilterFactory
	if len(slot.Data) != binary.Size(echo) || binary.LittleEndian.Uint32(slot.Data) != 0 {
		return filter.Info{}, errors.New("invalid DMO Echo state")
	}

	if err := binary.Read(bytes.NewReader(slot.Data), binary.LittleEndian, &echo); err != nil {
		return filter.Info{}, err
	}

	if version >= 0x01270000 && version < 0x01300600 {
		echo.LeftDelay = min(max((echo.LeftDelay*2000-1)/1999, 0), 1)
		echo.RightDelay = min(max((echo.RightDelay*2000-1)/1999, 0), 1)
	}

	return filter.Info{Name: "echo", Params: echo.EchoFilterSettings}, nil
}

func SlotMixState(data []byte, saved *filter.SavedPlugin) float32 {
	var dry float32
	if len(data) < 4 || uint64(binary.LittleEndian.Uint32(data)) > uint64(len(data)-4) {
		return 0
	}

	data = data[4 : 4+int(binary.LittleEndian.Uint32(data))]
	for len(data) >= 8 {
		switch string(data[:4]) {
		case "DWRT":
			value := math.Float32frombits(binary.LittleEndian.Uint32(data[4:]))
			if value > 0 {
				dry = min(value, 1)
			}

			data = data[8:]

		case "PROG":
			if saved != nil {
				saved.Program = int32(binary.LittleEndian.Uint32(data[4:]))
			}

			data = data[8:]

		default:
			size := binary.LittleEndian.Uint32(data[4:])
			if uint64(size) > uint64(len(data)-8) {
				return 0
			}

			data = data[8+int(size):]
		}
	}

	return dry
}
