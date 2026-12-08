package diskspace

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// Available returns the bytes that the calling user can still write on the disk that holds path.
func Available(path string) (uint64, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, fmt.Errorf("read the free space of a disk: %w", err)
	}
	var available uint64
	if err := windows.GetDiskFreeSpaceEx(name, &available, nil, nil); err != nil {
		return 0, fmt.Errorf("read the free space of a disk: %w", err)
	}
	return available, nil
}
