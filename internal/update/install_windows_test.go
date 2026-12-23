package update

import (
	"context"
	"os"
	"strings"
	"testing"
)

// TestMain has this program stand in for an installer that is declined.
func TestMain(m *testing.M) {
	if os.Getenv("ONON_TEST_SETUP") == "declined" {
		os.Exit(setupCancelled)
	}
	os.Exit(m.Run())
}

func TestInstallDeclined(t *testing.T) {
	setup, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ONON_TEST_SETUP", "declined")
	err = staging{setup: setup, dir: t.TempDir(), scope: "/ALLUSERS"}.Install(context.Background())
	if err == nil || !strings.Contains(err.Error(), "declined") {
		t.Fatalf("Install() = %v, want that it was declined", err)
	}
}
