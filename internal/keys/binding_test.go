package keys

import "testing"

func TestBindingNames(t *testing.T) {
	for _, tt := range []struct{ mode, key, name, label string }{
		{"", "<c-G>", "<C-g>", "<C-g>"},
		{"", "g g", "g<Space>g", "g<Space>g"},
		{Insert, "<c-G>", "insert <C-g>", "<C-g> (insert)"},
		{"n", "gg", "normal gg", "gg (normal)"},
		{"v", "gg", "visual gg", "gg (visual)"},
	} {
		name, err := NewBinding(tt.mode, tt.key)
		if err != nil || name != tt.name || BindingLabel(name) != tt.label {
			t.Errorf("NewBinding(%q, %q) = %q, %v, label %q", tt.mode, tt.key, name, err, BindingLabel(name))
		}
		if again, err := NewBinding(SplitBinding(name)); err != nil || again != name {
			t.Errorf("%q comes back as %q, %v", name, again, err)
		}
	}
	if _, err := NewBinding("sleeping", "a"); err == nil {
		t.Error("an unknown mode was taken")
	}
}

func TestKeysThatType(t *testing.T) {
	for key, want := range map[string]bool{"a": true, "<Space>": true, "<A-a>": true, "<C-a>": false, "<C-A-a>": false, "<D-a>": false, "<CR>": false, "<S-CR>": false, "<A-Left>": false} {
		seq, err := ParseSequence(key)
		if err != nil || seq[0].Types() != want {
			t.Errorf("%s types: %t, %v", key, seq[0].Types(), err)
		}
	}
}
