package update

import "golang.org/x/sys/windows"

// hideFolder keeps the folder out of sight for the seconds it exists; a failure only leaves it visible.
func hideFolder(path string) {
	if name, err := windows.UTF16PtrFromString(path); err == nil {
		_ = windows.SetFileAttributes(name, windows.FILE_ATTRIBUTE_HIDDEN)
	}
}
