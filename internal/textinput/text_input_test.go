package textinput

import "testing"

func TestInputEditingKeepsRuneCursorPositions(t *testing.T) {
	in := Input{Value: "ab", Cursor: 1}
	in.InsertRune('界')
	if in.Value != "a界b" || in.Cursor != 2 {
		t.Fatalf("expected rune inserted at cursor, input=%q cursor=%d", in.Value, in.Cursor)
	}

	in.Move(10)
	if in.Cursor != 3 {
		t.Fatalf("expected cursor to clamp to rune length, got %d", in.Cursor)
	}
	in.Move(-2)
	if in.Cursor != 1 {
		t.Fatalf("expected cursor to move left by runes, got %d", in.Cursor)
	}

	in.Backspace()
	if in.Value != "界b" || in.Cursor != 0 {
		t.Fatalf("expected backspace to remove previous rune, input=%q cursor=%d", in.Value, in.Cursor)
	}

	in.Backspace()
	if in.Value != "界b" || in.Cursor != 0 {
		t.Fatalf("expected backspace at start to be a no-op, input=%q cursor=%d", in.Value, in.Cursor)
	}
}

func TestLineEdits(t *testing.T) {
	for _, tt := range []struct {
		name string
		edit func(*Input)
		at   int
		want string
	}{
		{"start", func(in *Input) { in.MoveToLineStart(false) }, 6, "one\n|two\nthree"},
		{"start of the first", func(in *Input) { in.MoveToLineStart(false) }, 3, "|one\ntwo\nthree"},
		{"end", func(in *Input) { in.MoveToLineEnd(false) }, 4, "one\ntwo|\nthree"},
		{"end of the last", func(in *Input) { in.MoveToLineEnd(false) }, 8, "one\ntwo\nthree|"},
		{"delete to the start", (*Input).DeleteToLineStart, 6, "one\n|o\nthree"},
		{"delete at the start", (*Input).DeleteToLineStart, 4, "one|two\nthree"},
		{"delete to the end", (*Input).DeleteToLineEnd, 5, "one\nt|\nthree"},
		{"delete at the end", (*Input).DeleteToLineEnd, 7, "one\ntwo|three"},
	} {
		var in Input
		in.Set("one\ntwo\nthree")
		in.SetCursor(tt.at, false)
		tt.edit(&in)
		left, right := SplitAtRune(in.Value, in.Cursor)
		if got := left + "|" + right; got != tt.want {
			t.Errorf("%s from %d: %q, want %q", tt.name, tt.at, got, tt.want)
		}
	}
}
