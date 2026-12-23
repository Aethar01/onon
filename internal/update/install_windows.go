package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// uninstallKey is where the installer, assets/windows/onon.iss, records an
// install, under its AppId.
const uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\{A0D76E2B-6B7D-4E84-A93A-8C4F8C05F513}_is1`

// setupCancelled is the installer's exit code when it is cancelled before
// it installs anything, which only declining an administrator does here.
const setupCancelled = 2

// staging is the new version's installer.
type staging struct {
	setup string
	dir   string // where onon is installed
	scope string // the installer's flag for whom it is installed for
}

func assetName(version string) string { return "onon-" + version + "-windows-amd64-installer.exe" }

// executable is what os.Executable gives; tests replace it.
var executable = os.Executable

// installed is where the installer put the onon running, and its flag for
// whom: the user, or everyone, which needs an administrator.
func installed() (dir, scope string, err error) {
	exe, err := executable()
	if err != nil {
		return "", "", err
	}
	dir = filepath.Dir(exe)
	for _, in := range []struct {
		root   registry.Key
		access uint32
		scope  string
	}{
		{registry.CURRENT_USER, registry.QUERY_VALUE, "/CURRENTUSER"},
		{registry.LOCAL_MACHINE, registry.QUERY_VALUE | registry.WOW64_64KEY, "/ALLUSERS"},
	} {
		key, err := registry.OpenKey(in.root, uninstallKey, in.access)
		if err != nil {
			continue
		}
		location, _, err := key.GetStringValue("InstallLocation")
		key.Close()
		if err == nil && strings.EqualFold(filepath.Clean(location), filepath.Clean(dir)) {
			return dir, in.scope, nil
		}
	}
	return "", "", errors.New("onon was not installed by its installer")
}

func installable() error {
	_, _, err := installed()
	return err
}

func stage(_ context.Context, file, _ string) (staging, error) {
	dir, scope, err := installed()
	return staging{setup: file, dir: dir, scope: scope}, err
}

// Install runs the installer, and returns once it waits for this process to
// quit, which it should then do; the installer starts the new version. An
// administrator is asked for before that, so that declining leaves onon as
// it was.
//
// The two wait for each other by the names of two mutexes, which exist for
// as long as the process that made them: onon's own, which the installer is
// given as /WAITFOR, and that with -ready after it, the installer's.
func (s staging) Install(ctx context.Context) error {
	name := "onon-update-" + strconv.Itoa(os.Getpid())
	mutex, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr(name))
	if err != nil {
		return err
	}
	// Kept until this process quits, unless the installer gives up.
	cmd := exec.Command(s.setup, "/SILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/NOCANCEL",
		s.scope, "/DIR="+s.dir, "/WAITFOR="+name)
	if err := cmd.Start(); err != nil {
		windows.CloseHandle(mutex)
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	for {
		select {
		case err := <-exited:
			windows.CloseHandle(mutex)
			if exit := (*exec.ExitError)(nil); errors.As(err, &exit) && exit.ExitCode() == setupCancelled {
				return errors.New("administrator access was declined")
			}
			if err == nil {
				err = errors.New("it ended early")
			}
			return fmt.Errorf("the installer did not run: %w", err)
		case <-ctx.Done():
			windows.CloseHandle(mutex)
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
			if mutexExists(name + "-ready") {
				return nil
			}
		}
	}
}

// mutexExists reports whether a process has a mutex of that name, one run
// by an administrator included, which this one may not open.
func mutexExists(name string) bool {
	handle, err := windows.OpenMutex(windows.SYNCHRONIZE, false, windows.StringToUTF16Ptr(name))
	if err != nil {
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	windows.CloseHandle(handle)
	return true
}

// Discard removes the installer, if it is not running.
func (s staging) Discard() { CleanUp() }
