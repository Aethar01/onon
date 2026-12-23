package viewer

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"onon/internal/config"
	"onon/internal/keys"
	"onon/internal/mupdf"
)

// Annotating is one command: :annotate marks the selection, or changes the
// annotation at the cursor or pointer, as one of the annotations option's
// entries, and with none named lists them.

// annotateMenuID is the list's view, which the menus option calls colors, as
// it was once of colours alone.
const annotateMenuID = "color-picker"

var annotationKinds = map[string]mupdf.AnnotationKind{
	"highlight": mupdf.AnnotationHighlight, "underline": mupdf.AnnotationUnderline, "strikeout": mupdf.AnnotationStrikeOut,
}

// annotationMark is how to annotate: an entry of the annotations option, or
// what :annotate was given.
type annotationMark struct {
	style string
	color [3]uint8
	note  bool
}

func entryMark(entry config.Annotation) annotationMark {
	color, _ := config.ParseAnnotationColor(entry.Color, entry.Style) // read when it was set
	return annotationMark{entry.Style, color, entry.Note}
}

// annotationWord is a name as :annotate compares them, so that "strike out"
// and strikeout are one.
func annotationWord(name string) string {
	return strings.NewReplacer(" ", "", "-", "", "_", "").Replace(strings.ToLower(name))
}

// annotationMarkNamed reads :annotate's arguments: the name of an entry, or a
// style or note, then a colour, any of them alone. A style without a colour
// has the one last used for it.
func (a *App) annotationMarkNamed(args string) (annotationMark, error) {
	entries := a.config.Annotations
	named := func(name string) (annotationMark, bool) {
		word := annotationWord(name)
		for _, entry := range entries {
			if annotationWord(entry.Name) == word && (entry.Note || entry.Style != word) {
				return entryMark(entry), true
			}
		}
		if word == "note" {
			if i := slices.IndexFunc(entries, func(entry config.Annotation) bool { return entry.Note }); i >= 0 {
				return entryMark(entries[i]), true
			}
			mark := a.styleMark("highlight")
			mark.note = true
			return mark, true
		}
		if slices.Contains(config.AnnotationStyles, word) {
			return a.styleMark(word), true
		}
		return annotationMark{}, false
	}
	if mark, ok := named(args); ok {
		return mark, nil
	}
	name, color := "highlight", strings.TrimSpace(args)
	if i := strings.LastIndexAny(color, " \t"); i >= 0 {
		name, color = color[:i], color[i+1:]
	}
	mark, ok := named(name)
	if !ok {
		return mark, fmt.Errorf("no annotation is named %q", args)
	}
	c, err := config.ParseAnnotationColor(color, mark.style)
	if err != nil {
		return mark, fmt.Errorf("no annotation or colour is named %q", color)
	}
	mark.color = c
	return mark, nil
}

// styleMark is style in the colour last used for it, or else in that of the
// first entry of it.
func (a *App) styleMark(style string) annotationMark {
	if color, ok := a.annotationColors[style]; ok {
		return annotationMark{style: style, color: color}
	}
	for _, entry := range a.config.Annotations {
		if entry.Style == style && !entry.Note {
			return annotationMark{style: style, color: entryMark(entry).color}
		}
	}
	color, _ := config.ParseAnnotationColor("yellow", style)
	return annotationMark{style: style, color: color}
}

// annotate runs :annotate, or its action with no arguments.
func (a *App) annotate(args string) {
	if a.overview != nil || !a.canAnnotate() {
		return
	}
	var mark annotationMark
	if args != "" {
		var err error
		if mark, err = a.annotationMarkNamed(args); err != nil {
			a.message = err.Error()
			return
		}
	}
	a.refreshStaleSelection()
	var target *annotationTarget
	if a.selection.empty() {
		if here, ok := a.annotationHere(); ok {
			target = &here
		}
	}
	switch {
	case args != "":
		a.annotateAs(mark, target, false)
	case target != nil || !a.selection.empty():
		a.pickAnnotation(target, false)
	default:
		a.message = "select text to annotate"
	}
}

// pickAnnotation lists the entries, for the selection or to change target,
// over the menu open if over. A row's number picks it.
func (a *App) pickAnnotation(target *annotationTarget, over bool) {
	entries := a.config.Annotations
	rows := make([]uiRow, len(entries))
	selected := 0
	for i, entry := range entries {
		rows[i] = uiRow{index: i, key: strconv.Itoa(i + 1), text: entry.Name, value: strconv.Itoa(i), swatch: &config.Color{RGB: entryMark(entry).color, Alpha: 1}}
		if entry.Name == a.annotatedAs {
			selected = i
		}
	}
	title := "Annotate"
	if target != nil {
		title = target.title()
		if i := slices.IndexFunc(entries, func(entry config.Annotation) bool { return entry.Note }); i >= 0 {
			selected = i // what one is most often gone back to for
		}
	}
	pick := func(a *App, view *uiView, i int) {
		a.closeUIView(view, false)
		if target == nil {
			a.annotatedAs = entries[i].Name
		}
		a.annotateAs(entryMark(entries[i]), target, over)
	}
	show := a.showRowList
	if over {
		show = a.showRowListOver
	}
	show(annotateMenuID, title, rows, 30, 40, func(view *uiView) {
		view.searchable = false
		view.selected = selected
		view.keyHook = func(a *App, key keys.Key, repeat bool) bool {
			n, err := strconv.Atoi(key.String())
			if err != nil || n < 1 || n > len(rows) || repeat {
				return false
			}
			pick(a, view, n-1)
			if a.mode == modePrompt {
				a.ignoreKeyText(key) // the number is not of the note
			}
			return true
		}
		view.onSelect = func(a *App, row uiRow) { pick(a, view, row.index) }
	})
}

