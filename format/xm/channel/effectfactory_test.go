package channel

import (
	"fmt"
	"testing"

	xmVolume "github.com/gotracker/playback/format/xm/volume"
	"github.com/gotracker/playback/period"
)

func TestXMReverbSend(t *testing.T) {
	for _, extended := range []bool{false, true} {
		memory := Memory{Shared: &SharedMemory{ModPlugExtensions: extended, RestrictXCommand: true}}
		for _, param := range []DataEffect{0x98, 0x99, 0x9a} {
			effect := extraFinePortaEffectFactory[period.Amiga](&memory, 0x21, param)
			if (effect == nil) != (!extended || param == 0x9a) || effect != nil && fmt.Sprint(effect) != fmt.Sprintf("X%02x", byte(param)) {
				t.Fatalf("extensions %t: X%02x produced %T %v",
					extended,
					byte(param),
					effect,
					effect)
			}
		}
	}
}

func TestXMRestrictedX(t *testing.T) {
	for _, restricted := range []bool{true, false} {
		memory := Memory{Shared: &SharedMemory{RestrictXCommand: restricted}}
		for _, param := range []DataEffect{0x11, 0x22, 0x52, 0x63, 0x77, 0x7a, 0x91, 0x99, 0x9f, 0xa1} {
			effect := extraFinePortaEffectFactory[period.Linear](&memory, 0x21, param)
			_, unsupported := effect.(UnhandledCommand[period.Linear])
			if unsupported || (effect == nil) != (restricted && param >= 0x50) {
				t.Fatalf("restricted %t X%02x: %T",
					restricted,
					byte(param),
					effect)
			}
		}
	}
}

func TestEffectFactoryNoCommandReturnsNil(t *testing.T) {
	var mem Memory
	d := Data[period.Amiga]{}
	if eff := EffectFactory[period.Amiga](&mem, d); eff != nil {
		t.Fatal("expected nil effect when no command present")
	}

	if eff := EffectFactory[period.Amiga](nil, nil); eff != nil {
		t.Fatal("expected nil effect when data is nil")
	}

	if got := d.GetVolume(); got != xmVolume.XmVolume(0) {
		t.Fatalf("expected zero volume for empty data, got %v",
			got)
	}
}
