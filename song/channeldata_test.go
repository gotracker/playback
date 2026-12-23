package song

import (
	"testing"

	"github.com/gotracker/playback/mixing/volume"
)

type testVol int

func (testVol) IsInvalid() bool               { return false }
func (testVol) IsUseInstrumentVol() bool      { return false }
func (level testVol) ToVolume() volume.Volume { return volume.Volume(level) }

type testVolumeCell struct {
	ChannelDataIntf
	present bool
	level   testVol
}

func (cell testVolumeCell) HasVolume() bool    { return cell.present }
func (cell testVolumeCell) GetVolume() testVol { return cell.level }

func TestExplicitChannelVolume(t *testing.T) {
	for _, cell := range []testVolumeCell{{}, {present: true}, {present: true, level: 32}} {
		level, present := ExplicitChannelVolume(cell)
		legacy, ok := ExplicitVolume[testVol](cell)
		if level != cell.level || present != cell.present || legacy != level || ok != present {
			t.Fatalf("volume %d present %t: typed (%d, %t), erased (%d, %t)",
				cell.level,
				cell.present,
				level,
				present,
				legacy,
				ok)
		}
	}

	cell := struct{ ChannelDataIntf }{testVolumeCell{present: true, level: 32}}
	if _, ok := ExplicitVolume[testVol](cell); ok {
		t.Fatal("accepted a cell without a native volume getter")
	}
}
