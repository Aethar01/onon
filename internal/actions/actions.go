package actions

import "onon/internal/keys"

type Action struct {
	Name      string
	Countable bool
	Keys      []string
	// Mode is the one its keys are for, of the keys package's, for an action
	// that does nothing in the others, and "" for every one.
	Mode string
}

var registry = []Action{
	{Name: "next_page", Countable: true, Keys: []string{"J", "<PgDn>"}},
	{Name: "prev_page", Countable: true, Keys: []string{"K", "<PgUp>"}},
	{Name: "scroll_down", Countable: true, Keys: []string{"j", "<Down>"}},
	{Name: "scroll_up", Countable: true, Keys: []string{"k", "<Up>"}},
	{Name: "half_page_down", Countable: true, Keys: []string{"<C-d>"}},
	{Name: "half_page_up", Countable: true, Keys: []string{"<C-u>"}},
	{Name: "scroll_left", Countable: true, Keys: []string{"h", "<Left>"}},
	{Name: "scroll_right", Countable: true, Keys: []string{"l", "<Right>"}},
	{Name: "next_spread", Countable: true},
	{Name: "prev_spread", Countable: true},
	{Name: "first_page", Keys: []string{"gg"}},
	{Name: "last_page", Keys: []string{"G"}},
	{Name: "command_mode", Keys: []string{":"}},
	{Name: "search_prompt", Keys: []string{"/"}},
	{Name: "search_prompt_backward", Keys: []string{"?"}},
	{Name: "search_next", Countable: true, Keys: []string{"n"}},
	{Name: "search_prev", Countable: true, Keys: []string{"N"}},
	{Name: "toggle_dual_page", Keys: []string{"d"}},
	{Name: "toggle_render_mode", Keys: []string{"m"}},
	{Name: "toggle_alt_colors", Keys: []string{"<C-r>"}},
	{Name: "toggle_first_page_offset", Keys: []string{"co"}},
	{Name: "toggle_trim_margins", Keys: []string{"ct"}},
	{Name: "toggle_status_bar", Keys: []string{"<C-n>"}},
	{Name: "toggle_fullscreen", Keys: []string{"F"}},
	{Name: "presentation", Keys: []string{"<F5>"}},
	{Name: "follow_link", Keys: []string{"f"}},
	{Name: "outline", Keys: []string{"o"}},
	{Name: "overview", Keys: []string{"O"}},
	{Name: "confirm", Keys: []string{"<CR>"}},
	{Name: "new_line", Mode: keys.Insert, Keys: []string{"<S-CR>"}},
	{Name: "expand_prompt", Mode: keys.Insert},
	{Name: "edit_in_editor", Mode: keys.Insert, Keys: []string{"<C-g>"}},
	{Name: "zoom_in", Countable: true, Keys: []string{"+", "="}},
	{Name: "zoom_out", Countable: true, Keys: []string{"-"}},
	{Name: "reset_zoom", Keys: []string{"0"}},
	{Name: "fit_width", Keys: []string{"a"}},
	{Name: "fit_page", Keys: []string{"s"}},
	{Name: "fit_height", Keys: []string{"S"}},
	{Name: "reload_config", Keys: []string{"<C-S-r>"}},
	{Name: "open_config"},
	{Name: "install_update", Keys: []string{"gu"}},
	{Name: "rotate_cw", Countable: true, Keys: []string{"r"}},
	{Name: "rotate_ccw", Countable: true, Keys: []string{"R"}},
	{Name: "goto_page", Keys: []string{"g"}}, // the page counted
	{Name: "goto_page_prompt", Keys: []string{"<C-g>"}},
	{Name: "clear_search"},
	{Name: "select_text", Keys: []string{"v"}},
	{Name: "select_lines", Keys: []string{"V"}},
	{Name: "select_block", Mode: keys.Visual, Keys: []string{"<C-v>"}},
	{Name: "next_word", Mode: keys.Visual, Countable: true, Keys: []string{"w"}},
	{Name: "prev_word", Mode: keys.Visual, Countable: true, Keys: []string{"b"}},
	{Name: "word_end", Mode: keys.Visual, Countable: true, Keys: []string{"e"}},
	{Name: "line_start", Mode: keys.Visual, Keys: []string{"^", "0"}},
	{Name: "line_end", Mode: keys.Visual, Keys: []string{"$"}},
	{Name: "next_paragraph", Mode: keys.Visual, Countable: true, Keys: []string{"}"}},
	{Name: "prev_paragraph", Mode: keys.Visual, Countable: true, Keys: []string{"{"}},
	{Name: "swap_ends", Mode: keys.Visual, Keys: []string{"o"}},
	{Name: "highlight_selection", Keys: []string{"H"}},
	{Name: "annotate", Keys: []string{"i"}},
	{Name: "add_note", Keys: []string{"gn"}},
	{Name: "annotations", Keys: []string{"ga"}},
	{Name: "next_annotation", Countable: true, Keys: []string{"]"}},
	{Name: "prev_annotation", Countable: true, Keys: []string{"["}},
	{Name: "undo", Countable: true, Keys: []string{"u"}},
	{Name: "redo", Countable: true, Keys: []string{"U"}},
	{Name: "delete_annotation", Keys: []string{"x"}},
	{Name: "search_matches", Keys: []string{"gm"}},
	{Name: "show_completion", Mode: keys.Insert, Keys: []string{"<Tab>"}},
	{Name: "next_completion", Mode: keys.Insert},
	{Name: "prev_completion", Mode: keys.Insert, Keys: []string{"<S-Tab>"}},
	{Name: "copy", Keys: []string{"y", "<C-c>"}},
	{Name: "cut", Mode: keys.Insert, Keys: []string{"<C-x>"}},
	{Name: "paste", Mode: keys.Insert, Keys: []string{"<C-v>"}},
	{Name: "close", Keys: []string{"<Esc>"}},
	{Name: "jump_forward", Countable: true, Keys: []string{"<C-i>"}},
	{Name: "jump_backward", Countable: true, Keys: []string{"<C-o>"}},
	{Name: "set_mark", Keys: []string{"\""}},
	{Name: "jump_mark", Keys: []string{"'"}},
	{Name: "open_file_picker", Keys: []string{"<C-S-o>"}},
	{Name: "show_recent_files", Keys: []string{"gr"}},
	{Name: "save", Keys: []string{"<C-s>"}},
	{Name: "print", Keys: []string{"<C-p>"}},
	{Name: "help", Keys: []string{"<F1>", "g?"}},
	{Name: "keybinds"},
	{Name: "options_menu"}, // not options, which is onon.options in Lua
	{Name: "pan", Keys: []string{"<Space>"}},
	{Name: "autoscroll"},
	{Name: "next_tab", Countable: true, Keys: []string{"gt", "<C-Tab>", "<C-PgDn>"}},
	{Name: "prev_tab", Countable: true, Keys: []string{"gT", "<C-S-Tab>", "<C-PgUp>"}},
	{Name: "new_tab", Countable: true},
	{Name: "close_tab", Countable: true},
	{Name: "tabs_menu"}, // not tabs, which is onon.tabs in Lua
	{Name: "toggle_tab_bar"},
	{Name: "quit", Keys: []string{"q"}},
}

var byName = func() map[string]Action {
	m := make(map[string]Action, len(registry))
	for _, action := range registry {
		m[action.Name] = action
	}
	return m
}()

func All() []Action {
	return append([]Action(nil), registry...)
}

func Names() []string {
	names := make([]string, 0, len(registry))
	for _, action := range registry {
		names = append(names, action.Name)
	}
	return names
}

func IsBuiltin(name string) bool {
	_, ok := byName[name]
	return ok
}

func IsCountable(name string) bool {
	action, ok := byName[name]
	return ok && action.Countable
}

// ModeOf is the mode the keys of the action name are for, or "" for every one.
func ModeOf(name string) string { return byName[name].Mode }
