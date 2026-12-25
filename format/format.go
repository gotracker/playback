package format

import (
	"errors"
	"io"
	"os"
	"strings"

	"github.com/gotracker/playback/format/it"
	itLoad "github.com/gotracker/playback/format/it/load"
	"github.com/gotracker/playback/format/mod"
	"github.com/gotracker/playback/format/s3m"
	s3mLoad "github.com/gotracker/playback/format/s3m/load"
	"github.com/gotracker/playback/format/s3m/load/modconv"
	"github.com/gotracker/playback/format/xm"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/song"
)

// Format is an interface to a music file format loader
type Format interface {
	Load(filename string, features []feature.Feature) (song.Data, error)
	LoadFromReader(r io.Reader, features []feature.Feature) (song.Data, error)
	ConvertFeaturesToSettings(us *settings.UserSettings, features []feature.Feature) error
}

type formatEntry struct {
	suffixes   []string
	loader     Format
	recognizes func([]byte) bool
}

func signature(offset int, values ...string) func([]byte) bool {
	return func(header []byte) bool {
		for _, value := range values {
			end := offset + len(value)
			if end <= len(header) && string(header[offset:end]) == value {
				return true
			}
		}

		return false
	}
}

func imported(suffixes string, decode func(io.Reader, []feature.Feature) (song.Data, error), recognizes func([]byte) bool) formatEntry {
	return formatEntry{strings.Fields(suffixes), &importer{decode: decode}, recognizes}
}

var supportedFormats = []formatEntry{
	{[]string{"xm", "oxm"}, xm.XM, signature(0, "Extended Module: ")},
	{[]string{"mptm"}, it.MPTM, itLoad.MPTMHeader},
	{[]string{"it"}, it.IT, signature(0, "IMPM")},
	{[]string{"s3m"}, s3m.S3M, signature(44, "SCRM")},
	imported("667", s3mLoad.Composer667, signature(0, "gf")),
	imported("fmt", s3mLoad.FMTracker, signature(0, "FMTracker\x01\x01")),
	imported("mo3", readMO3, signature(0, "MO3")),
	imported("itp", itLoad.ITP, signature(0, "pti.")),
	imported("ss mtp", s3mLoad.SoundSmith, func(header []byte) bool { return s3mLoad.SoundSmithFormat(header) != "" }),
	imported("amf", s3mLoad.Asylum, signature(0, "ASYLUM Music Format V1.0\x00")),
	imported("dmf", s3mLoad.XTracker, signature(0, "DDMF")),
	imported("amf dmf", s3mLoad.DSMI, signature(0, "AMF", "DMF")),
	imported("ams", itLoad.AMS, signature(0, "Extreme")),
	imported("ams", itLoad.AMS2, signature(0, "AMShdr\x1a")),
	imported("dsm", s3mLoad.DSIK, func(header []byte) bool {
		return signature(0, "DSMF")(header) || signature(0, "RIFF")(header) && signature(8, "DSMF")(header)
	}),
	imported("dsm", s3mLoad.DynamicStudio, signature(0, "DSm\x1a ")),
	imported("psm", s3mLoad.MASI, signature(0, "PSM ")),
	imported("psm", s3mLoad.PSM16, signature(0, "PSM\xfe")),
	imported("am amff", itLoad.Galaxy, func(header []byte) bool {
		return signature(0, "RIFF")(header) && signature(8, "AM  ", "AMFF")(header)
	}),
	imported("j2b", itLoad.J2B, signature(0, "MUSE")),
	imported("st26 ice", s3mLoad.Ice, signature(1464, "MTN\x00", "IT10")),
	imported("sfx sfx2 mms", s3mLoad.SoundFX, func(header []byte) bool {
		return signature(60, "SONG")(header) || signature(124, "SO31")(header)
	}),
	imported("tcb mod", s3mLoad.TCB, signature(0, "AN COOL.", "AN COOL!")),
	imported("mod", s3mLoad.ChipTracker, signature(952, "KRIS")),
	imported("nru", s3mLoad.NoiseRunner, s3mLoad.LooksLikeNoiseRunner),
	imported("unic", s3mLoad.UNIC, s3mLoad.LooksLikeUNIC),
	imported("pt36", s3mLoad.PT36, func(header []byte) bool {
		return signature(0, "FORM")(header) && signature(8, "MODL")(header)
	}),
	imported("fc fc13 fc14 smod", s3mLoad.FutureComposer, signature(0, "SMOD", "FC14")),
	imported("gtk", itLoad.GTK, signature(0, "GTK")),
	imported("gt2", itLoad.GT2, signature(0, "GT2")),
	imported("stm", s3mLoad.STM, s3mLoad.LooksLikeSTM),
	imported("stx", s3mLoad.STX, s3mLoad.LooksLikeSTX),
	imported("med", itLoad.MED, signature(0, "MMD0", "MMD1", "MMD2", "MMD3")),
	imported("mtm", s3mLoad.MTM, signature(0, "MTM")),
	imported("mdl", itLoad.MDL, signature(0, "DMDL")),
	imported("dbm", itLoad.DBM, signature(0, "DBM0")),
	imported("far", s3mLoad.FAR, signature(0, "FAR\xfe")),
	imported("okt", s3mLoad.Oktalyzer, signature(0, "OKTASONG")),
	imported("ptm", s3mLoad.PTM, signature(44, "PTMF")),
	imported("ult", s3mLoad.ULT, signature(0, "MAS_UTrack_V00")),
	imported("mt2", itLoad.MT2, signature(0, "MT20")),
	imported("gdm", s3mLoad.GDM, signature(0, "GDM\xfe")),
	imported("imf", itLoad.IMF, signature(60, "IM10")),
	imported("digi", s3mLoad.DigiBooster, signature(0, "DIGI Booster module\x00")),
	imported("dtm", s3mLoad.DTM, signature(0, "D.T.")),
	imported("plm", itLoad.PLM, signature(0, "PLM\x1a")),
	imported("symmod", itLoad.SymMOD, signature(0, "SymM")),
	imported("mus", s3mLoad.KarlMorton, signature(0, "SONG")),
	imported("stp", s3mLoad.STP, signature(0, "STP3")),
	imported("dsym", s3mLoad.DSym, signature(0, "\x02\x01\x13\x13\x14\x12\x01\x0b")),
	imported("669", s3mLoad.Composer669, signature(0, "if", "JN")),
	imported("ftm", s3mLoad.FTM, signature(0, "FTMN")),
	imported("rtm", itLoad.RTM, signature(0, "RTMM ")),
	imported("cba", s3mLoad.CBA, signature(0, "CBA\xf9")),
	imported("etx", s3mLoad.EasyTrax, signature(0, "EASYTRAX 1.0\x01\x00")),
	imported("xmf", s3mLoad.XMF, s3mLoad.LooksLikeXMF),
	imported("puma", s3mLoad.Puma, s3mLoad.LooksLikePuma),
	imported("gmc", s3mLoad.GMC, s3mLoad.LooksLikeGMC),
	imported("ims", s3mLoad.IMS, s3mLoad.LooksLikeIMS),
	{[]string{"mod", "fst"}, mod.MOD, recognizesMOD},
	{[]string{"nst"}, mod.NST, explicitOnly},
	{[]string{"wow"}, mod.WOW, explicitOnly},
	imported("c67", s3mLoad.C67, s3mLoad.LooksLikeC67),
	{[]string{"m15", "stk"}, mod.STK, nil},
}

