package load

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/system"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	ssHeaderSize = 600
	ssChannels   = 14
	ssRows       = 64
	ssPattern    = ssChannels * ssRows
	ssTempo      = 125
	ssMiddleC    = 36
	ssMaxSpeed   = 15
	ssSlotSize   = 30
	ssOrders     = 472
)

func SoundSmithFormat(prefix []byte) string {
	if len(prefix) >= 6 {
		switch string(prefix[:6]) {
		case "SONGOK":
			return "ss"
		case "IAN9OK", "IAN92a":
			return "mtp"
		}
	}

	return ""
}

func SoundSmith(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [ssHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	format := SoundSmithFormat(header[:])
	stride := int(binary.LittleEndian.Uint16(header[6:]))
	speed := int(binary.LittleEndian.Uint16(header[8:]))
	length := int(header[ssOrders-2])
	if format == "" || stride < ssPattern || stride%ssPattern != 0 && stride != 0x8000 || speed > ssMaxSpeed || length == 0 || length > 128 {
		return nil, errInvalidModule
	}

	orders := header[ssOrders : ssOrders+length]
	ordered := make([]bool, stride/ssPattern)
	for _, number := range orders {
		if int(number) >= len(ordered) {
			return nil, errInvalidModule
		}

		ordered[number] = true
	}

	planes := make([]byte, 3*stride)
	if _, err := io.ReadFull(reader, planes); err != nil {
		return nil, err
	}

	var footer [2*ssChannels + 2]byte
	if _, err := io.ReadFull(reader, footer[:]); err != nil && err != io.EOF {
		return nil, err
	}

	var names [ssSlots]string
	var volumes [ssSlots]byte
	for slot := range names {
		record := header[20+slot*ssSlotSize:]
		names[slot] = strings.TrimRight(string(record[1:1+min(record[0], 21)]), " \x00")
		volumes[slot] = byte(int(record[24])/4 + 1)
	}

	var used [ssSlots]bool
	patterns := make([]song.Pattern, stride/ssPattern)
	for number := range patterns {
		pattern := importedPattern(ssRows, ssChannels)
		for row, target := range pattern {
			cells := target.(layout.Row)
			for lane := range cells {
				pos := number*ssPattern + row*ssChannels + lane
				event := planes[stride+pos]
				if slot := event >> 4; slot != 0 && ordered[number] {
					used[slot-1] = true
				}

				soundSmithCell(cells, lane, planes[pos], event, planes[2*stride+pos])
			}
		}

		patterns[number] = pattern
	}

	waves, err := soundSmithResources(feature.Resources(features), names, used)
	if err != nil {
		return nil, fmt.Errorf("%s samples: %w", format, err)
	}

	samples := make([]s3mfile.SCRSFull, ssSlots)
	for slot, wave := range waves {
		info := &s3mfile.SCRSDigiplayerHeader{Volume: s3mfile.Volume(volumes[slot])}
		copy(info.SampleName[:], names[slot])
		info.C2Spd.Lo = uint16(s3mfile.DefaultC2Spd)
		info.Length.Lo = uint16(len(wave.pcm))
		if wave.loop {
			info.Flags = s3mfile.SCRSFlagsLooped
			info.LoopBegin.Lo, info.LoopEnd = uint16(wave.start), info.Length
		}

		samples[slot].Head.Type = s3mfile.SCRSTypeDigiplayer
		samples[slot].Ancillary, samples[slot].Sample = info, wave.pcm
	}

	data, err := importedSong(orders, speed, ssTempo, ssChannels, 0, samples, false, features)
	if err != nil {
		return nil, err
	}

	data.Patterns = patterns
	data.ChannelSettings[0].Memory.Shared.ModCompatibility = true
	if binary.LittleEndian.Uint16(footer[2*ssChannels:]) != 0 {
		first := binary.LittleEndian.Uint16(footer[:])
		stereo := false
		for lane := range ssChannels {
			if binary.LittleEndian.Uint16(footer[2*lane:]) != first {
				stereo = true
				break
			}
		}

		if stereo {
			for lane := range data.ChannelSettings {
				pan := byte(64)
				if binary.LittleEndian.Uint16(footer[2*lane:]) != 0 {
					pan = 192
				}

				data.ChannelSettings[lane].InitialPanning = panning.FromMOD(pan)
			}
		}
	}

	return data, nil
}

func soundSmithCell(row layout.Row, lane int, note, event, param byte) {
	instrument := event >> 4
	pitch := s3mfile.Note(s3mfile.EmptyNote)
	switch {
	case note >= 1 && note <= 96:
		key := system.C4Note - ssMiddleC + int(note)
		pitch = s3mfile.Note((key/12)<<4 | key%12)
	case note == 128:
		pitch = s3mfile.StopNote
	case note == 129:
		setCommand(row, lane, 'C', 0)
	}

	if instrument != 0 || pitch != s3mfile.EmptyNote {
		setNote(row, lane, pitch, instrument)
	}

	level := byte((int(param) + 3) / 4)
	switch event & 15 {
	case 0:
		if param != 0 {
			setCommand(row, lane, 'J', param)
		}
	case 3:
		setVolume(row, lane, level)
	case 5, 6:
		direction := byte(0xa0)
		if event&15 == 6 {
			direction = 0xb0
		}

		setCommand(row, lane, '@'+channel.MODFineSlideCommand, direction|min(level, 15))
	case 15:
		setCommand(row, lane, 'A', min(param, ssMaxSpeed))
	}
}

func soundSmithResources(resolver feature.ResourceResolver, names [ssSlots]string, used [ssSlots]bool) ([ssSlots]ssWave, error) {
	var waves [ssSlots]ssWave
	var candidates []string
	if module := resolver.ModuleName; module != "" {
		base := module[strings.LastIndexAny(module, `/\`)+1:]
		stem := strings.TrimSuffix(base, path.Ext(base))
		for _, ext := range []string{".D", ".d", ".W", ".w", ".DOC", ".doc", ".WB", ".wb"} {
			candidates = append(candidates, base+ext)
			if base != stem {
				candidates = append(candidates, stem+ext)
			}
		}
	}

	candidates = append(candidates, "DOC.DATA", "DOC.Data")
	var bankErr error
	found := false
	for _, name := range candidates {
		raw, err := resolver.Read(name, ssBankLimit)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}

		if err != nil {
			return waves, err
		}

		bank, err := soundSmithDOC(raw)
		if err != nil {
			bankErr = fmt.Errorf("%q: %w", name, err)
			continue
		}

		copy(waves[:], bank)
		found, bankErr = true, nil
		break
	}

	haveBank := found
	for slot, name := range names {
		if len(waves[slot].pcm) != 0 || haveBank && !used[slot] {
			continue
		}

		if name != "" {
			raw, err := resolver.Read(name, ssBankLimit)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return waves, fmt.Errorf("instrument %d (%q): %w", slot+1, name, err)
			}

			if err == nil {
				waves[slot], err = soundSmithASIF(raw)
				if err != nil {
					return waves, fmt.Errorf("instrument %d (%q): %w", slot+1, name, err)
				}
			}
		}

		if len(waves[slot].pcm) != 0 {
			found = true
		} else if used[slot] {
			if bankErr != nil {
				return waves, bankErr
			}

			return waves, fmt.Errorf("DOC RAM instrument %d (%q): %w", slot+1, name, fs.ErrNotExist)
		}
	}

	if !found {
		if bankErr != nil {
			return waves, bankErr
		}

		return waves, fmt.Errorf("DOC.DATA: %w", fs.ErrNotExist)
	}

	return waves, nil
}
