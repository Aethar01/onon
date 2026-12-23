package viewer

import (
	"context"
	"errors"
	"strings"

	"onon/internal/config"
	"onon/internal/update"
)

// These are what :check-updates and :install-update use; tests replace them, so
// that no test reaches GitHub, opens a browser or replaces an onon.
var (
	checkForUpdates  = config.CheckUpdates
	openReleasesPage = (*App).OpenExternal
	canInstallUpdate = update.Installable
	updateCheckDue   = update.CheckDue
	prepareUpdate    = func(ctx context.Context, progress func(string, int)) (stagedUpdate, error) {
		staged, err := update.Prepare(ctx, progress)
		if err != nil {
			return nil, err
		}
		return staged, nil
	}
)

type updateCheck struct {
	info update.Info
	err  error
	// quiet is a check the user did not ask for, which only speaks up when
	// there is an update.
	quiet bool
}

// checkUpdates asks GitHub for a newer release in the background;
// pollUpdateCheck reports what it finds.
func (a *App) checkUpdates(_ string) {
	if a.updateResult != nil {
		a.message = "already checking for updates"
		return
	}
	results := make(chan updateCheck, 1)
	a.updateResult = results
	a.message = "checking for updates"
	go func() {
		info, err := checkForUpdates(context.Background())
		results <- updateCheck{info: info, err: err}
		a.wakeLoop()
	}()
}

// checkUpdatesOnStart is the check that check_updates asks for.
func (a *App) checkUpdatesOnStart() {
	if !a.config.CheckUpdates || a.updateResult != nil || !updateCheckDue() {
		return
	}
	results := make(chan updateCheck, 1)
	a.updateResult = results
	go func() {
		info, err := checkForUpdates(context.Background())
		results <- updateCheck{info: info, err: err, quiet: true}
		a.wakeLoop()
	}()
}

func (a *App) pollUpdateCheck() {
	select {
	case check := <-a.updateResult:
		a.updateResult = nil
		a.reportUpdateCheck(check)
		a.pendingRedraw = true
	default:
	}
}

func (a *App) reportUpdateCheck(check updateCheck) {
	info := check.info
	switch {
	case check.quiet:
		if check.err != nil {
			a.logf("update check failed: %v", check.err)
		} else if canInstallUpdate(info) {
			a.message = update.Summary(info) + ": " + a.updateKey() + " to install"
		} else if info.Available {
			a.message = update.Summary(info) + ": " + update.Instruction(info)
		}
	case errors.Is(check.err, update.ErrUnreleased):
		a.message = check.err.Error()
	case check.err != nil:
		a.message = "update check failed: " + check.err.Error()
	case !info.Available:
		a.message = "onon " + info.Current + " is up to date"
	case canInstallUpdate(info) && a.canAsk():
		a.askYes(update.Summary(info)+", update to it? [Y/n]", func() { a.startUpdate() })
	case info.Method == "" && a.canAsk():
		// A download is upgraded from the releases page, so offer to open
		// it, or for a git build main's commits, unless that would
		// interrupt what the user is doing.
		page := "the releases page"
		if info.URL == update.CommitsURL {
			page = "its commits"
		}
		a.askYes(update.Summary(info)+", open "+page+"? [Y/n]", func() {
			if err := openReleasesPage(a, info.URL); err != nil {
				a.message = "could not open " + info.URL + ": " + err.Error()
			}
		})
	default:
		a.message = update.Summary(info) + ": " + update.Instruction(info)
	}
}

// canAsk reports whether a question would not interrupt what the user is
// doing.
func (a *App) canAsk() bool { return a.mode == modeNormal && a.activeUIView() == nil }

// askYes asks a yes or no question, and calls yes unless the answer is no.
func (a *App) askYes(question string, yes func()) {
	a.askPrompt(question, "", func(answer string) {
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "", "y", "yes":
			yes()
		}
	})
}
