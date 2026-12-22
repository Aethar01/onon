package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestAnnotationsOption(t *testing.T) {
	rt, err := Open(filepath.Join(t.TempDir(), "missing.lua"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	is := func(want string) {
		t.Helper()
		if got, err := rt.OptionValue("annotations"); err != nil || got != want {
			t.Fatalf("annotations = %s, %v; want %s", got, err, want)
		}
	}
	run := func(code string) {
		t.Helper()
		if _, err := rt.Eval(code); err != nil {
			t.Fatal(err)
		}
	}
	initial, _ := rt.OptionValue("annotations")
	run(`onon.o.annotations = ` + initial) // as config.example.lua has it
	is(initial)
	run(`onon.o.annotations = { { name = "Doubt", style = "underline", note = true }, { name = "Term", color = "#112233" } }`)
	is(`{{ name = "Doubt", style = "underline", color = "blue", note = true }, { name = "Term", style = "highlight", color = "#112233" }}`)
	run(`assert(onon.o.annotations[1].name == "Doubt" and onon.o.annotations[1].note)`)

	// The option this replaced sets the highlights, and leaves the rest.
	run(`onon.o.annotation_colors = {"#ffffff", "#000000"}`)
	is(`{{ name = "Highlight #ffffff", style = "highlight", color = "#ffffff" }, { name = "Highlight #000000", style = "highlight", color = "#000000" }, { name = "Doubt", style = "underline", color = "blue", note = true }}`)

	for value, want := range map[string]string{
		`{}`:                                 "expected a list",
		`{ { style = "underline" } }`:        "expected a name",
		`{ { name = "A", style = "x" } }`:    "unknown style",
		`{ { name = "A", color = "x" } }`:    "expected #RRGGBB or one of yellow",
		`{ { name = "A", shade = "x" } }`:    "unknown field",
		`{ { name = "A", note = 1 } }`:       "true or false",
		`{ { name = "A" }, { name = "a" } }`: "already one named",
	} {
		if _, err := rt.Eval(`onon.o.annotations = ` + value); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", value, err, want)
		}
	}
}
