package filter

import (
	"bytes"

	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/internal/midi"
)

type MacroTable struct {
	Parameterized [16][32]byte
	Fixed         [128][32]byte
}

func (table *MacroTable) ApplyTick(player any, ch index.Channel, active, param byte, extended, smooth bool, last *byte) error {
	if param < 128 {
		usesValue := active == 0
		if table != nil {
			macro, _, _ := bytes.Cut(table.Parameterized[active&15][:], []byte{0})
			usesValue = bytes.ContainsAny(macro, "zZ")
		}

		if usesValue {
			if clock, ok := player.(interface{ TicksLeftOnRow() int }); ok && smooth && *last != 0 {
				if left := clock.TicksLeftOnRow(); left > 1 {
					previous := int(*last - 1)
					param = byte((previous*(left-1) + int(param)) / left)
				}
			}

			*last = param + 1
		}
	}

	return table.Apply(player, ch, active, param, extended)
}

func (table *MacroTable) Apply(player any, ch index.Channel, active, param byte, extended bool) error {
	if table == nil {
		switch {
		case param < 0x80 && active == 0:
			return internalMacro(player, ch, 0xf0, 0, param, extended)
		case param >= 0x80 && param < 0x90:
			return internalMacro(player, ch, 0xf0, 1, (param-0x80)*8, extended)
		}

		return nil
	}

	macro := &table.Parameterized[active&15]
	if param >= 0x80 {
		macro = &table.Fixed[param-0x80]
	}

	values, _ := player.(interface {
		MIDIMacroValue(index.Channel, byte) byte
	})
	target, _ := player.(interface {
		SendChannelMIDI(index.Channel, []byte) error
	})
	data := midi.Expand(macro[:], param, func(token byte) byte {
		if token == 'h' {
			return byte(ch) & 127
		}

		if values != nil {
			return values.MIDIMacroValue(ch, token)
		}

		return 0
	})
	return midi.Messages(data, func(message []byte) error {
		if midi.Internal(message) {
			return internalMacro(player, ch, message[1], message[2], message[3], extended)
		}

		if target != nil {
			return target.SendChannelMIDI(ch, message)
		}

		return nil
	})
}

func internalMacro(player any, ch index.Channel, device, code, value byte, extended bool) error {
	if value >= 128 {
		return nil
	}

	if device == 0xf1 || code >= 128 {
		if target, ok := player.(interface {
			SetChannelPluginParameter(index.Channel, int, float32) error
		}); ok {
			parameter := int(code & 127)
			if device == 0xf1 {
				parameter = 128 + int(code)
			}

			return target.SetChannelPluginParameter(ch, parameter, float32(value)/127)
		}

		return nil
	}

	if code == 3 {
		if target, ok := player.(interface {
			SetChannelPluginDryRatio(index.Channel, float32)
		}); ok {
			target.SetChannelPluginDryRatio(ch, float32(127-value)/127)
		}

		return nil
	}

	target, ok := player.(interface {
		SetChannelITFilter(index.Channel, uint8, uint8, bool) error
	})
	if !ok {
		return nil
	}

	switch code {
	case 0:
		return target.SetChannelITFilter(ch, 0x80|value, 0, extended)
	case 1:
		return target.SetChannelITFilter(ch, 0, 0x80|value, extended)
	case 2:
		if mode, ok := player.(interface {
			SetChannelITFilterMode(index.Channel, bool, bool) error
		}); ok && value < 0x20 {
			return mode.SetChannelITFilterMode(ch, value&0x10 != 0, extended)
		}
	}

	return nil
}
