package viewer

import (
	"testing"
	"time"

	"onon/internal/config"
)

func TestPromptBoxComesAndGoesAsViewsDo(t *testing.T) {
	app := benchUIApp(t)
	setMotion(t, app, config.MotionPanel, "fade rise 100ms linear")
	frame := func() {
		t.Helper()
		app.beginMotionFrame()
		if err := app.drawFloatingPrompt(app.renderer); err != nil {
			t.Fatal(err)
		}
	}
	m := &app.motion
	// later has key played for long enough to be over.
	later := func(key string) {
		t.Helper()
		p := m.plays[tweenKey{kind: key}]
		if p == nil {
			t.Fatalf("%s is not played", key)
		}
		p.Start = p.Start.Add(-time.Second)
	}
	note := func() { app.ask(promptState{label: "Note", lines: true}, "one\ntwo") }

	note()
	frame()
	if !m.animating {
		t.Fatal("the box does not come in")
	}
	later("prompt in")
	if frame(); m.animating {
		t.Fatal("the box is still coming in")
	}

	app.closeActiveUI()
	if frame(); !m.animating || m.closingPrompt == nil {
		t.Fatal("the box closed at once")
	}
	if app.mode != modeNormal || app.input.Value != "" || m.closingPrompt.input.Value != "one\ntwo" {
		t.Fatalf("drawing it left mode %v with %q, and keeps %q", app.mode, app.input.Value, m.closingPrompt.input.Value)
	}
	later("prompt out")
	if frame(); m.animating || m.closingPrompt != nil {
		t.Fatal("the box never goes")
	}
	// Closed as a frame is begun, it goes too.
	note()
	frame()
	app.beginMotionFrame()
	app.closePrompt()
	if err := app.drawFloatingPrompt(app.renderer); err != nil || m.closingPrompt == nil {
		t.Fatalf("closed part way through a frame, the box went at once: %v", err)
	}
	later("prompt out")
	frame()

	// One question after another stays in the box.
	note()
	frame()
	later("prompt in")
	frame()
	app.closePrompt()
	note()
	if frame(); m.animating || m.closingPrompt != nil {
		t.Fatal("the box went and came back for the next question")
	}
	// Back in the bar, the box goes.
	app.input.Set("one")
	app.expandPrompt()
	if frame(); m.closingPrompt == nil || !app.promptInBar() {
		t.Fatal("the box closed at once as the prompt went back in the bar")
	}
	app.closePrompt()
	later("prompt out")
	frame()

	// One never drawn has nothing to go.
	note()
	app.closePrompt()
	if frame(); m.closingPrompt != nil {
		t.Fatal("a box never seen is drawn going")
	}
	setMotion(t, app, config.MotionPanel, "none")
	note()
	frame()
	app.closePrompt()
	if frame(); m.closingPrompt != nil {
		t.Fatal("without motion, the box does not go at once")
	}
}
