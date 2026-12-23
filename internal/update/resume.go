package update

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"onon/internal/paths"
	"onon/internal/session"
)

// Resume is what onon had open as it quit to be updated, for the new
// version to open again. It is a file rather than arguments, as the new
// version is started by the system or by an installer.
type Resume struct {
	// Args are the flags the process was started with, such as --config.
	Args []string `json:"args,omitempty"`
	// Windows are its windows, the one focused last at the end. One with no
	// paths had no document open.
	Windows []session.WindowTabs `json:"windows"`
}

// resumeFor is how long after it was saved a Resume is good for. An update
// that failed must not bring back windows from another day.
const resumeFor = 10 * time.Minute

func resumePath() string { return filepath.Join(paths.CacheDir(), "resume.json") }

// SaveResume records r for the next onon started.
func SaveResume(r Resume) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(resumePath()), 0o755); err != nil {
		return err
	}
	return os.WriteFile(resumePath(), data, 0o600)
}

// TakeResume returns what SaveResume recorded, if that was just now, and
// forgets it.
func TakeResume() (Resume, bool) {
	info, err := os.Stat(resumePath())
	if err != nil {
		return Resume{}, false
	}
	data, err := os.ReadFile(resumePath())
	os.Remove(resumePath())
	var r Resume
	if err != nil || time.Since(info.ModTime()) > resumeFor || json.Unmarshal(data, &r) != nil || len(r.Windows) == 0 {
		return Resume{}, false
	}
	for i, w := range r.Windows {
		r.Windows[i].Active = max(0, min(w.Active, len(w.Paths)-1))
	}
	return r, true
}
