package config

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

// Annotation is one of the annotations annotate offers: a style and colour
// by a name, and whether marking with it opens a note.
type Annotation struct {
	Name  string
	Style string // one of AnnotationStyles
	Color string // as ParseAnnotationColor reads it
	Note  bool
}

// AnnotationStyles are the ways to mark text.
var AnnotationStyles = []string{"highlight", "underline", "strikeout"}

// annotationColors are the colours annotations can be given by name: a light
// one to lie behind text, and a strong one for a line to show in.
var annotationColors = []struct{ name, highlight, line string }{
	{"yellow", "#ffe066", "#f08c00"},
	{"green", "#8ce99a", "#2f9e44"},
	{"blue", "#74c0fc", "#1971c2"},
	{"red", "#ffa8a8", "#e03131"},
	{"orange", "#ffc078", "#e8590c"},
	{"purple", "#b197fc", "#6741d9"},
}

func defaultAnnotations() []Annotation {
	return []Annotation{
		{Name: "Yellow highlight", Style: "highlight", Color: "yellow"},
		{Name: "Green highlight", Style: "highlight", Color: "green"},
		{Name: "Blue highlight", Style: "highlight", Color: "blue"},
		{Name: "Red highlight", Style: "highlight", Color: "red"},
		{Name: "Underline", Style: "underline", Color: "blue"},
		{Name: "Strike out", Style: "strikeout", Color: "red"},
		{Name: "Note", Style: "highlight", Color: "yellow", Note: true},
	}
}

func AnnotationColorNames() []string {
	names := make([]string, len(annotationColors))
	for i, c := range annotationColors {
		names[i] = c.name
	}
	return names
}

// ParseAnnotationColor reads a colour by name, in the shade that suits style,
// or as ParseColor does.
func ParseAnnotationColor(raw, style string) ([3]uint8, error) {
	for _, c := range annotationColors {
		if strings.EqualFold(raw, c.name) {
			if style == "highlight" {
				return ParseColor(c.highlight)
			}
			return ParseColor(c.line)
		}
	}
	color, err := ParseColor(raw)
	if err != nil {
		err = fmt.Errorf("expected #RRGGBB or one of %s", strings.Join(AnnotationColorNames(), ", "))
	}
	return color, err
}

func annotationsOption(description string, get func(*Config) []Annotation, set func(*Config, []Annotation)) optionDesc {
	desc := optionDesc{
		kind:        "table",
		description: description,
		get: func(L *lua.LState, cfg *Config) lua.LValue {
			list := L.NewTable()
			for _, a := range get(cfg) {
				entry := L.NewTable()
				entry.RawSetString("name", lua.LString(a.Name))
				entry.RawSetString("style", lua.LString(a.Style))
				entry.RawSetString("color", lua.LString(a.Color))
				entry.RawSetString("note", lua.LBool(a.Note))
				list.Append(entry)
			}
			return list
		},
		format: func(cfg *Config) string {
			entries := make([]string, len(get(cfg)))
			for i, a := range get(cfg) {
				entries[i] = "{ name = " + strconv.Quote(a.Name) + ", style = " + strconv.Quote(a.Style) + ", color = " + strconv.Quote(a.Color)
				if a.Note {
					entries[i] += ", note = true"
				}
				entries[i] += " }"
			}
			return "{" + strings.Join(entries, ", ") + "}"
		},
	}
	desc.apply = func(cfg *Config, value lua.LValue) error {
		list, ok := value.(*lua.LTable)
		if !ok || list.Len() == 0 {
			return fmt.Errorf(`expected a list of annotations, each such as { name = "Doubt", style = "underline", color = "red" }`)
		}
		result := make([]Annotation, list.Len())
		for i := range result {
			a, err := luaAnnotation(list.RawGetInt(i + 1))
			if err != nil {
				return fmt.Errorf("annotation %d: %w", i+1, err)
			}
			if slices.ContainsFunc(result[:i], func(other Annotation) bool { return strings.EqualFold(other.Name, a.Name) }) {
				return fmt.Errorf("annotation %d: there is already one named %q", i+1, a.Name)
			}
			result[i] = a
		}
		set(cfg, result)
		return nil
	}
	desc.applyText = func(cfg *Config, raw string) error {
		// The text is a Lua table, read by a Lua with nothing it could run.
		L := lua.NewState(lua.Options{SkipOpenLibs: true})
		defer L.Close()
		if err := L.DoString("return " + raw); err != nil {
			return fmt.Errorf(`expected a Lua table such as { { name = "Doubt", style = "underline", color = "red" } }`)
		}
		return desc.apply(cfg, L.Get(-1))
	}
	return desc
}

func luaAnnotation(value lua.LValue) (Annotation, error) {
	table, ok := value.(*lua.LTable)
	if !ok {
		return Annotation{}, fmt.Errorf("expected a table of name, style, color and note")
	}
	a := Annotation{Style: "highlight"}
	var err error
	table.ForEach(func(key, value lua.LValue) {
		text, isText := value.(lua.LString)
		switch field := key.String(); {
		case err != nil:
		case field == "note":
			note, ok := value.(lua.LBool)
			if a.Note = bool(note); !ok {
				err = fmt.Errorf("expected note to be true or false")
			}
		case field != "name" && field != "style" && field != "color":
			err = fmt.Errorf("unknown field %q; annotations take name, style, color and note", field)
		case !isText:
			err = fmt.Errorf("expected %s to be a string", field)
		case field == "name":
			a.Name = strings.TrimSpace(string(text))
		case field == "style":
			a.Style = string(text)
		case field == "color":
			a.Color = string(text)
		}
	})
	switch {
	case err != nil:
		return a, err
	case a.Name == "":
		return a, fmt.Errorf("expected a name")
	case !slices.Contains(AnnotationStyles, a.Style):
		return a, fmt.Errorf("unknown style %q; use one of %s", a.Style, strings.Join(AnnotationStyles, ", "))
	case a.Color == "":
		a.Color = map[string]string{"highlight": "yellow", "underline": "blue", "strikeout": "red"}[a.Style]
	}
	_, err = ParseAnnotationColor(a.Color, a.Style)
	return a, err
}

// highlightColors and setHighlightColors are annotation_colors, which was the
// colours to highlight in: the highlights annotate offers, without a note.
func highlightColors(c *Config) []string {
	var colors []string
	for _, a := range c.Annotations {
		if a.Style == "highlight" && !a.Note {
			colors = append(colors, a.Color)
		}
	}
	return colors
}

func setHighlightColors(c *Config, colors []string) {
	var annotations []Annotation
	for _, color := range colors {
		if _, err := ParseAnnotationColor(color, "highlight"); err == nil {
			annotations = append(annotations, Annotation{Name: "Highlight " + color, Style: "highlight", Color: color})
		}
	}
	for _, a := range c.Annotations {
		if a.Style != "highlight" || a.Note {
			annotations = append(annotations, a)
		}
	}
	if len(annotations) > 0 {
		c.Annotations = annotations
	}
}
