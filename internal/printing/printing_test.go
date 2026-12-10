package printing

import (
	"slices"
	"testing"
)

func TestSettingsLPArgs(t *testing.T) {
	s := Settings{Printer: "Epson_ET_3850", Pages: "1-3,5", Copies: 2, Sides: "two-sided-long-edge"}
	want := []string{"-d", "Epson_ET_3850", "-P", "1-3,5", "-n", "2", "-o", "sides=two-sided-long-edge"}
	if got := s.LPArgs(); !slices.Equal(got, want) {
		t.Fatalf("LPArgs = %q, want %q", got, want)
	}
	if got := (Settings{Copies: 1}).LPArgs(); len(got) != 0 {
		t.Fatalf("defaults give %q, want no options", got)
	}
}

func TestParseLPArgs(t *testing.T) {
	s := Settings{Printer: "Office", Pages: "1-3,5", Copies: 2, Sides: "two-sided-long-edge"}
	got, err := ParseLPArgs([]string{"-d", "Office", "-P", "1-3,5", "-n", "2", "-o", "sides=two-sided-long-edge"})
	if err != nil || got != s {
		t.Fatalf("parsed %+v, %v; want %+v", got, err, s)
	}
	if _, err := ParseLPArgs([]string{"-o", "fit-to-page"}); err == nil {
		t.Fatal("accepted unsupported option")
	}
	if _, err := ParseLPArgs([]string{"-d"}); err == nil {
		t.Fatal("accepted -d without a printer")
	}
}

func TestParsePageRanges(t *testing.T) {
	for _, tc := range []struct {
		ranges string
		want   []int
	}{
		{"", []int{0, 1, 2, 3, 4}},
		{"1-3,5", []int{0, 1, 2, 4}},
		{"4-", []int{3, 4}},
		{"-2", []int{0, 1}},
		{" 2 , 2 ", []int{1, 1}},
	} {
		got, err := ParsePageRanges(tc.ranges, 5)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("ParsePageRanges(%q) = %v, %v; want %v", tc.ranges, got, err, tc.want)
		}
	}
	for _, bad := range []string{"0", "6", "3-2", "a", "1,,2"} {
		if _, err := ParsePageRanges(bad, 5); err == nil {
			t.Errorf("ParsePageRanges(%q) accepted", bad)
		}
	}
}
