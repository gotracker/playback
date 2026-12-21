package filter

import "github.com/gotracker/playback/index"

type MacroTable struct {
	Parameterized [16][32]byte
	Fixed         [128][32]byte
}

func (table *MacroTable) Apply(player any, ch index.Channel, active, param byte, extended bool) error {
	target, ok := player.(interface {
		SetChannelITFilter(index.Channel, uint8, uint8, bool) error
	})
	if !ok {
		return nil
	}

	if table == nil {
		switch {
		case param < 0x80 && active == 0:
			return target.SetChannelITFilter(ch, 0x80|param, 0, extended)
		case param >= 0x80 && param < 0x90:
			return target.SetChannelITFilter(ch, 0, 0x80|(param-0x80)*8, extended)
		}

		return nil
	}

	macro := &table.Parameterized[active&15]
	if param >= 0x80 {
		macro = &table.Fixed[param-0x80]
	}

	var message uint32
	var digits int
	for _, token := range macro {
		switch {
		case token == 0:
			return nil
		case token == ' ' || token == '\t':
			continue
		case token == 'z' || token == 'Z':
			message = message<<8 | uint32(param)
			digits += 2
		case token >= '0' && token <= '9':
			message = message<<4 | uint32(token-'0')
			digits++
		case token >= 'A' && token <= 'F':
			message = message<<4 | uint32(token-'A'+10)
			digits++
		default:
			digits = 0
			continue
		}

		if digits < 8 || digits%2 != 0 || message>>16 != 0xf0f0 || uint8(message) > 127 {
			continue
		}

		var cutoff, resonance uint8
		switch uint8(message >> 8) {
		case 0:
			cutoff = 0x80 | uint8(message)
		case 1:
			resonance = 0x80 | uint8(message)
		case 2:
			if mode, ok := target.(interface {
				SetChannelITFilterMode(index.Channel, bool, bool) error
			}); ok && uint8(message) < 0x20 {
				if err := mode.SetChannelITFilterMode(ch, message&0x10 != 0, extended); err != nil {
					return err
				}
			}

			continue
		default:
			continue
		}

		if err := target.SetChannelITFilter(ch, cutoff, resonance, extended); err != nil {
			return err
		}
	}

	return nil
}
