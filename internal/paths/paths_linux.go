//go:build linux

package paths

import (
	"os"
	"path/filepath"
	"strings"
)

// SystemDir holds plugins and themes installed for every user.
var SystemDir = filepath.Join(string(filepath.Separator), "usr", "lib", "onon")

func platformDataDir() string {
	if xdgData := os.Getenv("XDG_DATA_HOME"); xdgData != "" {
		return filepath.Join(xdgData, "onon")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".local", "share", "onon")
	}
	return ""
}

func platformSearchPaths(kind string) []string {
	paths := make([]string, 0, 5)
	if SystemDir != "" {
		paths = append(paths, filepath.Join(SystemDir, kind))
	}
	if xdgData := os.Getenv("XDG_DATA_HOME"); xdgData != "" {
		paths = append(paths, filepath.Join(xdgData, "onon", kind))
	} else if home, err := os.UserHomeDir(); err == nil {
		paths = append(paths, filepath.Join(home, ".local", "share", "onon", kind))
	}
	if xdgConfig := os.Getenv("XDG_CONFIG_HOME"); xdgConfig != "" {
		paths = append(paths, filepath.Join(xdgConfig, "onon", kind))
	}
	if home, err := os.UserHomeDir(); err == nil {
		paths = append(paths, filepath.Join(home, ".config", "onon", kind))
	}
	for _, dir := range strings.Split(os.Getenv("XDG_CONFIG_DIRS"), ":") {
		if dir != "" {
			paths = append(paths, filepath.Join(dir, "onon", kind))
		}
	}
	return paths
}

func platformConfigPaths() []string {
	paths := make([]string, 0, 6)
	if home, err := os.UserHomeDir(); err == nil {
		paths = append(paths, filepath.Join(home, ".config", "onon", "config.lua"))
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		paths = append(paths, filepath.Join(xdg, "onon", "config.lua"))
	}
	for _, dir := range strings.Split(os.Getenv("XDG_CONFIG_DIRS"), ":") {
		if dir == "" {
			continue
		}
		paths = append(paths, filepath.Join(dir, "onon", "config.lua"))
	}
	paths = append(paths, filepath.Join(string(filepath.Separator), "etc", "xdg", "onon", "config.lua"))
	return paths
}

func platformAutogenPath() string {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "onon", "autogen.lua")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".config", "onon", "autogen.lua")
	}
	return ""
}

func platformAppDirParents() []string {
	parents := make([]string, 0, 3)
	if dir := platformDataDir(); dir != "" {
		parents = append(parents, filepath.Dir(dir))
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		parents = append(parents, xdg)
	}
	if home, err := os.UserHomeDir(); err == nil {
		parents = append(parents, filepath.Join(home, ".config"))
	}
	return parents
}
