package settings

import (
	"slices"
	"testing"
)

func TestCardAssignments(t *testing.T) {
	user := UserSettings{Player: PlayerPT2, Cards: []Platform{PlatformCovox, PlatformCovox, PlatformCovox, PlatformCovox}}
	check := func(want []int) {
		t.Helper()
		got, err := user.CardAssignments(len(want))
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v: %v",
				got,
				want,
				err)
		}
	}

	check([]int{0, 1, 3, 2, 0, 1, 3, 2})
	user.Cards = []Platform{PlatformGUS, PlatformSB16}
	check([]int{0, 1, 0, 1})
	user.CardMap = []int{2, 2}
	check([]int{1, 1, 0, 1})
	user.CardMap[0] = 3
	if _, err := user.CardAssignments(1); err == nil {
		t.Fatal("accepted missing card")
	}
}
