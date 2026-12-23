package viewer

import (
	"fmt"
	"strconv"
	"strings"

	"onon/internal/config"
)

func (a *App) closeAllUI() {
	a.closeAllUIWithCallbacks(true)
}

func (a *App) closeAllUIWithCallbacks(callCallbacks bool) {
	a.closeAllUIViews(callCallbacks)
	if a.mode != modeNormal {
		a.closeCompletion()
		if a.mode == modePassword {
			a.passwordPrompt = pendingPasswordPrompt{}
		}
		if a.mode == modePrompt {
			a.cancelPrompt()
		}
		a.setMode(modeNormal)
		a.input.Reset()
		a.ignoreText = ""
	}
}

func (a *App) closeActiveUI() {
	if view := a.activeModalUIView(); view != nil && a.mode == modeNormal {
		a.closeUIView(view, true)
		return
	}
	if a.mode != modeNormal {
		if a.completion.view != nil && a.completion.view.visible {
			a.closeCompletion()
			return
		}
		if a.mode == modePassword {
			a.passwordPrompt = pendingPasswordPrompt{}
		}
		if a.mode == modePrompt {
			a.cancelPrompt()
		}
		a.setMode(modeNormal)
		a.input.Reset()
		a.ignoreText = ""
		return
	}
	if a.closeVisitedNote() {
		return
	}
	if a.cancelRemoteTask() {
		a.message = "cancelled"
		return
	}
	if a.search.query != "" || len(a.search.order) > 0 || a.search.running {
		a.clearSearch()
		return
	}
	if !a.selection.empty() {
		a.clearSelection()
		return
	}
	a.sequence = nil
	a.pendingCount = ""
}

// gotoCountedPage goes to the page typed as a count, if one was.
func (a *App) gotoCountedPage() {
	if a.pendingCount == "" {
		return
	}
	if a.caret == nil {
		a.gotoPageInput(a.pendingCount)
	} else if page, ok := a.resolvePageInput(a.pendingCount); ok {
		a.recordJump()
		a.caretToPage(page, 1)
	}
}

func (a *App) gotoPageInput(input string) {
	page, ok := a.resolvePageInput(input)
	if !ok {
		a.message = fmt.Sprintf("invalid page or label: %s", strings.TrimSpace(input))
		return
	}
	a.alignPageToAnchor(page)
}

func (a *App) resolvePageInput(input string) (int, bool) {
	input = strings.TrimSpace(input)
	for page, metric := range a.pageMetrics {
		if metric.label != "" && strings.EqualFold(metric.label, input) {
			return page, true
		}
	}
	n, err := strconv.Atoi(input)
	if err != nil {
		return 0, false
	}
	return clampInt(n-1, 0, a.pageCount-1), true
}

// commandHandlers run the built-in : commands, given their arguments; a
// test keeps them in step with the command specs. It is filled in init
// because handlers run commands and actions themselves.
var commandHandlers map[string]func(a *App, args string)

// commandAliases are short names of commands.
var commandAliases = map[string]string{
	"q": "quit", "q!": "quit!", "qa": "quitall", "qa!": "quitall!", "p": "page", "w": "write", "w!": "write!",
	"wa": "writeall", "wqa": "wqall", "xa": "wqall",
	"tabe": "tabnew", "tabedit": "tabnew", "tabn": "tabnext", "tabp": "tabprevious", "tabN": "tabprevious",
	"tabNext": "tabprevious", "tabfir": "tabfirst", "tabr": "tabfirst", "tabrewind": "tabfirst", "tabl": "tablast",
	"tabc": "tabclose", "tabc!": "tabclose!", "tabo": "tabonly", "tabo!": "tabonly!", "tabm": "tabmove",
}

