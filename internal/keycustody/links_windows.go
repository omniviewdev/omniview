//go:build windows

package keycustody

import (
	"os"

	"golang.org/x/sys/windows"
)

// hasOneName says that the file has no other name than the one it was opened by: that
// no hard link to it exists. It says no when it cannot tell.
func hasOneName(file *os.File) bool {
	conn, err := file.SyscallConn()
	if err != nil {
		return false
	}
	var info windows.ByHandleFileInformation
	var infoErr error
	if err = conn.Control(func(handle uintptr) {
		infoErr = windows.GetFileInformationByHandle(windows.Handle(handle), &info)
	}); err != nil || infoErr != nil {
		return false
	}
	return info.NumberOfLinks == 1
}
