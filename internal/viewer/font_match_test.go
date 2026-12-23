package viewer

import (
	"slices"
	"testing"

	textfont "github.com/go-text/typesetting/font"
)

func TestFontWeightsAreMatchedAsCSSHasThem(t *testing.T) {
	for _, tt := range []struct {
		want  textfont.Weight
		order []textfont.Weight // closest first
	}{
		{300, []textfont.Weight{300, 200, 100, 400, 700}},
		{400, []textfont.Weight{400, 500, 300, 100, 600, 900}},
		{450, []textfont.Weight{500, 400, 300, 600}},
		{600, []textfont.Weight{600, 700, 900, 500, 400}},
	} {
		got := slices.Clone(tt.order)
		slices.Reverse(got)
		slices.SortFunc(got, func(a, b textfont.Weight) int {
			return int(weightDistance(a, tt.want) - weightDistance(b, tt.want))
		})
		if !slices.Equal(got, tt.order) {
			t.Errorf("closest to %v: %v, want %v", tt.want, got, tt.order)
		}
	}
	if stretchDistance(0.5, 1) >= stretchDistance(1.125, 1) {
		t.Error("a wider font is closer to normal than a narrower one")
	}
}
