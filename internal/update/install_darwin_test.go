package update

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// makeApp makes a signed app bundle that says it is version of the app id.
func makeApp(app, id, version, needs string) error {
	exe := filepath.Join(app, "Contents", "MacOS", "onon")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		return err
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleExecutable</key><string>onon</string>
<key>CFBundleIdentifier</key><string>%s</string>
<key>CFBundleShortVersionString</key><string>%s</string>
<key>LSMinimumSystemVersion</key><string>%s</string>
</dict></plist>`, id, version, needs)
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		return err
	}
	if _, err := run(context.Background(), "/bin/cp", "/usr/bin/true", exe); err != nil {
		return err
	}
	_, err := run(context.Background(), "/usr/bin/codesign", "--force", "--sign", "-", app)
	return err
}

// diskImage is a disk image of onon 1.1.0, made once, as that is slow.
var diskImage = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "onon-image-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if err := makeApp(filepath.Join(dir, "root", "onon.app"), bundleID, "1.1.0", "11.0"); err != nil {
		return nil, err
	}
	image := filepath.Join(dir, "onon.dmg")
	if _, err := run(context.Background(), "/usr/bin/hdiutil", "create", "-quiet", "-srcfolder", filepath.Join(dir, "root"), "-format", "UDZO", image); err != nil {
		return nil, err
	}
	return os.ReadFile(image)
})

// runOld has this process be an onon 1.0.0, whose app it returns.
func runOld(t *testing.T) string {
	t.Helper()
	isolateCache(t)
	// Named as a user might have, which the update keeps.
	app := filepath.Join(t.TempDir(), "My onon.app")
	if err := makeApp(app, bundleID, "1.0.0", "11.0"); err != nil {
		t.Fatal(err)
	}
	previousExe, previousRestart := executable, restart
	t.Cleanup(func() { executable, restart = previousExe, previousRestart })
	executable = func() (string, error) { return filepath.Join(app, "Contents", "MacOS", "onon"), nil }
	restart = func(string) error { t.Error("restarted"); return nil }
	return app
}

// serveRelease serves diskImage as the release tag.
func serveRelease(t *testing.T, tag string) {
	t.Helper()
	data, err := diskImage()
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data) }))
	t.Cleanup(server.Close)
	body, err := json.Marshal(release{TagName: tag, Assets: []asset{{
		Name: assetName(tag), URL: server.URL, Size: int64(len(data)), Digest: digest(string(data)),
	}}})
	if err != nil {
		t.Fatal(err)
	}
	serveLatest(t, http.StatusOK, string(body))
}

func bundleVersion(t *testing.T, app string) string {
	t.Helper()
	version, err := run(context.Background(), "/usr/bin/plutil", "-extract", "CFBundleShortVersionString", "raw", "-o", "-", filepath.Join(app, "Contents", "Info.plist"))
	if err != nil {
		t.Fatal(err)
	}
	return version
}

// checkOnlyApp checks that nothing is left beside app, nor in the cache.
func checkOnlyApp(t *testing.T, app string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(app))
	if err != nil || len(entries) != 1 {
		t.Errorf("beside the app: %v, %v", entries, err)
	}
	if _, err := os.Stat(downloadDir()); !os.IsNotExist(err) {
		t.Errorf("the download is still there: %v", err)
	}
}

func TestInstallReplacesTheApp(t *testing.T) {
	app := runOld(t)
	serveRelease(t, "1.1.0")
	if !Installable(Info{Available: true, URL: ReleasesURL}) {
		t.Fatalf("not installable: %v", installable())
	}
	staged, err := Prepare(context.Background(), func(string, int) {})
	if err != nil {
		t.Fatal(err)
	}
	if got := bundleVersion(t, app); staged.Version != "1.1.0" || got != "1.0.0" {
		t.Fatalf("staged %s over %s before it was installed", staged.Version, got)
	}
	restarted := ""
	restart = func(app string) error { restarted = app; return nil }
	if err := staged.Install(context.Background()); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(app)
	if err != nil {
		t.Fatal(err)
	}
	if got := bundleVersion(t, app); got != "1.1.0" || restarted != real {
		t.Fatalf("installed %s and restarted %q", got, restarted)
	}
	checkOnlyApp(t, app)
}

func TestDiscardLeavesTheAppAlone(t *testing.T) {
	app := runOld(t)
	s := staging{app: app, dir: filepath.Join(filepath.Dir(app), ".onon-update")}
	if err := makeApp(s.staged(), bundleID, "1.1.0", "11.0"); err != nil {
		t.Fatal(err)
	}
	s.Discard()
	if got := bundleVersion(t, app); got != "1.0.0" {
		t.Fatalf("the app is now %s", got)
	}
	checkOnlyApp(t, app)
}

func TestInstallPutsTheAppBackWhenItFails(t *testing.T) {
	app := runOld(t)
	s := staging{app: app, dir: filepath.Join(filepath.Dir(app), ".onon-update")}
	if err := os.Mkdir(s.dir, 0o755); err != nil { // with no new app in it
		t.Fatal(err)
	}
	if err := s.Install(context.Background()); err == nil {
		t.Fatal("installed nothing")
	}
	if got := bundleVersion(t, app); got != "1.0.0" {
		t.Fatalf("the app is now %s", got)
	}
	checkOnlyApp(t, app)
}

func TestPrepareTidiesUpAfterTheWrongApp(t *testing.T) {
	app := runOld(t)
	serveRelease(t, "1.2.0") // whose image has 1.1.0
	_, err := Prepare(context.Background(), func(string, int) {})
	if err == nil || !strings.Contains(err.Error(), "not onon 1.2.0") {
		t.Fatalf("got %v", err)
	}
	checkOnlyApp(t, app)
}

func TestCheckBundle(t *testing.T) {
	for name, c := range map[string]struct{ id, version, needs, want string }{
		"onon":            {bundleID, "1.1.0", "11.0", ""},
		"another app":     {"com.example.other", "1.1.0", "11.0", "not onon 1.1.0"},
		"another version": {bundleID, "1.0.5", "11.0", "not onon 1.1.0"},
		"newer macOS":     {bundleID, "1.1.0", "99.0", "needs macOS 99.0"},
	} {
		app := filepath.Join(t.TempDir(), "onon.app")
		if err := makeApp(app, c.id, c.version, c.needs); err != nil {
			t.Fatal(err)
		}
		err := checkBundle(context.Background(), app, "1.1.0")
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: got %v, want %q", name, err, c.want)
		}
	}
}

func TestPrepareNeedsADownloadForThisMac(t *testing.T) {
	app := runOld(t)
	serveLatest(t, http.StatusOK, `{"tag_name":"1.1.0","assets":[{"name":"onon-1.1.0-linux-x86_64.deb"}]}`)
	_, err := Prepare(context.Background(), func(string, int) {})
	if err == nil || !strings.Contains(err.Error(), "no download for this system") {
		t.Fatalf("got %v", err)
	}
	checkOnlyApp(t, app)
}

func TestInstallableWhereTheAppCanBeReplaced(t *testing.T) {
	previous := executable
	t.Cleanup(func() { executable = previous })
	dir := t.TempDir()
	at := func(app string) error {
		exe := filepath.Join(app, "Contents", "MacOS", "onon")
		if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(exe, nil, 0o755); err != nil {
			t.Fatal(err)
		}
		executable = func() (string, error) { return exe, nil }
		return installable()
	}
	if err := at(filepath.Join(dir, "onon.app")); err != nil {
		t.Errorf("in a folder of the user's: %v", err)
	}
	if err := at(filepath.Join(dir, "AppTranslocation", "onon.app")); err == nil {
		t.Error("installable from a translocated copy")
	}
	if err := at(filepath.Join(dir, "bin")); err == nil {
		t.Error("installable outside an app")
	}
	locked := filepath.Join(dir, "locked")
	err := func() error {
		if err := os.MkdirAll(filepath.Join(locked, "onon.app", "Contents", "MacOS"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(locked, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(locked, 0o755) })
		return at(filepath.Join(locked, "onon.app"))
	}()
	if err == nil {
		t.Error("installable in a folder that cannot be written")
	}
}

func TestOlderSystem(t *testing.T) {
	for _, c := range []struct {
		has, needs string
		want       bool
	}{{"26.1", "26.0", false}, {"26", "26.0", false}, {"15.7.2", "26.0", true}, {"26.0", "26.0.1", true}} {
		if got := olderSystem(c.has, c.needs); got != c.want {
			t.Errorf("%s for %s: got %v", c.has, c.needs, got)
		}
	}
}
