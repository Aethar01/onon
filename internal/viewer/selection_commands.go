package viewer

import (
	"fmt"
	"strings"
)

func (a *App) copyPersistentSelectionToClipboard() {
	text := a.selectedText()
	if strings.TrimSpace(text) == "" {
		return
	}
	if err := a.SetClipboard(text); err != nil {
		a.message = "clipboard unavailable"
		return
	}
	a.message = fmt.Sprintf("copied %d chars", len(text))
}

func (a *App) clearSelection() {
	a.selection = textSelection{}
	a.emitSelectionChanged()
}