func explicitOnly([]byte) bool { return false }

var errUnsupported = errors.New("unsupported format")

func recognizesMOD(header []byte) bool {
	if len(header) < 1084 {
		return false
	}

	return modconv.Channels(string(header[1080:1084])) != 0
}

func (entry formatEntry) matches(hint string) bool {
	if hint == "" {
		return true
	}

	for _, suffix := range entry.suffixes {
		if strings.EqualFold(suffix, strings.TrimPrefix(hint, ".")) {
			return true
		}
	}

	return false
}

// Load loads a file into a playback manager
func Load(filename string, features ...feature.Feature) (song.Data, Format, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, nil, err
	}

	defer file.Close()
	return LoadFromReader("", file, features...)
}

// LoadFromReader loads a song file on a reader into a playback manager
func LoadFromReader(format string, r io.ReadSeeker, features ...feature.Feature) (song.Data, Format, error) {
	pos, err := r.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, nil, err
	}

	const probeSize = 1468
	var header [probeSize]byte
	size, err := io.ReadFull(r, header[:])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		if _, seekErr := r.Seek(pos, io.SeekStart); seekErr != nil {
			return nil, nil, seekErr
		}

		return nil, nil, err
	}

	var recognized, fallback error
	for _, entry := range supportedFormats {
		if !entry.matches(format) {
			continue
		}

		match := entry.recognizes != nil && entry.recognizes(header[:size])
		if format == "" && entry.recognizes != nil && !match {
			continue
		}

		if _, err := r.Seek(pos, io.SeekStart); err != nil {
			return nil, nil, err
		}

		data, err := entry.loader.LoadFromReader(r, features)
		if err == nil {
			return data, entry.loader, nil
		}

		if format == "" && errors.Is(err, itLoad.ErrNotMPTM) {
			continue
		}

		if match && recognized == nil {
			recognized = err
		}

		if format != "" && fallback == nil {
			fallback = err
		}
	}

	if _, err := r.Seek(pos, io.SeekStart); err != nil {
		return nil, nil, err
	}

	if recognized != nil {
		return nil, nil, recognized
	}

	if fallback != nil {
		return nil, nil, fallback
	}

	return nil, nil, errUnsupported
}
