package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const bundleID = "com.ononreader.onon"

// staging is a new app bundle beside the one running, on the same volume so
// that it can be renamed into its place.
type staging struct {
	app string // the bundle running
	dir string // holds the new one, as onon.app
}

func assetName(version string) string {
	return "onon-" + version + "-darwin-" + runtime.GOARCH + ".dmg"
}

// executable is what os.Executable gives; tests replace it.
var executable = os.Executable

// runningApp is the app bundle this process runs from.
func runningApp() (string, error) {
	exe, err := executable()
	if err != nil {
		return "", err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return "", err
	}
	app, ok := strings.CutSuffix(exe, "/Contents/MacOS/onon")
	if !ok || filepath.Ext(app) != ".app" {
		return "", errors.New("onon is not running from its app")
	}
	return app, nil
}

func installable() error {
	app, err := runningApp()
	if err != nil {
		return err
	}
	// macOS runs an app it has not yet let out of quarantine from a
	// read-only copy, which cannot tell where the app itself is.
	if strings.Contains(app, "/AppTranslocation/") {
		return errors.New("move onon to Applications to update it")
	}
	if err := unix.Access(filepath.Dir(app), unix.W_OK); err != nil {
		return fmt.Errorf("cannot replace %s: %w", app, err)
	}
	return nil
}

// stage copies the app out of the disk image at file, and checks that it is
// a whole onon that this Mac can run.
func stage(ctx context.Context, file, _, version string) (_ staging, err error) {
	app, err := runningApp()
	if err != nil {
		return staging{}, err
	}
	s := staging{app: app, dir: filepath.Join(filepath.Dir(app), ".onon-update")}
	if err := os.RemoveAll(s.dir); err != nil {
		return staging{}, err
	}
	if err := os.Mkdir(s.dir, 0o755); err != nil {
		return staging{}, err
	}
	defer func() {
		if err != nil {
			s.Discard()
		}
	}()
	defer CleanUp() // once detached, below
	mount := filepath.Join(filepath.Dir(file), "image")
	if err := os.Mkdir(mount, 0o700); err != nil {
		return staging{}, err
	}
	if _, err := run(ctx, "/usr/bin/hdiutil", "attach", "-quiet", "-nobrowse", "-readonly", "-mountpoint", mount, file); err != nil {
		return staging{}, err
	}
	// Not with ctx: the image must not stay mounted when that is cancelled.
	defer run(context.WithoutCancel(ctx), "/usr/bin/hdiutil", "detach", "-quiet", "-force", mount)

	source := filepath.Join(mount, "onon.app")
	if err := checkBundle(ctx, source, version); err != nil {
		return staging{}, err
	}
	if _, err := run(ctx, "/usr/bin/ditto", source, s.staged()); err != nil {
		return staging{}, err
	}
	if _, err := run(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", s.staged()); err != nil {
		return staging{}, err
	}
	return s, nil
}

// checkBundle checks that app is version of onon, for this macOS.
func checkBundle(ctx context.Context, app, version string) error {
	value := func(key string) (string, error) {
		return run(ctx, "/usr/bin/plutil", "-extract", key, "raw", "-o", "-", filepath.Join(app, "Contents", "Info.plist"))
	}
	id, err := value("CFBundleIdentifier")
	if err != nil {
		return err
	}
	got, err := value("CFBundleShortVersionString")
	if err != nil {
		return err
	}
	if id != bundleID || got != strings.TrimPrefix(version, "v") {
		return fmt.Errorf("the download is %s %s, not onon %s", id, got, version)
	}
	needs, err := value("LSMinimumSystemVersion")
	if err != nil {
		return err
	}
	has, err := syscall.Sysctl("kern.osproductversion")
	if err != nil {
		return err
	}
	if olderSystem(has, needs) {
		return fmt.Errorf("onon %s needs macOS %s, and this is %s", version, needs, has)
	}
	return nil
}

// olderSystem reports whether macOS has is older than needs.
func olderSystem(has, needs string) bool {
	a, b := strings.Split(has, "."), strings.Split(needs, ".")
	for i := range max(len(a), len(b)) {
		var x, y int
		if i < len(a) {
			x, _ = strconv.Atoi(a[i])
		}
		if i < len(b) {
			y, _ = strconv.Atoi(b[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

func (s staging) staged() string { return filepath.Join(s.dir, "onon.app") }

// Install puts the new app in place of the one running, and has it started
// once this process has quit, which it should then do.
func (s staging) Install(context.Context) error {
	defer s.Discard()
	// Swapped at once, so that there is an app whatever happens, or on a
	// file system that cannot, one after the other.
	if err := unix.RenamexNp(s.staged(), s.app, unix.RENAME_SWAP); err != nil {
		old := filepath.Join(s.dir, "old.app")
		if err := os.Rename(s.app, old); err != nil {
			return err
		}
		if err := os.Rename(s.staged(), s.app); err != nil {
			return errors.Join(err, os.Rename(old, s.app))
		}
	}
	if err := restart(s.app); err != nil {
		return fmt.Errorf("onon is updated, but could not restart: %w", err)
	}
	return nil
}

// restart has app started, as Finder would, once this process has quit;
// tests replace it. A process still running after half a minute was kept
// from quitting, so app is not started.
var restart = func(app string) error {
	const script = `for i in $(seq 300); do kill -0 "$0" 2>/dev/null || exec /usr/bin/open -n "$1"; sleep 0.1; done`
	cmd := exec.Command("/bin/sh", "-c", script, strconv.Itoa(os.Getpid()), app)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // to outlive a terminal
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// Discard removes the new app, or once that is installed, the old one.
func (s staging) Discard() { os.RemoveAll(s.dir) }

// run runs a system tool and returns what it wrote, or as an error what it
// complained of.
func run(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			err = errors.New(strings.TrimSpace(string(exit.Stderr)))
		}
		return "", fmt.Errorf("%s: %w", filepath.Base(name), err)
	}
	return strings.TrimSpace(string(out)), nil
}
