package viewer

import (
	"maps"
	"strings"
	"time"

	"onon/internal/keys"
)

func (a *App) pushToken(token string) {
	a.sequence = append(a.sequence, token)
	a.sequenceAt = time.Now()
	a.wakeAfter(time.Duration(a.config.SequenceTimeoutMS) * time.Millisecond)
	for len(a.sequence) > 0 {
		joined := strings.Join(a.sequence, "")
		cmd, exact := a.boundAction(joined)
		prefix := a.hasPrefix(joined)
		if exact && !prefix {
			a.sequence = nil
			a.runAction(cmd)
			return
		}
		if exact && prefix {
			return
		}
		if prefix {
			return
		}
		if len(a.sequence) == 1 {
			a.sequence = nil
			return
		}
		a.sequence = a.sequence[1:]
	}
}

func (a *App) expireSequence() {
	if len(a.sequence) == 0 {
		return
	}
	if time.Since(a.sequenceAt) < time.Duration(a.config.SequenceTimeoutMS)*time.Millisecond {
		return
	}
	joined := strings.Join(a.sequence, "")
	if cmd, ok := a.boundAction(joined); ok {
		a.sequence = nil
		a.runAction(cmd)
		return
	}
	a.sequence = nil
}

// setKeyBindings indexes key bindings, by their names, for dispatch.
func (a *App) setKeyBindings(bindings map[string]string) {
	a.sequenceLookup = maps.Clone(bindings)
	a.sequencePrefixes = map[string]struct{}{}
	for binding := range bindings {
		// The configuration stores only sequences that parse.
		mode, sequence := keys.SplitBinding(binding)
		seq, _ := keys.ParseSequence(sequence)
		for n := 1; n < len(seq); n++ {
			a.sequencePrefixes[keys.BindingName(mode, keys.Format(seq[:n]))] = struct{}{}
		}
	}
	a.updateMenuBar()
}

// keyMode is the mode the keys are used in now, one of keys.Modes.
func (a *App) keyMode() string {
	if a.mode != modeNormal {
		return keys.Insert
	}
	if view := a.keyView(); view != nil {
		if _, ok := a.uiEditTarget(); ok || view.searching {
			return keys.Insert
		}
		return keys.Normal
	}
	if a.caret != nil {
		return keys.Visual
	}
	return keys.Normal
}

// boundAction is the action sequence is bound to now: in the mode the keys are
// used in, or else in every one.
func (a *App) boundAction(sequence string) (string, bool) {
	if action, ok := a.sequenceLookup[keys.BindingName(a.keyMode(), sequence)]; ok {
		return action, true
	}
	action, ok := a.sequenceLookup[sequence]
	return action, ok
}

// boundTo reports whether sequence is bound to action now.
func (a *App) boundTo(sequence, action string) bool {
	bound, ok := a.boundAction(sequence)
	return ok && bound == action
}

// boundForInsert reports whether key has a binding for insert mode alone, which
// comes before what the key does to the text.
func (a *App) boundForInsert(key string) bool {
	_, ok := a.sequenceLookup[keys.BindingName(keys.Insert, key)]
	return ok
}

// hasPrefix reports whether a longer sequence bound now starts with joined.
func (a *App) hasPrefix(joined string) bool {
	if _, ok := a.sequencePrefixes[keys.BindingName(a.keyMode(), joined)]; ok {
		return true
	}
	_, ok := a.sequencePrefixes[joined]
	return ok
}

func (a *App) runAction(action string) {
	// The overview and presentation modes reinterpret actions only while
	// they have the keyboard, not while a prompt or menu opened over them.
	inFront := a.mode == modeNormal && a.activeModalUIView() == nil
	if inFront && a.overview != nil && a.runOverviewAction(action) {
		return
	}
	if inFront && a.presentation != nil && a.runPresentationAction(action) {
		return
	}
	if inFront && a.caret != nil && a.runCaretAction(action) {
		return
	}
	if handled, dirty, err := a.runtime.RunAction(action); handled {
		if err != nil {
			a.message = err.Error()
			return
		}
		if dirty {
			a.applyRuntimeChanges("action")
		}
		return
	}
	if err := a.runBuiltinAction(action); err != nil {
		a.message = err.Error()
	}
}

func (a *App) runActionFrom(source smoothInputSource, action string) {
	previous := a.inputSource
	a.inputSource = source
	defer func() { a.inputSource = previous }()
	a.runAction(action)
}

func (a *App) runMouseBinding(event string) bool {
	if action, ok := a.mouseBindings[event]; ok {
		source := a.inputSource
		if source == smoothInputSourceUnset {
			source = smoothInputSourceMouse
		}
		a.runActionFrom(source, action)
		return true
	}
	return false
}
