//go:build !windows

package config

import "os"

func writableByOthers(info os.FileInfo) bool {
	return info.Mode().Perm()&0022 != 0
}

// restrictToOwner makes a new config file private to its owner.
func restrictToOwner(path string) error {
	return os.Chmod(path, 0600)
}
