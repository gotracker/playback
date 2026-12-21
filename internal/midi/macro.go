package midi

import (
	"bytes"
	"strings"
)

func Expand(macro []byte, param byte, variable func(byte) byte) []byte {
	data := make([]byte, 0, len(macro)+1)
	partial := false
	for _, token := range macro {
		if token == 0 {
			break
		}

		var value byte
		nibble := true
		switch {
		case token >= '0' && token <= '9':
			value = token - '0'
		case token >= 'A' && token <= 'F':
			value = token - 'A' + 10
		case token == 'z' || token == 'Z':
			value, nibble = param, false
		case token == 's':
			partial = false
			start := bytes.LastIndexByte(data, 0xf0)
			if start < 0 || len(data)-start < 5 {
				continue
			}

			first := start + 5
			if data[start+3] == 0 {
				first++
			}

			if first > len(data) {
				continue
			}

			for _, part := range data[first:] {
				value -= part
			}

			value, nibble = value&127, false
		case strings.IndexByte("cnvuxyabohmp", token) >= 0:
			nibble = token == 'c'
			if variable != nil {
				value = variable(token)
			}

		default:
			continue
		}

		if nibble && partial {
			data[len(data)-1] = data[len(data)-1]<<4 | value
			partial = false
		} else {
			data = append(data, value)
			partial = nibble
		}
	}

	return data
}

func Internal(data []byte) bool {
	return len(data) >= 2 && data[0] == 0xf0 && (data[1] == 0xf0 || data[1] == 0xf1)
}

func Messages(data []byte, send func([]byte) error) error {
	var running byte

nextMessage:
	for len(data) > 0 {
		status := data[0]
		if Internal(data) {
			if len(data) < 4 {
				break
			}

			if err := send(data[:4:4]); err != nil {
				return err
			}

			data = data[4:]
			continue
		}

		if status >= 0xf0 && status < 0xf8 {
			running = 0
		}

		if status == 0xf0 {
			length, err := sendSysEx(data, send)
			if err != nil {
				return err
			}

			data = data[length:]
			continue
		}

		if status < 0x80 {
			if running == 0 {
				data = data[1:]
				continue
			}

			status = running
		} else {
			data = data[1:]
			if status < 0xf0 {
				running = status
			}
		}

		length := 2
		switch {
		case status&0xe0 == 0xc0, status == 0xf1, status == 0xf3:
			length = 1
		case status >= 0xf4:
			length = 0
		}

		message := [3]byte{status}
		for index := 1; index <= length; {
			if len(data) == 0 {
				return nil
			}

			if data[0] >= 0xf8 {
				if err := send(data[:1:1]); err != nil {
					return err
				}
			} else if data[0] >= 0x80 {
				continue nextMessage
			} else {
				message[index] = data[0]
				index++
			}

			data = data[1:]
		}

		if err := send(message[:length+1]); err != nil {
			return err
		}
	}

	return nil
}

func sendSysEx(data []byte, send func([]byte) error) (int, error) {
	var payload []byte
	length := 1
	for length < len(data) {
		value := data[length]
		if value >= 0x80 && value < 0xf8 {
			break
		}

		if value >= 0xf8 {
			if err := send(data[length : length+1 : length+1]); err != nil {
				return 0, err
			}

			if payload == nil {
				payload = bytes.Clone(data[:length])
			}
		} else if payload != nil {
			payload = append(payload, value)
		}

		length++
	}

	if length < len(data) && data[length] == 0xf7 {
		length++
		if payload == nil {
			return length, send(data[:length:length])
		}
	}

	if payload == nil {
		payload = data[:length:length]
	}

	return length, send(append(payload, 0xf7))
}
