package viewer

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"onon/internal/config"
)

func (a *App) reloadConfig() {
	oldActive := a.activeUIView()
	err := a.runtime.Reload()
	for _, w := range a.windowGroup().windows {
		w.removeStaleLuaViews(a.runtime.Generation())
	}
	if err != nil {
		if oldActive != nil && a.views.views[oldActive.id] == oldActive {
			a.showUIView(oldActive)
		}
		a.message = err.Error()
		return
	}
	cfg := a.runtime.Config()
	a.applyConfig(cfg, nil)
	a.emitPluginEvent("config_reloaded", a.documentEventPayload())
	a.message = boolWord(cfg.ConfigPath != "", "config reloaded", "defaults reloaded")
}

// openConfig opens the config file in an editor, creating it if there is
// none.
func (a *App) openConfig() {
	path, err := a.runtime.EditableConfigPath()
	if err != nil {
		a.message = err.Error()
		return
	}
	a.startEditor(func(a *App) {
		a.message = "editing " + path
		if err := runEditor(a.config.Editor, path, func(error) {}); err != nil {
			a.message = "editor: " + err.Error()
		}
	})
}

func (a *App) showRecentFiles() {
	if !a.config.SessionDatabase {
		a.message = "session database disabled"
		return
	}
	entries := config.RecentFilesWithSessions(a.config.RecentFilesMax)
	if len(entries) == 0 {
		a.message = "no recent files"
		return
	}
	rows := make([]uiRow, len(entries))
	for i, entry := range entries {
		name, folder := recentFileParts(entry.Path)
		rows[i] = uiRow{index: i, text: name, secondary: folder, value: entry.Path}
		if entry.HasSession {
			rows[i].key = "p. " + strconv.Itoa(entry.Page+1)
		}
	}
	a.showRowList("recent-files", "Recent Files", rows, 70, 70, func(view *uiView) {
		view.onSelect = func(a *App, row uiRow) {
			a.CloseUI("recent-files")
			if err := a.Open(row.value); err != nil {
				a.message = err.Error()
			}
		}
	})
}

// recentFileParts splits a recent file's path, or a remote document's URI,
// into its name and the folder it is in, the home directory written ~ and
// a deep folder cut to its last two, which tell folders apart.
func recentFileParts(path string) (name, folder string) {
	if strings.Contains(path, "://") {
		i := strings.LastIndexByte(path, '/')
		return path[i+1:], path[:i]
	}
	name, folder = filepath.Base(path), filepath.Dir(path)
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rel, ok := strings.CutPrefix(folder, home); ok && (rel == "" || rel[0] == filepath.Separator) {
			folder = "~" + rel
		}
	}
	sep := string(filepath.Separator)
	if parts := strings.Split(folder, sep); len(parts) > 4 {
		folder = "…" + sep + strings.Join(parts[len(parts)-2:], sep)
	}
	return name, folder
}

func (a *App) runSet(input string) {
	if a.runtime == nil {
		a.message = "no config runtime"
		return
	}
	input = strings.TrimSpace(input)
	if input == "" {
		a.showOptions()
		return
	}
	if name, value, ok := strings.Cut(input, "="); ok {
		if err := a.runtime.SetOption(name, value); err != nil {
			a.message = err.Error()
			return
		}
		a.applyRuntimeChanges("set")
		name = strings.TrimSpace(name)
		current, _ := a.runtime.OptionValue(name)
		a.message = name + "=" + current
		return
	}
	if name, ok := strings.CutSuffix(input, "!"); ok {
		if err := a.toggleOption(name); err != nil {
			a.message = err.Error()
			return
		}
		a.applyRuntimeChanges("set")
		name = strings.TrimSpace(name)
		current, _ := a.runtime.OptionValue(name)
		a.message = name + "=" + current
		return
	}
	name := strings.TrimSuffix(input, "?")
	value, err := a.runtime.OptionValue(name)
	if err != nil {
		a.message = err.Error()
		return
	}
	a.message = strings.TrimSpace(name) + "=" + value
}

// toggleOptions opens the options menu, or closes it if it is open.
func (a *App) toggleOptions() {
	if view := a.views.views["options"]; view != nil && view.visible {
		a.closeUIView(view, false)
		return
	}
	if a.runtime == nil {
		a.message = "no config runtime"
		return
	}
	a.showOptions()
}

// showOptions lists the options with their values. Enter on one that is
// true or false switches it, and on another types its value in its row.
func (a *App) showOptions() {
	a.showRowList("options", "Options", a.optionRows(), 70, 70, func(view *uiView) {
		view.onSubmit = func(a *App, name, value string) {
			if err := a.runtime.SetOption(name, value); err != nil {
				a.message = err.Error()
			} else {
				a.applyRuntimeChanges("set")
				current, _ := a.runtime.OptionValue(name)
				a.message = name + "=" + current
			}
			a.setUIViewRows(view, a.optionRows())
		}
		view.onSelect = func(a *App, row uiRow) {
			if err := a.toggleOption(row.value); err != nil {
				a.message = err.Error()
				return
			}
			a.applyRuntimeChanges("set")
			current, _ := a.runtime.OptionValue(row.value)
			a.message = row.value + "=" + current
			a.setUIViewRows(view, a.optionRows())
		}
	})
}

func (a *App) optionRows() []uiRow {
	names := a.runtime.OptionNames()
	rows := make([]uiRow, 0, len(names))
	for i, name := range names {
		value, _ := a.runtime.OptionValue(name)
		row := uiRow{index: i, text: name, value: name, secondary: value}
		if value != "true" && value != "false" {
			row.edit = &config.UIRowEdit{Text: value}
		}
		rows = append(rows, row)
	}
	return rows
}