// annotateAs marks the selection as mark, or changes target to it, or with
// neither makes a note. A mark with a note asks for the note, over the list
// open if over, leaving the target otherwise as it is.
func (a *App) annotateAs(mark annotationMark, target *annotationTarget, over bool) {
	switch {
	case target != nil && mark.note:
		a.editAnnotationNote(*target, over)
	case target != nil:
		edit := mupdf.AnnotationEdit{Color: &mark.color}
		done := "changed " + target.kindName()
		if len(target.Quads) > 0 {
			edit.Kind, done = annotationKinds[mark.style], "changed to "+mark.style
		}
		if a.editPage(target.page, func() error { return a.doc.EditAnnotation(target.page, target.ID, edit) }) {
			a.useAnnotationColor(mark)
			a.message = done
		}
	case a.selection.empty() && mark.note:
		a.newNote(mark)
	case a.selection.empty():
		a.message = "select text to annotate"
	case mark.note:
		parts := make([]selectionPart, len(a.selection.parts)) // which may have changed by when it is answered
		for i, part := range a.selection.parts {
			parts[i] = part.clone()
		}
		a.askNote("", over, func(note string) error { return a.markParts(parts, mark, note) })
	default:
		if err := a.markParts(a.selection.parts, mark, ""); err != nil {
			a.message = err.Error()
			return
		}
		a.message = map[string]string{"highlight": "highlighted", "underline": "underlined", "strikeout": "struck out"}[mark.style]
	}
}

func (a *App) useAnnotationColor(mark annotationMark) {
	if a.annotationColors == nil {
		a.annotationColors = map[string][3]uint8{}
	}
	a.annotationColors[mark.style] = mark.color
}

// newNote asks for a note of its own, on a place rather than on text: the
// cursor's line or the pointer.
func (a *App) newNote(mark annotationMark) {
	page, at, ok := a.newNotePlace()
	if !ok {
		a.message = "no page under the pointer"
		return
	}
	a.askNote("", false, func(note string) error {
		_, err := a.addAnnotation(page, mupdf.AnnotationNote, []mupdf.Quad{boxQuad(at)}, mark.color, note)
		return err
	})
}

// markParts marks parts of the text as mark, with note on the first, and puts
// away the selection, going back to the cursor if it was made with one.
func (a *App) markParts(parts []selectionPart, mark annotationMark, note string) error {
	for _, part := range parts {
		if _, err := a.addAnnotation(part.page, annotationKinds[mark.style], part.quads, mark.color, note); err != nil {
			return err
		}
		note = ""
	}
	a.useAnnotationColor(mark)
	if a.caret != nil {
		a.caret.mode = caretMoving
	}
	a.clearSelection()
	return nil
}

// annotateCompletions are what can follow :annotate that starts with typed:
// the entries, and the styles with each colour.
func (a *App) annotateCompletions(typed string) []string {
	var all []string
	for _, entry := range a.config.Annotations {
		all = append(all, strings.ToLower(entry.Name))
	}
	for _, style := range append(slices.Clone(config.AnnotationStyles), "note") {
		all = append(all, style)
		if strings.HasPrefix(strings.ToLower(typed), style+" ") {
			for _, color := range config.AnnotationColorNames() {
				all = append(all, style+" "+color)
			}
		}
	}
	var matching []string
	for _, name := range all {
		if strings.HasPrefix(name, strings.ToLower(typed)) && !slices.Contains(matching, name) {
			matching = append(matching, name)
		}
	}
	return matching
}

// addAnnotation adds an annotation, returning its ID, and shows a highlight
// at once, before its page is drawn again.
func (a *App) addAnnotation(page int, kind mupdf.AnnotationKind, quads []mupdf.Quad, color [3]uint8, note string) (int, error) {
	id, err := a.doc.AddAnnotation(page, kind, quads, color, note)
	if err != nil {
		return 0, err
	}
	if kind == mupdf.AnnotationHighlight {
		if a.annots.fresh == nil {
			a.annots.fresh = map[int][]freshHighlight{}
		}
		a.annots.fresh[page] = append(a.annots.fresh[page], freshHighlight{slices.Clone(quads), color})
	}
	a.pageEdited(page)
	return id, nil
}

// pageEdited marks the document unsaved after an edit to page, or below zero
// to a form, and re-renders what it changed.
func (a *App) pageEdited(page int) {
	a.markEdited()
	a.pageChanged(page)
}

// pageChanged re-renders page after an edit to its annotations was made or
// undone, reading them again, or below zero every page after one to a form,
// whose fields may be on any and are no annotations.
func (a *App) pageChanged(page int) {
	if page >= 0 {
		a.bumpPageRevision(page)
		a.annotationsChanged(page)
	} else {
		for page := range a.cache.byPage {
			a.bumpPageRevision(page)
		}
	}
	a.pendingRedraw = true
}

// bumpPageRevision makes a page's cached tiles stale so it re-renders.
func (a *App) bumpPageRevision(page int) {
	if a.pageRevisions == nil {
		a.pageRevisions = map[int]int{}
	}
	a.pageRevisions[page]++
	a.pageRevSeq++
}
