package machine

import (
	"testing"

	"github.com/gotracker/playback/player/machine/settings"
)

func TestNewMachineErrorsForUnregisteredTypes(t *testing.T) {
	if _, err := NewMachine(stubSongData{}, settings.UserSettings{}); err == nil {
		t.Fatalf("expected error for unregistered machine types")
	}
}

func TestRegisterMachinePanicsOnDuplicate(t *testing.T) {
	previous := factoryRegistry
	t.Cleanup(func() { factoryRegistry = previous })
	ms := &settings.MachineSettings[stubPeriod, stubGV, stubGV, stubGV, stubPan]{
		PeriodConverter: stubPeriodCalc{},
	}

	RegisterMachine(ms)
	local := *ms
	if factoryFor(&local) == nil || factoryFor(local) != nil {
		t.Fatal("factory must match the settings pointer type, not its identity")
	}

	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected duplicate registration to panic")
		}
	}()

	RegisterMachine(&local)
}
