package load

import (
	"sort"

	modfile "github.com/gotracker/goaudiofile/music/tracked/mod"
	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
)

const (
	sfxFirstNote = 12
	sfxEndNote   = sfxFirstNote + 7*12
)

type sfxSlide struct {
	key    int
	target int
	rate   byte
}

func (slide *sfxSlide) decode(row layout.Row, lane int, cell modfile.Channel, headers []modfile.InstrumentHeader, periods []uint16, breakIsCut bool) error {
	if cell[0] == 0xff {
		*slide = sfxSlide{}
		switch cell[1] {
		case 0xfe:
			setVolume(row, lane, 0)
		case 0xfd:
		case 0xfc:
			if breakIsCut {
				setVolume(row, lane, 0)
			} else {
				asylumEffect(row, lane, 0x0d, 0)
			}
		default:
			return errInvalidModule
		}

		return nil
	}

	slot := cell.Instrument()
	if int(slot) > len(headers) {
		return errInvalidModule
	}

	if raw := uint16(cell.Period()); raw != 0 && raw != 0xfff {
		key := sfxFirstNote + sort.Search(len(periods)-sfxFirstNote, func(offset int) bool {
			return periods[sfxFirstNote+offset] <= raw
		})
		if key == len(periods) || key > sfxFirstNote && periods[key-1]-raw < raw-periods[key] {
			key--
		}

		*slide = sfxSlide{key: key}
		setNote(row, lane, amfPitch(key), slot)
		row[lane].MODPeriod = raw
	} else if slot != 0 {
		setNote(row, lane, s3mfile.EmptyNote, slot)
	}

	effect, param := cell.Effect(), cell[3]
	switch effect {
	case 1:
		asylumEffect(row, lane, 0, param)
		return nil
	case 2:
		if param >= 16 {
			asylumEffect(row, lane, 2, param>>4)
			return nil
		}

		if param != 0 {
			asylumEffect(row, lane, 1, param)
			return nil
		}
	case 3, 4:
		if slide.rate == 0 {
			asylumEffect(row, lane, 0x0e, effect-3)
		}
	case 5, 6:
		if slot != 0 {
			base := int(headers[slot-1].Volume)
			level := min(63, base+int(param))
			if effect == 6 {
				level = max(0, base-int(param))
			}

			setVolume(row, lane, byte(level))
		}
	case 7, 8:
		steps := int(param >> 4)
		command := byte(1)
		if effect == 7 {
			steps, command = -steps, 2
		}

		target := slide.key + steps
		slide.rate, slide.target = 0, 0
		if slide.key == 0 || steps == 0 || target < sfxFirstNote || target >= len(periods) || param&15 == 0 {
			return nil
		}

		slide.rate, slide.target = param&15, target
		distance := periods[min(slide.key, target)] - periods[max(slide.key, target)]
		if rate := min(int(slide.rate), int(distance)/(sfxSpeed-1)); rate != 0 {
			asylumEffect(row, lane, command, byte(rate))
		}

		return nil
	}

	if slide.rate != 0 {
		var rate byte
		if slide.target != 0 {
			slide.key, slide.target = slide.target, 0
			setNote(row, lane, amfPitch(slide.key), slot)
			row[lane].MODPeriod, rate = periods[slide.key], slide.rate
		}

		asylumEffect(row, lane, 3, rate)
	}

	return nil
}
