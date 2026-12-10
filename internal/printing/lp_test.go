//go:build !windows

package printing

import (
	"slices"
	"testing"
)

func TestCommandPassesOptionsBeforeFile(t *testing.T) {
	cmd := Command("/tmp/-odd name.pdf", []string{"-d", "office"})
	if want := []string{"lp", "-d", "office", "--", "/tmp/-odd name.pdf"}; !slices.Equal(cmd.Args, want) {
		t.Fatalf("args = %q, want %q", cmd.Args, want)
	}
}

func TestParseDefaultPrinter(t *testing.T) {
	if name, ok := ParseDefaultPrinter("system default destination: Office\n"); !ok || name != "Office" {
		t.Fatalf("parsed %q, %v", name, ok)
	}
	if _, ok := ParseDefaultPrinter("no system default destination\n"); ok {
		t.Fatal("parsed a default where there is none")
	}
}
