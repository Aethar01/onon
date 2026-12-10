//go:build darwin

package paths

import (
	"os"
	"path/filepath"
)

func platformDataDir() string {
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, "Library", "Application Support", "onon")
	}
	return ""
}

func platformSearchPaths(kind string) []string {
	paths := make([]string, 0, 2)
	if home, err := os.UserHomeDir(); err == nil {
		paths = append(paths,
			filepath.Join(home, "Library", "Application Support", "onon", kind),
			filepath.Join(home, ".config", "onon", kind),
		)
	}
	return paths
}

func platformConfigPaths() []string {
	if home, err := os.UserHomeDir(); err == nil {
		return []string{
			filepath.Join(home, "Library", "Application Support", "onon", "config.lua"),
			filepath.Join(home, ".config", "onon", "config.lua"),
		}
	}
	return nil
}

func platformAutogenPath() string {
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, "Library", "Application Support", "onon", "autogen.lua")
	}
	return ""
}

func platformAppDirParents() []string {
	if home, err := os.UserHomeDir(); err == nil {
		return []string{filepath.Join(home, "Library", "Application Support"), filepath.Join(home, ".config")}
	}
	return nil
}
