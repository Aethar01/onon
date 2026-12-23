package viewer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"onon/internal/config"
	"onon/internal/instance"
	"onon/internal/keys"
	"onon/internal/update"
)

// stagedUpdate is a newer onon ready to install, an *update.Staged.
type stagedUpdate interface {
	Install(context.Context) error
	Discard()
}

// otherWindows counts the windows of other onon processes; tests replace it.
var otherWindows = instance.OtherWindows

// appUpdate is an update of this process to a newer onon: checked for and
// downloaded in the background, then installed once the user says to
// restart.
type appUpdate struct {
	cancel  context.CancelFunc
	events  chan updateEvent
	version string
	staged  stagedUpdate // once downloaded
	busy    bool         // checking, downloading or installing
	// done closes when the work under way ends.
	done chan struct{}
}

// updateEvent is what an appUpdate's work reports to the event loop.
type updateEvent struct {
	version string
	percent int          // how much is downloaded
	check   *updateCheck // there is nothing to install, or it failed
	staged  stagedUpdate // it is downloaded
	// installed is whether an install ended, with err.
	installed bool
	err       error
}

// discard gives up an update that has not been installed, waiting a moment
// for its work to tidy up after itself.
func (u *appUpdate) discard() {
	if u == nil {
		return
	}
	u.cancel()
	select {
	case <-u.done:
	case <-time.After(5 * time.Second):
		return
	}
	for len(u.events) > 0 {
		if e := <-u.events; e.staged != nil {
			u.staged = e.staged
		}
	}
	u.discardStaged()
}

// updateKey is what to press to install an update: the key bound to that, or
// without one the command.
func (a *App) updateKey() string {
	if bound := a.actionKeys()["install_update"]; len(bound) > 0 {
		return keys.BindingLabel(bound[0])
	}
	return ":install-update"
}

// startUpdate installs the latest release, when this onon is an older one
// that can replace itself, and otherwise says what :check-updates does. It
// works in the background, and pollUpdate follows it.
func (a *App) startUpdate() {
	g := a.windowGroup()
	if u := g.update; u != nil {
		if u.busy {
			a.message = "already updating"
			return
		}
		a.offerRestart()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	u := &appUpdate{cancel: cancel, events: make(chan updateEvent, 4), busy: true, done: make(chan struct{})}
	g.update = u
	a.message = "checking for updates"
	send := func(e updateEvent) {
		select {
		case u.events <- e:
			a.wakeLoop()
		case <-ctx.Done():
			if e.staged != nil {
				e.staged.Discard()
			}
		}
	}
	go func() {
		defer close(u.done)
		info, err := checkForUpdates(ctx)
		if err != nil || !canInstallUpdate(info) {
			send(updateEvent{check: &updateCheck{info: info, err: err}})
			return
		}
		staged, err := prepareUpdate(ctx, func(version string, percent int) {
			send(updateEvent{version: version, percent: percent})
		})
		send(updateEvent{staged: staged, err: err})
	}()
}

// pollUpdate shows how the update goes, in the focused window.
func (a *App) pollUpdate() {
	g := a.windowGroup()
	if g.update == nil || a != g.focused {
		return
	}
	u := g.update
	for {
		select {
		case e := <-u.events:
			a.applyUpdateEvent(u, e)
			a.pendingRedraw = true
			if g.update != u {
				return
			}
		default:
			return
		}
	}
}

func (a *App) applyUpdateEvent(u *appUpdate, e updateEvent) {
	g := a.windowGroup()
	switch {
	case e.check != nil:
		g.update = nil
		a.reportUpdateCheck(*e.check)
	case e.installed && e.err == nil:
		a.restartUpdated()
	case e.err != nil:
		g.update = nil
		u.discardStaged()
		a.message = "update failed: " + e.err.Error()
	case e.staged != nil:
		u.staged, u.busy = e.staged, false
		if a.canAsk() {
			a.offerRestart()
			return
		}
		a.message = "onon " + u.version + " is ready: " + a.updateKey() + " to restart into it"
	default:
		u.version = e.version
		a.message = fmt.Sprintf("downloading onon %s: %d%%", e.version, e.percent)
	}
}

func (u *appUpdate) discardStaged() {
	if u.staged != nil {
		u.staged.Discard()
		u.staged = nil
	}
}

func (a *App) offerRestart() {
	a.askYes("onon "+a.windowGroup().update.version+" is ready, restart into it? [Y/n]", a.installUpdate)
}

// installUpdate installs the update downloaded, unless that would lose
// unsaved edits, or pull onon from under another process of it.
func (a *App) installUpdate() {
	g := a.windowGroup()
	u := g.update
	if u == nil || u.busy || !g.confirmQuit(":install-update") {
		return
	}
	switch n := otherWindows(); n {
	case 0:
	case 1:
		a.message = "close the other onon window first, then " + a.updateKey()
		return
	default:
		a.message = fmt.Sprintf("close the %d other onon windows first, then %s", n, a.updateKey())
		return
	}
	u.busy, u.done = true, make(chan struct{})
	a.message = "installing onon " + u.version
	ctx, cancel := context.WithCancel(context.Background())
	u.cancel = cancel
	go func() {
		defer close(u.done)
		err := u.staged.Install(ctx)
		u.events <- updateEvent{installed: true, err: err}
		a.wakeLoop()
	}()
}

// restartUpdated quits for the new version to start, leaving it what is
// open. Edits made while it was installed keep this one open, though.
func (a *App) restartUpdated() {
	g := a.windowGroup()
	g.update = nil
	if !g.confirmQuit(":qa") {
		return
	}
	if err := update.SaveResume(update.Resume{Args: a.launchArgs, Windows: g.openWindows()}); err != nil {
		a.logf("cannot record what is open: %v", err)
	}
	for _, w := range g.windows {
		w.quit = true
	}
}

// openWindows is the documents open in each window of the process, the
// focused one's last.
func (g *windowGroup) openWindows() []config.WindowTabs {
	var windows []config.WindowTabs
	seen := map[*App]bool{}
	add := func(w *App) {
		if seen[w] {
			return
		}
		for _, u := range w.userTabs() {
			seen[u.w] = true // with native tabs, a tab is a window
		}
		windows = append(windows, w.windowTabs())
	}
	if g.focused == nil {
		return nil
	}
	add(g.focused)
	for _, w := range g.windows {
		add(w)
	}
	return append(slices.Clone(windows[1:]), windows[0])
}

// openResumedWindows opens the windows an onon that quit to be updated had.
func (a *App) openResumedWindows(windows []config.WindowTabs) {
	var failed error
	for _, tabs := range windows {
		path := ""
		if len(tabs.Paths) > 0 {
			path = tabs.Paths[tabs.Active]
		}
		w, err := a.windowGroup().newWindow(a, path, 0)
		if err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		w.resuming = true
		w.restoreTabs(tabs)
	}
	if failed != nil {
		a.message = failed.Error()
	}
}
