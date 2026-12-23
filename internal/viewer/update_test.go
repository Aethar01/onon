package viewer

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"onon/internal/config"
	"onon/internal/update"
)

type fakeStaged struct {
	err                  error
	installed, discarded int
}

func (s *fakeStaged) Install(context.Context) error { s.installed++; return s.err }
func (s *fakeStaged) Discard()                      { s.discarded++ }

// setUpdate has :install-update find 1.1.0, and prepare staged or fail with err.
func setUpdate(t *testing.T, staged *fakeStaged, err error) {
	t.Helper()
	for _, name := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(name, t.TempDir())
	}
	setUpdateGlobals(t, update.Info{Current: "1.0.0", Latest: "1.1.0", Available: true}, nil)
	previousCan, previousPrepare, previousOthers := canInstallUpdate, prepareUpdate, otherWindows
	t.Cleanup(func() {
		canInstallUpdate, prepareUpdate, otherWindows = previousCan, previousPrepare, previousOthers
	})
	canInstallUpdate = func(update.Info) bool { return true }
	otherWindows = func() int { return 0 }
	prepareUpdate = func(_ context.Context, progress func(string, int)) (stagedUpdate, error) {
		progress("1.1.0", 40)
		if err != nil {
			return nil, err
		}
		return staged, nil
	}
}

// pollUntil polls the update until done.
func pollUntil(t *testing.T, app *App, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("the update stopped at %q", app.message)
		}
		app.pollUpdate()
		time.Sleep(time.Millisecond)
	}
}

func readyUpdate(t *testing.T) *App {
	t.Helper()
	app := testLayoutApp(1)
	app.runCommand(":install-update")
	if app.message != "checking for updates" {
		t.Fatalf("got %q while checking", app.message)
	}
	pollUntil(t, app, func() bool { return app.mode == modePrompt })
	if want := "onon 1.1.0 is ready, restart into it? [Y/n]"; app.promptState.label != want {
		t.Fatalf("asked %q, want %q", app.promptState.label, want)
	}
	return app
}

func TestUpdateInstallsAndQuitsForTheNewVersion(t *testing.T) {
	staged := &fakeStaged{}
	setUpdate(t, staged, nil)
	app := readyUpdate(t)
	app.launchArgs = []string{"-no-plugins=true"}
	app.docPath = "/a.pdf"
	app.answerPrompt("")
	pollUntil(t, app, func() bool { return app.quit })
	if staged.installed != 1 || staged.discarded != 0 {
		t.Fatalf("got %+v", staged)
	}
	got, ok := update.TakeResume()
	want := update.Resume{Args: app.launchArgs, Windows: []config.WindowTabs{{Paths: []string{"/a.pdf"}}}}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("left %+v, %v, want %+v", got, ok, want)
	}
}

func TestUpdateCanWait(t *testing.T) {
	staged := &fakeStaged{}
	setUpdate(t, staged, nil)
	app := readyUpdate(t)
	app.answerPrompt("n")
	app.setMode(modeNormal)
	if staged.installed != 0 || app.quit {
		t.Fatal("installed though the answer was no")
	}
	app.runCommand(":install-update") // which need not download it again
	if app.mode != modePrompt {
		t.Fatalf("did not ask again: %q", app.message)
	}
	app.windowGroup().update.discard()
	if staged.discarded != 1 {
		t.Fatalf("discarded %d times on closing", staged.discarded)
	}
}

func TestUpdateKeepsUnsavedEdits(t *testing.T) {
	staged := &fakeStaged{}
	setUpdate(t, staged, nil)
	app := readyUpdate(t)
	app.unsaved = true
	app.answerPrompt("y")
	if staged.installed != 0 || app.quit || !strings.Contains(app.message, "unsaved changes") {
		t.Fatalf("installed %d times, quit %v, said %q", staged.installed, app.quit, app.message)
	}
}

func TestUpdateWaitsForOtherProcesses(t *testing.T) {
	staged := &fakeStaged{}
	setUpdate(t, staged, nil)
	otherWindows = func() int { return 2 }
	app := readyUpdate(t)
	app.answerPrompt("y")
	if want := "close the 2 other onon windows first, then :install-update"; staged.installed != 0 || app.message != want {
		t.Fatalf("installed %d times, said %q", staged.installed, app.message)
	}
}

func TestUpdateReportsFailures(t *testing.T) {
	setUpdate(t, nil, errors.New("offline"))
	app := testLayoutApp(1)
	app.runCommand(":install-update")
	pollUntil(t, app, func() bool { return app.windowGroup().update == nil })
	if app.message != "update failed: offline" {
		t.Fatalf("got %q", app.message)
	}

	staged := &fakeStaged{err: errors.New("declined")}
	setUpdate(t, staged, nil)
	app = readyUpdate(t)
	app.answerPrompt("y")
	pollUntil(t, app, func() bool { return app.windowGroup().update == nil })
	if app.message != "update failed: declined" || app.quit || staged.discarded != 1 {
		t.Fatalf("got %q, quit %v, %+v", app.message, app.quit, staged)
	}
}

func TestUpdateLeavesPackagesToTheirManager(t *testing.T) {
	setUpdate(t, nil, nil)
	setUpdateGlobals(t, update.Info{Current: "1.0.0", Latest: "1.1.0", Available: true, Method: "homebrew"}, nil)
	canInstallUpdate = update.Installable
	app := testLayoutApp(1)
	app.runCommand(":install-update")
	pollUntil(t, app, func() bool { return app.windowGroup().update == nil })
	if want := "onon 1.1.0 is available: update it with brew upgrade onon"; app.message != want {
		t.Fatalf("got %q, want %q", app.message, want)
	}
}

func TestCheckUpdatesOffersToUpdate(t *testing.T) {
	setUpdate(t, &fakeStaged{}, nil)
	app := runUpdateCheck(t)
	if want := "onon 1.1.0 is available, update to it? [Y/n]"; app.promptState.label != want {
		t.Fatalf("asked %q, want %q", app.promptState.label, want)
	}
	app.answerPrompt("")
	if app.windowGroup().update == nil {
		t.Fatal("did not start the update")
	}
	app.setMode(modeNormal)
	pollUntil(t, app, func() bool { return app.mode == modePrompt })
}

func TestCheckOnStartOnlySpeaksOfUpdates(t *testing.T) {
	setUpdate(t, nil, nil)
	previous := updateCheckDue
	t.Cleanup(func() { updateCheckDue = previous })
	due, keys := true, config.Default().KeyBindings
	updateCheckDue = func() bool { return due }
	start := func(on bool) string {
		app := testLayoutApp(1)
		app.config.CheckUpdates = on
		app.config.KeyBindings = keys
		app.message = ""
		app.checkUpdatesOnStart()
		pollUntil(t, app, func() bool { app.pollUpdateCheck(); return app.updateResult == nil })
		if app.mode != modeNormal {
			t.Error("asked something as onon started")
		}
		return app.message
	}
	if got := start(false); got != "" {
		t.Errorf("checked though it is off: %q", got)
	}
	if got, want := start(true), "onon 1.1.0 is available: gu to install"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	keys = nil
	if got, want := start(true), "onon 1.1.0 is available: :install-update to install"; got != want {
		t.Errorf("with no key bound, got %q, want %q", got, want)
	}
	due = false
	if got := start(true); got != "" {
		t.Errorf("checked again within a day: %q", got)
	}
	due = true
	setUpdateGlobals(t, update.Info{Current: "1.0.0"}, errors.New("offline"))
	if got := start(true); got != "" {
		t.Errorf("complained of being offline: %q", got)
	}
}
