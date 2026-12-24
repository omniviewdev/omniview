//go:build windows

package credentialstore

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"

	"github.com/omniviewdev/omniview/internal/appstate"
)

// renameWritesThrough says that a rename returns only when it is on the disk: moveFile
// asks for that with MOVEFILE_WRITE_THROUGH, as the settings store does.
const renameWritesThrough = true

// openNonblock does nothing here: Windows has no FIFO to open.
const openNonblock = 0

// openNofollow does nothing here: the look at the name does not follow a link, and the
// open goes through the root.
const openNofollow = 0

// flushDirectory does nothing and says so: Windows has no directory flush. NTFS
// journals directory changes, and moveFile asks for each rename to reach the disk
// before it returns.
func flushDirectory(*appstate.ScopedRoot) (bool, error) {
	return false, nil
}

// extendedLengthPath returns the path in the form Win32 accepts beyond MAX_PATH:
// absolute, with the \\?\ prefix (\\?\UNC\ for a network path). It is the settings
// store's, which is not importable.
func extendedLengthPath(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	switch {
	case strings.HasPrefix(absolute, `\\?\`):
		return absolute, nil
	case strings.HasPrefix(absolute, `\\`):
		return `\\?\UNC\` + absolute[2:], nil
	default:
		return `\\?\` + absolute, nil
	}
}

// moveFile renames a file in the directory of the root, replacing a file that is at the
// new name, and returns when the rename is on the disk (MOVEFILE_WRITE_THROUGH), as the
// settings store's renameDurably does. The names are the store's own constants, and the
// path is the root's: this is the one place the package leaves the kernel's containment
// of the os.Root, because os.Root.Rename has no write-through. Neither name may be open
// in another program without delete sharing: Windows will not move such a file, and the
// rename then fails, which the caller treats as any failed rename.
func (s *Store) moveFile(from, to string) error {
	fromPath, err := extendedLengthPath(s.root.ResolvePath(from))
	if err != nil {
		return err
	}
	toPath, err := extendedLengthPath(s.root.ResolvePath(to))
	if err != nil {
		return err
	}
	fromName, err := windows.UTF16PtrFromString(fromPath)
	if err != nil {
		return err
	}
	toName, err := windows.UTF16PtrFromString(toPath)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(fromName, toName, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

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

// hasOneNameAt is hasOneName for a name that cannot be opened: Windows counts the names of a file through a handle on it, and a file
// that its access list keeps this process from opening has none to count through. It says yes: the mode change that it guards is only
// the read-only attribute, which a file that opens for reading does not need, and nothing is written to a file without the count
// through the handle that it is opened with.
func hasOneNameAt(*os.Root, string) bool { return true }
