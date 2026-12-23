package config

import (
	"fmt"
	"log"
	"sort"

	"onon/internal/actions"
	"onon/internal/keys"
)

// Keybindings changed in the viewer are kept in the session database, each
// under its keys.BindingName with the action it runs, or with "" when it was
// unbound. They apply over the defaults before config.lua runs, so the
// configuration still has the last word.

// SetKeyBinding binds the binding named name to action, and keeps it.
func (r *Runtime) SetKeyBinding(name, action string) error {
	if !r.actionExists(action) {
		return fmt.Errorf("cannot persist unknown action %q", action)
	}
	name, err := normalizeBinding(name)
	if err != nil {
		return err
	}
	mode, key := keys.SplitBinding(name)
	if err := r.setKeyBinding(mode, key, action); err != nil {
		return err
	}
	return storeKeyBindings(map[string]string{name: action})
}

func normalizeBinding(name string) (string, error) {
	return keys.NewBinding(keys.SplitBinding(name))
}

// RebindKey is SetKeyBinding in place of the binding named old.
func (r *Runtime) RebindKey(old, name, action string) error {
	if !r.actionExists(action) {
		return fmt.Errorf("cannot persist unknown action %q", action)
	}
	old, err := normalizeBinding(old)
	if err != nil {
		return err
	}
	name, err = normalizeBinding(name)
	if err != nil {
		return err
	}
	// The new one first, so that a key that cannot be bound leaves the old.
	mode, key := keys.SplitBinding(name)
	if err := r.setKeyBinding(mode, key, action); err != nil {
		return err
	}
	if old == name {
		return storeKeyBindings(map[string]string{name: action})
	}
	if err := r.unbindKey(keys.SplitBinding(old)); err != nil {
		return err
	}
	return storeKeyBindings(map[string]string{old: "", name: action})
}

// UnbindKey unbinds the binding named name, and keeps it so.
func (r *Runtime) UnbindKey(name string) error {
	name, err := normalizeBinding(name)
	if err != nil {
		return err
	}
	if err := r.unbindKey(keys.SplitBinding(name)); err != nil {
		return err
	}
	return storeKeyBindings(map[string]string{name: ""})
}

// applyStoredKeyBindings applies the keybindings changed in the viewer.
// One a newer or older version cannot read is dropped, so it cannot stop
// onon from starting. They are not essential, so a database that cannot
// be read leaves the defaults rather than failing.
func (r *Runtime) applyStoredKeyBindings() {
	r.importAutogen()
	stored, err := storedKeyBindings()
	if err != nil {
		log.Printf("stored keybindings: %v", err)
		return
	}
	names := make([]string, 0, len(stored))
	for key := range stored {
		names = append(names, key)
	}
	sort.Strings(names)
	var invalid []string
	for _, key := range names {
		mode, sequence := keys.SplitBinding(key)
		var err error
		if action := stored[key]; action == "" {
			err = r.unbindKey(mode, sequence)
		} else {
			err = r.setKeyBinding(mode, sequence, action)
		}
		if err != nil {
			log.Printf("stored keybindings: dropping %q: %v", key, err)
			invalid = append(invalid, key)
		}
	}
	if err := deleteStoredKeyBindings(invalid); err != nil {
		log.Printf("stored keybindings: %v", err)
	}
}

func Actions() []string {
	return actions.Names()
}
