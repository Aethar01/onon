package config

import "onon/internal/paths"

// MigrateLegacyDirs copies each legacy gopdf directory to an onon directory
// beside it when none exists yet.
func MigrateLegacyDirs() {
	paths.MigrateLegacyDirs()
}

func migrateLegacyDir(old, dst string) (string, error) {
	return paths.MigrateLegacyDir(old, dst)
}
