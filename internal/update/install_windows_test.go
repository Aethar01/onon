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

func TestInstallReportsWhyItDidNot(t *testing.T) {
	setup, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(setup)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ONON_TEST_SETUP", "declined")
	for _, c := range []struct{ digest, want string }{
		{digest(string(data)), "declined"},
		{digest("as it was downloaded"), "does not match its checksum"},
	} {
		err := staging{setup: setup, digest: c.digest, dir: t.TempDir(), scope: "/ALLUSERS"}.Install(context.Background())
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Install() = %v, want %q", err, c.want)
		}
	}
}
