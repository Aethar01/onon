package actions

import (
	"testing"

	"onon/internal/keys"
)

func TestClipboardDefaultBindings(t *testing.T) {
	bindings := DefaultBindingsFor("linux")
	if got := bindings["<C-c>"]; got != "copy" {
		t.Fatalf("expected Ctrl+C copy default, got %q", got)
	}
	if got := bindings["insert <C-x>"]; got != "cut" {
		t.Fatalf("expected Ctrl+X cut default, got %q", got)
	}
	if got := bindings["insert <C-v>"]; got != "paste" {
		t.Fatalf("expected Ctrl+V paste default, got %q", got)
	}
	for _, key := range []string{"<D-c>", "<D-x>", "<D-v>"} {
		if _, ok := bindings[key]; ok {
			t.Fatalf("did not expect %s as a default binding on Linux", key)
		}
	}
}

func TestKeysAreForTheModeTheirActionWorksIn(t *testing.T) {
	bindings := DefaultBindingsFor("darwin")
	for name, want := range map[string]string{
		"visual w": "next_word", "w": "", "visual <C-v>": "select_block", "insert <C-v>": "paste", "<C-v>": "",
		"insert <D-v>": "paste", "<D-v>": "", "visual o": "swap_ends", "o": "outline", "y": "copy", "<CR>": "confirm",
	} {
		if got := bindings[name]; got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
}

func TestDesktopKeysOnWindowsAndLinux(t *testing.T) {
	for _, goos := range []string{"windows", "linux"} {
		bindings := DefaultBindingsFor(goos)
		for key, want := range map[string]string{"<C-z>": "undo", "<C-y>": "redo", "<F11>": "toggle_fullscreen", "<C-o>": "jump_backward"} {
			if got := bindings[key]; got != want {
				t.Errorf("%s binds %s to %q, want %q", goos, key, got, want)
			}
		}
	}
	if _, ok := DefaultBindingsFor("darwin")["<C-z>"]; ok {
		t.Error("macOS binds Ctrl-Z, which is Cmd-Z there")
	}
}

func TestMacOSKeysAddToTheDefaults(t *testing.T) {
	bindings := DefaultBindingsFor("darwin")
	for key, want := range map[string]string{"<D-c>": "copy", "<C-c>": "copy", "<D-z>": "undo", "u": "undo"} {
		if got := bindings[key]; got != want {
			t.Errorf("macOS binds %s to %q, want %q", key, got, want)
		}
	}
}

func TestPlatformKeysAreTheirOwn(t *testing.T) {
	common := DefaultBindingsFor("")
	for _, platform := range Platforms() {
		seen := map[string]string{}
		for name, own := range platform.Keys {
			if !IsBuiltin(name) {
				t.Errorf("%s binds keys to unknown action %q", platform.Name, name)
			}
			for _, key := range own {
				key := keys.BindingName(ModeOf(name), key)
				if other, ok := common[key]; ok {
					t.Errorf("%s binds %s to %s, over the default %s", platform.Name, key, name, other)
				}
				if other, ok := seen[key]; ok {
					t.Errorf("%s binds %s to both %s and %s", platform.Name, key, other, name)
				}
				seen[key] = name
			}
		}
	}
}
