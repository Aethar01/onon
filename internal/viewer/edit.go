package viewer

import (
	"fmt"
	"path/filepath"

	"onon/internal/remote"
)

// Edits such as highlights and form values stay in memory until :write, or
// with autosave until the events that made them are done with.

// Edits are counted along the undo history: editPos is the number of edits
// applied, editEnd the number redo can reach, and savedPos the count when
// the file was last written, or -1 once that state can no longer be reached
// by undo and redo.

// markEdited records a new edit.
func (a *App) markEdited() {
	if a.editPos < a.savedPos {
		a.savedPos = -1 // the edit discards the redo history holding the saved state
	}
	a.moveEditPos(1)
	a.editEnd = a.editPos
}

func (a *App) moveEditPos(delta int) {
	a.editPos += delta
	a.setUnsaved(a.editPos != a.savedPos)
	a.autosaveDue = a.unsaved
	a.discardWarned = false
}

// setUnsaved records whether the document has edits not yet written, and
// shows it on the window where the system marks edited documents.
func (a *App) setUnsaved(unsaved bool) {
	changed := a.unsaved != unsaved
	a.unsaved = unsaved
	a.showWindowDocument()
	if changed {
		a.emitTabListChanged("modified", a.userTabIndex())
	}
}

// undoEdit undoes (or redoes) an edit and re-renders the page it was to, or
// where that is unknown every page kept.
func (a *App) undoEdit(redo bool) {
	if a.doc == nil {
		a.message = "no document open"
		return
	}
	undo, delta, done := a.doc.Undo, -1, "undone"
	if redo {
		undo, delta, done = a.doc.Redo, 1, "redone"
	}
	page, err := undo()
	if err != nil {
		a.message = err.Error()
		return
	}
	a.moveEditPos(delta)
	if page >= 0 {
		a.bumpPageRevision(page)
	} else {
		for page := range a.cache.byPage {
			a.bumpPageRevision(page)
		}
	}
	a.annots.fresh = nil
	a.annotationsChanged(page)
	a.pendingRedraw = true
	a.message = done
}

// confirmDiscard reports whether an action that would lose unsaved edits
// may go ahead: at once when nothing is unsaved, otherwise on the second
// attempt, after a warning.
func (a *App) confirmDiscard(action string) bool {
	if !a.keepNote() {
		return false // it says why
	}
	a.autosave()
	if !a.unsaved || a.discardWarned {
		return true
	}
	a.discardWarned = true
	a.message = fmt.Sprintf("unsaved changes: :w saves them, %s again discards them", action)
	return false
}

// autosave saves edits made since the last save, if the autosave option asks
// and the document is a local file. One that cannot be saved is left unsaved,
// saying why, until the next edit.
func (a *App) autosave() {
	due := a.autosaveDue
	a.autosaveDue = false
	if !due || !a.config.Autosave || a.docPath == "" || remote.IsURI(a.docPath) {
		return
	}
	message := a.message
	if a.writeDocument("", false); !a.unsaved {
		a.message = message // what the edit said
	}
}

// writeDocument saves the document to path, or over itself when path is
// empty. A remote document is saved back to its host, which force does even
// if the file there changed since it was opened.
func (a *App) writeDocument(path string, force bool) {
	if a.doc == nil {
		a.message = "no document open"
		return
	}
	if !a.doc.IsPDF() {
		a.message = "only PDF documents can be saved"
		return
	}
	target := a.docPath
	if path != "" {
		var err error
		if target, err = a.resolveOpenPath(path); err != nil {
			a.message = err.Error()
			return
		}
	}
	if remote.IsURI(target) {
		a.writeRemoteDocument(target, force)
		return
	}
	if err := a.doc.Save(target, a.docFile); err != nil {
		a.message = err.Error()
		return
	}
	if target == a.docPath {
		a.savedPos = a.editPos
		a.setUnsaved(false)
		a.document.onChange = a.wakeLoop
		a.document.record(a.docPath) // our own write is not an outside change
	}
	a.message = "wrote " + filepath.Base(target)
}
