package machine

import (
	"errors"
	"testing"

	itPan "github.com/gotracker/playback/format/it/panning"
	itVol "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/types"
)

type rejectingVoice struct {
	voice.RenderVoice[stubPeriod, itVol.FineVolume, itVol.FineVolume, itVol.Volume, itPan.Panning]
	voice.AmpModulator[itVol.FineVolume, itVol.FineVolume, itVol.Volume]
	voice.FreqModulator[stubPeriod]
	voice.PanModulator[itPan.Panning]
	voice.PitchEnvelope[stubPeriod]
	failure error
}

func (rejectingVoice) GetPeriod() stubPeriod                      { return stubPeriod{} }
func (rejectingVoice) GetPeriodDelta() period.Delta               { return 0 }
func (rejectingVoice) GetVolume() itVol.Volume                    { return 1 }
func (rejectingVoice) GetMixingVolume() itVol.FineVolume          { return 1 }
func (rejectingVoice) GetVolumeDelta() types.VolumeDelta          { return 0 }
func (rejectingVoice) GetPan() itPan.Panning                      { return 1 }
func (rejectingVoice) GetPanDelta() types.PanDelta                { return 0 }
func (rejectingVoice) IsPitchEnvelopeEnabled() bool               { return false }
func (rejectingVoice) GetPitchEnvelopePosition() int              { return 0 }
func (src rejectingVoice) SetPeriod(stubPeriod) error             { return src.failure }
func (src rejectingVoice) SetPeriodDelta(period.Delta) error      { return src.failure }
func (src rejectingVoice) SetVolume(itVol.Volume) error           { return src.failure }
func (src rejectingVoice) SetMixingVolume(itVol.FineVolume) error { return src.failure }
func (src rejectingVoice) SetVolumeDelta(types.VolumeDelta) error { return src.failure }
func (src rejectingVoice) SetPan(itPan.Panning) error             { return src.failure }
func (src rejectingVoice) SetPanDelta(types.PanDelta) error       { return src.failure }
func (src rejectingVoice) EnablePitchEnvelope(bool) error         { return src.failure }
func (src rejectingVoice) SetPitchEnvelopePosition(int) error     { return src.failure }

func TestChannelSetterErrors(t *testing.T) {
	failure := errors.New("voice rejected update")
	var engine machine[stubPeriod, itVol.FineVolume, itVol.FineVolume, itVol.Volume, itPan.Panning]
	engine.channels = []channel[stubPeriod, itVol.FineVolume, itVol.FineVolume, itVol.Volume, itPan.Panning]{{cv: rejectingVoice{failure: failure}}}
	for name, err := range map[string]error{
		"mixing volume":     engine.SetChannelMixingVolume(0, 2),
		"period":            engine.SetChannelPeriod(0, stubPeriod{}),
		"period delta":      engine.SetChannelPeriodDelta(0, 1),
		"volume delta":      engine.SetChannelVolumeDelta(0, 1),
		"pan delta":         engine.SetChannelPanningDelta(0, 1),
		"volume slide":      engine.SlideChannelVolume(0, 1, 1),
		"mixing slide":      engine.SlideChannelMixingVolume(0, 1, 1),
		"pan slide":         engine.SlideChannelPan(0, 1, 1),
		"envelope enable":   engine.SetChannelPitchEnvelopeEnable(0, true),
		"envelope position": engine.SetChannelEnvelopePositions(0, 1),
	} {
		if !errors.Is(err, failure) {
			t.Errorf("%s: got %v, want %v",
				name,
				err,
				failure)
		}
	}

	engine.gv = 64
	if err := engine.SlideGlobalVolume(2, 1); err != nil || engine.gv != itVol.MaxItFineVolume {
		t.Fatalf("global slide: %d, %v",
			engine.gv,
			err)
	}

	if _, err := slideValue(stubGV(1), 1, 0, "global volume"); err == nil {
		t.Fatal("missing FMA capability accepted")
	}
}
