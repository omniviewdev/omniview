//go:build windows

package janitor

import "golang.org/x/sys/windows"

// FreeSpace reports the bytes available to the calling user on the volume
// holding path.
func FreeSpace(path string) (uint64, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var avail, total, free uint64
	if lookupErr := windows.GetDiskFreeSpaceEx(p, &avail, &total, &free); lookupErr != nil {
		return 0, lookupErr
	}
	return avail, nil
}
