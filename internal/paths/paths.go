// Package paths resolves onon's OS-specific configuration, data, cache,
// plugin, and theme directories and handles legacy directory migration.
package paths

import (
	"os"
	"path/filepath"
)

// DataDir returns the directory for persistent application data (such as the
// session database).
func DataDir() string {
	return platformDataDir()
}

// ConfigDir returns the user's primary configuration directory for onon.
func ConfigDir() string {
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "onon")
	}
	return ""
}

// CacheDir returns the user's cache directory for onon.
func CacheDir() string {
	if dir, err := os.UserCacheDir(); err == nil {
		return filepath.Join(dir, "onon")
	}
	return ""
}

// ShaderCacheDir returns the directory for compiled shader cache files.
func ShaderCacheDir() string {
	dir := CacheDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "shaders")
}

// RemoteCacheDir returns the directory for cached remote documents.
func RemoteCacheDir() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "onon", "remote"), nil
}

// SessionDatabasePath returns the path to session.sqlite, or "" when no data
// directory can be determined.
func SessionDatabasePath() string {
	dir := DataDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "session.sqlite")
}

// PluginPaths returns the ordered, deduplicated plugin search directories.
func PluginPaths() []string {
	return Unique(platformSearchPaths("plugins"))
}

// ThemePaths returns the ordered, deduplicated theme search directories.
func ThemePaths() []string {
	return Unique(platformSearchPaths("themes"))
}

// ConfigPaths returns candidate paths for config.lua in priority order.
func ConfigPaths() []string {
	return platformConfigPaths()
}

// AutogenPath returns the legacy autogen.lua path for keybinding migration.
func AutogenPath() string {
	return platformAutogenPath()
}

// AppDirParents returns the parent directories that hold user onon directories.
func AppDirParents() []string {
	return platformAppDirParents()
}

// Unique returns values without duplicates, preserving order and dropping empty strings.
func Unique(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}
