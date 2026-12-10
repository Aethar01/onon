//go:build windows

package paths

import (
	"os"
	"path/filepath"
)

func platformDataDir() string {
	if dir := appDataDir(); dir != "" {
		return filepath.Join(dir, "onon")
	}
	return ""
}

func platformSearchPaths(kind string) []string {
	paths := make([]string, 0, 2)
	if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
		paths = append(paths, filepath.Join(dir, "onon", kind))
	}
	if dir := os.Getenv("APPDATA"); dir != "" {
		paths = append(paths, filepath.Join(dir, "onon", kind))
	}
	return paths
}

func platformConfigPaths() []string {
	if dir := appDataDir(); dir != "" {
		return []string{filepath.Join(dir, "onon", "config.lua")}
	}
	return nil
}

func platformAutogenPath() string {
	if dir := appDataDir(); dir != "" {
		return filepath.Join(dir, "onon", "autogen.lua")
	}
	return ""
}

func appDataDir() string {
	if dir := os.Getenv("APPDATA"); dir != "" {
		return dir
	}
	return os.Getenv("USERPROFILE")
}

func platformAppDirParents() []string {
	parents := make([]string, 0, 2)
	if dir := appDataDir(); dir != "" {
		parents = append(parents, dir)
	}
	if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
		parents = append(parents, dir)
	}
	return parents
}
