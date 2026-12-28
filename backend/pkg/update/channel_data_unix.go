//go:build linux || darwin

package update

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// openProfileLock pins the lock inode without following a link. The caller
// must verify that the directory and lock still identify the expected objects.
func openProfileLock(root string, create bool) (*os.File, error) {
	return openLock(filepath.Join(root, ".lock"), create)
}

func openLock(path string, create bool) (*os.File, error) {
	flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW
	if create {
		flags = unix.O_RDWR | unix.O_CREAT | unix.O_CLOEXEC | unix.O_NOFOLLOW
	}
	fd, err := unix.Open(path, flags, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("profile lock is not a regular file")
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func lockMatches(root string, lock *os.File) bool {
	pinned, err := lock.Stat()
	if err != nil {
		return false
	}
	current, err := os.Lstat(filepath.Join(root, ".lock"))
	return err == nil && current.Mode().IsRegular() && os.SameFile(pinned, current)
}

// Probing with an exclusive lock can cause a concurrent profile startup to fail.
func profileLockStatus(string) string { return "unknown" }

func captureProfileIdentity(path string) (os.FileInfo, error) {
	return os.Lstat(path)
}

func openProfileIdentity(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

func deleteInactiveProfile(path string, expected os.FileInfo) error {
	lock, err := openProfileLock(path, true)
	if err != nil {
		return fmt.Errorf("acquire channel data lock: %w", err)
	}
	defer lock.Close()
	current, err := os.Lstat(path)
	if err != nil || !current.IsDir() || !os.SameFile(expected, current) || !lockMatches(path, lock) {
		return fmt.Errorf("channel data or lock changed while acquiring ownership")
	}
	quarantine, err := os.MkdirTemp(filepath.Dir(path), ".omniview-delete-*")
	if err != nil {
		return fmt.Errorf("create channel data quarantine: %w", err)
	}
	isolated := filepath.Join(quarantine, "profile")
	if err := os.Rename(path, isolated); err != nil {
		return fmt.Errorf("isolate channel data: %w", err)
	}
	current, err = os.Lstat(isolated)
	if err != nil || !current.IsDir() || !os.SameFile(expected, current) || !lockMatches(isolated, lock) {
		return fmt.Errorf("channel data or lock changed during isolation; retained at %s", isolated)
	}
	if err := removeIsolatedProfile(isolated, expected); err != nil {
		return fmt.Errorf("delete isolated channel data at %s: %w", isolated, err)
	}
	return nil
}
