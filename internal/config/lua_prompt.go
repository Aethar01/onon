package config

import (
	lua "github.com/yuin/gopher-lua"
)

// Prompt is a question Lua asks in onon's prompt.
type Prompt struct {
	Label, Text string
	Lines       bool // the answer may be of more than one line
	Secret      bool // it is hidden as it is typed
	// Generation is of the Lua that asked; Answer calls it back with what
	// was typed, ok being false when the prompt was closed instead.
	Generation int
	Answer     func(text string, ok bool) error
}

// luaPrompt asks a question in onon's prompt, as notes and form fields are
// typed in: the status bar, or a box where the `prompts` option places
// `prompt`.
//
// # Parameters
//
//   - spec: A table of `label`, what is asked for, which is required; `text`,
//     what is there to start with; `lines`, true to take more than one line,
//     with `new_line` or an editor, as in a note; and `secret`, true to hide
//     what is typed.
//   - callback: Receives the text typed, exactly as typed, once `confirm`
//     (Enter) is pressed, or nil if the prompt is closed instead.
//
// # Returns
//
// Nothing. A prompt already open is closed for it, but menus stay open under
// it, and it may be asked from either callback to ask one thing after another.
//
// # Errors
//
// Raises an error without a label or a callback, or before the viewer has
// started.
//
// # Example
//
//	onon.bind("gp", function()
//	  onon.prompt({ label = "Page" }, function(text)
//	    if text then onon.page(tonumber(text)) end
//	  end)
//	end)
func luaPrompt(rt *Runtime) lua.LGFunction {
	return func(L *lua.LState) int {
		spec, callback := L.CheckTable(1), L.CheckFunction(2)
		text := func(name string) string {
			switch value := spec.RawGetString(name).(type) {
			case *lua.LNilType:
				return ""
			case lua.LString, lua.LNumber:
				return value.String()
			}
			L.RaiseError("prompt: %s must be a string", name)
			return ""
		}
		prompt := Prompt{
			Label: text("label"), Text: text("text"),
			Lines:      lua.LVAsBool(spec.RawGetString("lines")),
			Secret:     lua.LVAsBool(spec.RawGetString("secret")),
			Generation: rt.pluginGeneration,
		}
		if prompt.Label == "" {
			L.RaiseError("prompt: label is required")
		}
		owner := rt.owningPluginID()
		prompt.Answer = func(text string, ok bool) error {
			if rt.state == nil || rt.pluginGeneration != prompt.Generation {
				return nil // reloaded since
			}
			var answer lua.LValue = lua.LNil
			if ok {
				answer = lua.LString(text)
			}
			return rt.callPluginLua(owner, lua.P{Fn: callback, NRet: 0, Protect: true}, answer)
		}
		if err := rt.callHost("prompt", func(host Host) error { return host.AskPrompt(prompt) }); err != nil {
			L.RaiseError("prompt: %v", err)
		}
		return 0
	}
}
