package devcontract

import "golang.org/x/sys/windows"

// ReplaceFileWriteThrough renames source over destination and returns once the move is on the disk: Windows syncs no directory handle that is
// opened to be read. The caller has synced source.
func ReplaceFileWriteThrough(source, destination string) error {
	from, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}
