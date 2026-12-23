package render

import (
	"testing"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/note"
)

type stubChannelData struct{}

func (stubChannelData) HasNote() bool                   { return false }
func (stubChannelData) GetNote() note.Note              { return note.EmptyNote{} }
func (stubChannelData) HasInstrument() bool             { return false }
func (stubChannelData) GetInstrument() int              { return 0 }
func (stubChannelData) HasVolume() bool                 { return false }
func (stubChannelData) GetVolumeGeneric() volume.Volume { return 0 }
func (stubChannelData) HasCommand() bool                { return false }
func (stubChannelData) Channel() uint8                  { return 0 }
func (stubChannelData) String() string                  { return "AAA" }
func (stubChannelData) ShortString() string             { return "A" }

func TestAudioOutputStageOrder(t *testing.T) {
	newOutput := func() AudioOutput {
		output := AudioOutput{DAC: mixing.NewCardDAC(48000, 1, 8, false), Filter: new(SoundBlasterFilter)}
		output.SetPlaybackRate(48000)
		return output
	}

	direct, premix := newOutput(), newOutput()
	var lowpass filter.SoundBlasterLPF
	lowpass.SetPlaybackRate(48000)
	unity := mixing.StereoFrame{1, 1}.ToChannels(2)
	var retained mixing.MixBuffer
	var first volume.Matrix
	for tick := range 3 {
		var input mixing.StereoFrame
		if tick == 0 {
			input = mixing.StereoFrame{0.003, -0.003}
		}

		stem := mixing.Data{Data: mixing.MixBuffer{input.ToChannels(2)}, SamplesLen: 1, Volume: 1, PanMatrix: unity}
		mixed := premix.Premix(mixing.ChannelData{stem, stem}, 1, 2, tick != 0)
		frames := []mixing.StereoFrame{{2 * input[0], 2 * input[1]}}
		direct.Stereo(frames)
		for side, gain := range []volume.Volume{1.0 / 128, -1.0 / 128} {
			if tick != 0 {
				gain = 0
			}

			want := lowpass.ProcessChannel(side, gain)
			if frames[0][side] != want || len(mixed) != 1 || mixed[0].Data[0].Get(side) != want {
				t.Fatalf("tick %d side %d: expected summed, quantized and filtered PCM %g",
					tick,
					side,
					want)
			}
		}
		if tick == 0 {
			retained, first = mixed[0].Data, mixed[0].Data[0]
		} else if retained[0] != first {
			t.Fatal("reusable output overwrote a previously retained premix")
		}
	}
}

func TestPremixChannelLayout(t *testing.T) {
	input := mixing.StereoFrame{0, 0.5}
	for _, channels := range []int{1, 2, 4} {
		for _, filtered := range []bool{false, true} {
			var stage AudioOutput
			if filtered {
				stage.Filter = new(SoundBlasterFilter)
			} else {
				stage.DAC = mixing.NewCardDAC(48000, 1, 16, false)
			}

			stage.SetPlaybackRate(48000)
			stem := mixing.Data{
				Data: mixing.MixBuffer{input.ToChannels(2)}, SamplesLen: 1, Volume: 1,
				PanMatrix: mixing.StereoFrame{1, 1}.ToChannels(2),
			}

			got := stage.Premix(mixing.ChannelData{stem}, 1, channels, false)[0].Data[0]
			want := input.ToChannels(channels)
			if filtered {
				var lowpass filter.SoundBlasterLPF
				lowpass.SetPlaybackRate(48000)
				for lane := range channels {
					want.Set(lane, lowpass.ProcessChannel(lane, want.Get(lane)))
				}
			}

			if got != want {
				t.Errorf("%d channels, filtered %t: got %v, want %v",
					channels,
					filtered,
					got,
					want)
			}
		}
	}
}

func TestRowTextShortAndLong(t *testing.T) {
	if got := FormatRowText(NewRowViewModel[stubChannelData](0), false).String(); got != "||" {
		t.Fatalf("empty row: %q",
			got)
	}

	vm := NewRowViewModel[stubChannelData](3)
	vm.Channels[0] = stubChannelData{}
	vm.Channels[1] = stubChannelData{}
	vm.Channels[2] = stubChannelData{}

	short := FormatRowText(vm, false).String()
	if short != "|A|A|A|" {
		t.Fatalf("unexpected short row text: %q",
			short)
	}

	long := FormatRowText(vm, true).String()
	if long != "|AAA|AAA|AAA|" {
		t.Fatalf("unexpected long row text: %q",
			long)
	}

	vm.MaxChannels = 2
	truncated := FormatRowText(vm, false).String()
	if truncated != "|A|A|" {
		t.Fatalf("expected truncation to 2 channels, got %q",
			truncated)
	}

	if allocs := testing.AllocsPerRun(50, func() {
		long = FormatRowText(vm, true).String()
	}); allocs > 1 || long != "|AAA|AAA|" {
		t.Fatalf("truncated row %q used %g allocations",
			long,
			allocs)
	}
}
