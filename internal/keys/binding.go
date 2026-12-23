package keys

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// The situations a binding can be for. One that names one is used while it
// lasts, in place of the key's other binding.
const (
	Typing    = "typing"    // text is typed, in a prompt, a view's field or the search of a list
	Selecting = "selecting" // select_text's cursor is on the page
)

// Situations lists them, as onon.bind's when takes them.
var Situations = []string{Typing, Selecting}

// BindingName is what the binding of a sequence is kept under: the sequence,
// after the situation it is for if there is one, as in "typing <C-g>". No
// sequence has a space in it.
func BindingName(when, sequence string) string {
	if when == "" {
		return sequence
	}
	return when + " " + sequence
}

// SplitBinding is the situation and the sequence of a binding's name.
func SplitBinding(name string) (when, sequence string) {
	if when, sequence, ok := strings.Cut(name, " "); ok {
		return when, sequence
	}
	return "", name
}

// BindingLabel is a binding's name as it is shown, as in "<C-g> (typing)".
func BindingLabel(name string) string {
	when, sequence := SplitBinding(name)
	if when == "" {
		return sequence
	}
	return sequence + " (" + when + ")"
}

// CompareBindings orders bindings' names, those for any situation first.
func CompareBindings(x, y string) int {
	xWhen, xSequence := SplitBinding(x)
	yWhen, ySequence := SplitBinding(y)
	if xWhen != yWhen {
		return strings.Compare(xWhen, yWhen)
	}
	return strings.Compare(xSequence, ySequence)
}

// NewBinding returns the name a binding of the keys s is kept under, for a
// situation or for "", any.
func NewBinding(when, s string) (string, error) {
	if when != "" && !slices.Contains(Situations, when) {
		return "", fmt.Errorf("unknown when %q; use one of %s", when, strings.Join(Situations, ", "))
	}
	sequence, err := Normalize(s)
	if err != nil {
		return "", err
	}
	return BindingName(when, sequence), nil
}

// Types reports whether k only types while text is typed. With Alt a
// character still does: Option on macOS and AltGr elsewhere type characters of
// their own.
func (k Key) Types() bool {
	if k.Mod&(Ctrl|Cmd) != 0 {
		return false
	}
	_, text := k.Text()
	return text || utf8.RuneCountInString(k.Name) == 1
}
