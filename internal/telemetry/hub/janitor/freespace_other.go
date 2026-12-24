//go:build !(linux || darwin || freebsd || windows)

package janitor

// FreeSpace has no lookup on this platform; the janitor then stays in
// LevelNormal.
func FreeSpace(string) (uint64, error) { return 0, ErrFreeSpaceUnknown }
