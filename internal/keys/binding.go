package keys

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// The modes a binding can be for, as in Vim. One for a mode is used in it, in
// place of the key's binding for every mode.
const (
	Normal = "normal" // neither of the others
	Visual = "visual" // select_text's cursor is on the page
	Insert = "insert" // text is typed, in a prompt, a view's field or the search of a list
)

// Modes lists them.
var Modes = []string{Normal, Visual, Insert}

// ParseMode is the mode named name, in full or by its first letter.
func ParseMode(name string) (string, error) {
	for _, mode := range Modes {
		if name == mode || name == mode[:1] {
			return mode, nil
		}
	}
	return "", fmt.Errorf("unknown mode %q; use one of %s, or its first letter", name, strings.Join(Modes, ", "))
}

// BindingName is what the binding of a sequence is kept under: the sequence,
// after the mode it is for if there is one, as in "insert <C-g>". No sequence
// has a space in it.
func BindingName(mode, sequence string) string {
	if mode == "" {
		return sequence
	}
	return mode + " " + sequence
}

// SplitBinding is the mode and the sequence of a binding's name.
func SplitBinding(name string) (mode, sequence string) {
	if mode, sequence, ok := strings.Cut(name, " "); ok {
		return mode, sequence
	}
	return "", name
}

// BindingLabel is a binding's name as it is shown, as in "<C-g> (insert)".
func BindingLabel(name string) string {
	mode, sequence := SplitBinding(name)
	if mode == "" {
		return sequence
	}
	return sequence + " (" + mode + ")"
}

// CompareBindings orders bindings' names, those for every mode first.
func CompareBindings(x, y string) int {
	xMode, xSequence := SplitBinding(x)
	yMode, ySequence := SplitBinding(y)
	if xMode != yMode {
		return slices.Index(Modes, xMode) - slices.Index(Modes, yMode)
	}
	return strings.Compare(xSequence, ySequence)
}

// NewBinding returns the name a binding of the keys s is kept under, for a mode
// or for "", every one.
func NewBinding(mode, s string) (string, error) {
	if mode != "" {
		var err error
		if mode, err = ParseMode(mode); err != nil {
			return "", err
		}
	}
	sequence, err := Normalize(s)
	if err != nil {
		return "", err
	}
	return BindingName(mode, sequence), nil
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