func init() {
	commandHandlers = map[string]func(*App, string){
		// :q closes the tab, and the window with its last tab, as in Vim.
		"quit":    func(a *App, _ string) { a.closeTab(a.userTabIndex(), false, ":q") },
		"quit!":   func(a *App, _ string) { a.closeTab(a.userTabIndex(), true, ":q!") },
		"quitall": func(a *App, _ string) { a.windowGroup().quitAll(":qa") },
		"quitall!": func(a *App, _ string) {
			for _, w := range a.windowGroup().windows {
				w.quit = true
			}
		},
		"write":       func(a *App, args string) { a.writeDocument(args, false) },
		"write!":      func(a *App, args string) { a.writeDocument(args, true) },
		"writeall":    func(a *App, _ string) { a.writeAll() },
		"wqall":       func(a *App, _ string) { a.writeAll(); a.windowGroup().quitAll(":wqa") },
		"tabnew":      (*App).runTabNewCommand,
		"tabnext":     func(a *App, args string) { a.runTabGotoCommand(args, 1) },
		"tabprevious": func(a *App, args string) { a.runTabGotoCommand(args, -1) },
		"tabfirst":    func(a *App, _ string) { a.showTab(0) },
		"tablast":     func(a *App, _ string) { a.showTab(len(a.userTabs()) - 1) },
		"tabclose":    func(a *App, args string) { a.runTabCloseCommand(args, false) },
		"tabclose!":   func(a *App, args string) { a.runTabCloseCommand(args, true) },
		"tabonly":     func(a *App, _ string) { a.closeOtherTabs(false) },
		"tabonly!":    func(a *App, _ string) { a.closeOtherTabs(true) },
		"tabmove":     (*App).runTabMoveCommand,
		"tabdo":       (*App).tabDo,
		"tabs":        func(a *App, _ string) { a.toggleTabsMenu() },
		"wq": func(a *App, args string) {
			a.writeDocument(args, false)
			if task := a.remoteTask; task != nil && task.kind == remoteSave {
				task.quitAfter = true // once it is on the remote host
				return
			}
			if !a.unsaved {
				a.closeTab(a.userTabIndex(), true, ":wq")
			}
		},
		"print":     (*App).printDocument,
		"undo":      func(a *App, _ string) { a.undoEdit(false) },
		"redo":      func(a *App, _ string) { a.undoEdit(true) },
		"annotate":  (*App).annotate,
		"highlight": func(a *App, args string) { a.annotate(strings.TrimSpace("highlight " + args)) },
		"page":      withArgument("usage: :page <n>", (*App).gotoPageInput),
		"set":       (*App).runSet,
		"mode":      withArgument("usage: :mode continuous|single", func(a *App, mode string) { a.SetRenderMode(mode) }),
		"colors": withArgument("usage: :colors normal|alt", func(a *App, colors string) {
			a.setAltColors(strings.EqualFold(colors, "alt"))
		}),
		"fit":           withArgument("usage: :fit width|height|page|manual", func(a *App, mode string) { a.SetFitMode(mode) }),
		"rotate":        (*App).runRotateCommand,
		"zoom":          (*App).runZoomCommand,
		"reload-config": func(a *App, _ string) { a.reloadConfig() },
		"keybinds":      func(a *App, _ string) { a.toggleKeybindMenu() },
		"options":       func(a *App, _ string) { a.toggleOptions() },
		"theme": func(a *App, name string) {
			if name == "" {
				a.showThemePicker()
				return
			}
			a.chooseTheme(name)
		},
		"matches": func(a *App, _ string) { a.showSearchMatches() },
		"search":  func(a *App, query string) { a.startSearch(query, searchModeForward) },
		"open": func(a *App, path string) {
			if path == "" {
				a.message = "usage: :open <filename>"
			} else if err := a.Open(unescapeCommandArg(path)); err != nil {
				a.message = err.Error()
			}
		},
		"open_file_picker": func(a *App, _ string) { a.runAction("open_file_picker") },
		"recent":           func(a *App, _ string) { a.showRecentFiles() },
		"jumps":            func(a *App, _ string) { a.showJumps() },
		"lua":              (*App).runLuaCommand,
		"help":             func(a *App, _ string) { a.toggleHelp() },
		"version":          func(a *App, _ string) { a.message = "onon " + config.Version },
		"check-updates":    (*App).checkUpdates,
		"install-update":   (*App).startUpdate,
	}
	for name, action := range actionCommands {
		commandHandlers[name] = func(a *App, _ string) { a.runAction(action) }
	}
	for name, toggle := range toggleCommands {
		commandHandlers[name] = func(a *App, args string) { a.runToggleCommand(name, toggle, args) }
	}
}

// withArgument adapts a command taking one argument, its first word,
// showing usage when there is none.
func withArgument(usage string, run func(a *App, arg string)) func(*App, string) {
	return func(a *App, args string) {
		arg, _, _ := strings.Cut(args, " ")
		if arg == "" {
			a.message = usage
			return
		}
		run(a, arg)
	}
}

func (a *App) runCommand(input string) {
	command := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(input), ":"))
	if _, err := strconv.Atoi(command); err == nil {
		a.gotoPageInput(command)
		return
	}
	name, args, _ := strings.Cut(command, " ")
	if name == "" {
		return
	}
	args = strings.TrimSpace(args)
	if alias, ok := commandAliases[name]; ok {
		name = alias
	}
	if run, ok := commandHandlers[name]; ok {
		run(a, args)
		return
	}
	if a.runtime != nil {
		if handled, err := a.runtime.RunPluginCommand(name, args); handled {
			if err != nil {
				a.message = err.Error()
			}
			a.applyRuntimeChanges("command")
			return
		}
	}
	a.message = "unknown command: " + name
}

func (a *App) runLuaCommand(code string) {
	if a.runtime == nil {
		a.message = "no Lua runtime"
		return
	}
	dirty, err := a.runtime.Eval(code)
	if err != nil {
		a.message = err.Error()
		return
	}
	if dirty {
		a.applyRuntimeChanges("command")
	}
}

func unescapeCommandArg(arg string) string {
	if !strings.Contains(arg, `\`) {
		return arg
	}
	var b strings.Builder
	b.Grow(len(arg))
	for i := 0; i < len(arg); i++ {
		if arg[i] == '\\' && i+1 < len(arg) && (arg[i+1] == ' ' || arg[i+1] == '\\') {
			b.WriteByte(arg[i+1])
			i++
			continue
		}
		b.WriteByte(arg[i])
	}
	return b.String()
}
