package machine

import (
	"errors"
	"testing"

	itPan "github.com/gotracker/playback/format/it/panning"
	itVol "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/oscillator"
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

type noteFailureVoice struct {
	rejectingVoice
	voice.PitchPanModulator[itPan.Panning]
	pitchErr error
}

func (noteFailureVoice) SetPeriodDelta(period.Delta) error { return nil }
func (noteFailureVoice) GetVolumeDelta() types.VolumeDelta { return 1 }
func (noteFailureVoice) Release()                          {}
func (noteFailureVoice) Stop()                             {}
func (src noteFailureVoice) Reset() error                  { return src.failure }

func (src noteFailureVoice) SetPitchPanNote(note.Semitone) error {
	return src.pitchErr
}

func (noteFailureVoice) GetPos() (sampling.Pos, error) { return sampling.Pos{}, nil }
func (src noteFailureVoice) SetPos(sampling.Pos) error { return src.failure }

type noteOscillator struct{ oscillator.Oscillator }

func (noteOscillator) Reset() {}

func TestChannelNoteErrors(t *testing.T) {
	failure := errors.New("note update failed")
	var engine machine[stubPeriod, itVol.FineVolume, itVol.FineVolume, itVol.Volume, itPan.Panning]
	var current channel[stubPeriod, itVol.FineVolume, itVol.FineVolume, itVol.Volume, itPan.Panning]
	base := rejectingVoice{failure: failure}
	current.cv = base
	if err := current.RowStart(0, &engine); err != failure {
		t.Errorf("period delta reset: %v",
			err)
	}

	current.cv = noteFailureVoice{rejectingVoice: base}
	if err := current.RowStart(0, &engine); err != failure {
		t.Errorf("volume delta reset: %v",
			err)
	}

	for name, prepare := range map[string]func(){
		"period":        func() { current.newNote.Period.Set(stubPeriod{}) },
		"mixing volume": func() { current.newNote.MixVol.Set(2) },
		"volume":        func() { current.newNote.Vol.Set(2) },
		"pan":           func() { current.newNote.Pan.Set(2) },
	} {
		prepare()
		if err := current.applyNewNote(0, &engine); err != failure {
			t.Errorf("%s: %v",
				name,
				err)
		}
	}

	engine.ticker.mode = LoopMOD
	current.memory = stubChannelMemory{}
	for index := range current.osc {
		current.osc[index] = noteOscillator{}
	}

	current.target.ActionTick.Set(ActionTick{Action: note.ActionRetrigger})
	if err := current.DoNoteAction(0, &engine); err != failure {
		t.Errorf("retrigger reset: %v",
			err)
	}

	pitchErr := errors.New("pitch pan rejected")
	current.target.Pos.Set(sampling.Pos{Pos: 5})
	for _, rejection := range []error{pitchErr, nil} {
		current.cv = noteFailureVoice{rejectingVoice: base, pitchErr: rejection}
		current.target.ActionTick.Set(ActionTick{Action: note.ActionContinue})
		want := failure
		if rejection != nil {
			want = rejection
		}

		if err := current.DoNoteAction(0, &engine); err != want || !current.target.Pos.IsSet() {
			t.Fatalf("note action: %v, want %v with position still pending",
				err,
				want)
		}
	}
}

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
