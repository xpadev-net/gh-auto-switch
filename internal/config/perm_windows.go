package config

import (
	"os"

	"golang.org/x/sys/windows"
)

// writableByOthers is always false here: Go reports synthetic permission bits
// (0666 or 0777) on Windows, where access is governed by ACLs.
func writableByOthers(info os.FileInfo) bool {
	return false
}

// restrictToOwner replaces the inherited ACL of a new config file with one that
// grants access only to the current user, SYSTEM, and Administrators.
func restrictToOwner(path string) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")(A;;FA;;;SY)(A;;FA;;;BA)")
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil)
}
