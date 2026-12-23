//go:build !windows

package config

import "os"

func writableByOthers(info os.FileInfo) bool {
	return info.Mode().Perm()&0022 != 0
}

// createPrivateTemp creates a temporary config file private to its owner.
func createPrivateTemp(dir string) (*os.File, error) {
	// CreateTemp uses mode 0600; Chmod undoes a umask that removed owner bits.
	f, err := os.CreateTemp(dir, ".config.yml.*")
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(0600); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return nil, err
	}
	return f, nil
}
