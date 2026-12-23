//go:build !(darwin || linux || freebsd || openbsd || netbsd)

package config

import "os"

func ownerInvalid(info os.FileInfo) bool {
	return false
}

// writableByOthers is always false here: Go reports synthetic permission bits
// (0666 or 0777) on Windows, where access is governed by ACLs.
func writableByOthers(info os.FileInfo) bool {
	return false
}
