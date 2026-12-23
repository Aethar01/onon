package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"onon/internal/session"
)

// isolateCache keeps what a test downloads and records out of the user's
// own cache.
func isolateCache(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(name, dir)
	}
}

func digest(data string) string {
	sum := sha256.Sum256([]byte(data))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func TestDownloadChecksWhatItGets(t *testing.T) {
	const body = "a new onon"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	for _, c := range []struct {
		name    string
		asset   asset
		wantErr string
	}{
		{"whole", asset{Size: int64(len(body)), Digest: digest(body)}, ""},
		{"altered", asset{Size: int64(len(body)), Digest: digest("another onon")}, "does not match its checksum"},
		{"longer", asset{Size: 4, Digest: digest("a ne")}, "does not match its checksum"},
		{"unchecked", asset{Size: int64(len(body))}, "has no checksum"},
	} {
		c.asset.Name, c.asset.URL = c.name, server.URL
		file := filepath.Join(t.TempDir(), "file")
		var percents []int
		err := download(context.Background(), c.asset, file, func(p int) { percents = append(percents, p) })
		if c.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("%s: got %v, want %q", c.name, err, c.wantErr)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got, _ := os.ReadFile(file); string(got) != body {
			t.Errorf("%s: wrote %q", c.name, got)
		}
		if len(percents) == 0 || percents[len(percents)-1] != 100 {
			t.Errorf("%s: reported %v", c.name, percents)
		}
	}
}

func TestDownloadStopsWhenCancelled(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	err := download(ctx, asset{Name: "a", URL: server.URL, Size: 1, Digest: digest("")}, filepath.Join(t.TempDir(), "file"), func(int) {})
	if err == nil {
		t.Fatal("a cancelled download succeeded")
	}
}

func TestOnlyNewerDownloadsAreInstallable(t *testing.T) {
	for name, info := range map[string]Info{
		"up to date":      {URL: ReleasesURL},
		"package manager": {Available: true, Method: "homebrew", URL: ReleasesURL},
		"git build":       {Available: true, URL: CommitsURL},
		"not its app":     {Available: true, URL: ReleasesURL}, // as this test's binary is not
	} {
		if Installable(info) {
			t.Errorf("%s: installable", name)
		}
	}
}

func TestResumeIsTakenOnce(t *testing.T) {
	isolateCache(t)
	if _, ok := TakeResume(); ok {
		t.Fatal("took one never saved")
	}
	want := Resume{Args: []string{"-config=x.lua"}, Windows: []session.WindowTabs{{Paths: []string{"/a.pdf", "/b.pdf"}, Active: 1}, {}}}
	if err := SaveResume(want); err != nil {
		t.Fatal(err)
	}
	if got, ok := TakeResume(); !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, ok)
	}
	if _, ok := TakeResume(); ok {
		t.Fatal("took it twice")
	}
}

func TestResumeIsForgottenWhenOldOrUnreadable(t *testing.T) {
	isolateCache(t)
	if err := SaveResume(Resume{Windows: []session.WindowTabs{{Paths: []string{"/a.pdf"}}}}); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(resumePath(), old, old); err != nil {
		t.Fatal(err)
	}
	if _, ok := TakeResume(); ok {
		t.Fatal("took an old one")
	}
	if err := os.WriteFile(resumePath(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := TakeResume(); ok {
		t.Fatal("took half of one")
	}
	if err := SaveResume(Resume{Windows: []session.WindowTabs{{Paths: []string{"/a.pdf"}, Active: 7}}}); err != nil {
		t.Fatal(err)
	}
	if got, ok := TakeResume(); !ok || got.Windows[0].Active != 0 {
		t.Fatalf("got %+v, %v, want a tab that exists shown", got, ok)
	}
}

func TestCheckIsDueOnceADay(t *testing.T) {
	isolateCache(t)
	if !CheckDue() {
		t.Fatal("not due the first time")
	}
	if CheckDue() {
		t.Fatal("due again at once")
	}
	stamps, _ := filepath.Glob(filepath.Join(filepath.Dir(resumePath()), "update-checked"))
	if len(stamps) != 1 {
		t.Fatalf("got stamps %v", stamps)
	}
	old := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(stamps[0], old, old); err != nil {
		t.Fatal(err)
	}
	if !CheckDue() {
		t.Fatal("not due a day later")
	}
}
