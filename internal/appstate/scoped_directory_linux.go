package appstate

import (
	"errors"
	"os"
	"runtime"

	"golang.org/x/sys/unix"
)

func renameDirectoryAtNoReplace(oldfd int, oldpath string, newfd int, newpath string) error {
	return unix.Renameat2(oldfd, oldpath, newfd, newpath, unix.RENAME_NOREPLACE)
}

// birthTime is zero where the filesystem keeps none, and where the kernel or a sandbox has no statx.
func birthTime(file *os.File, _ *unix.Stat_t) (int64, error) {
	var stat unix.Statx_t
	err := unix.Statx(int(file.Fd()), "", unix.AT_EMPTY_PATH, unix.STATX_BTIME, &stat)
	runtime.KeepAlive(file)
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EPERM) {
		return 0, nil
	}
	if err != nil || stat.Mask&unix.STATX_BTIME == 0 {
		return 0, err
	}
	const nanosecondsPerSecond = 1_000_000_000
	return stat.Btime.Sec*nanosecondsPerSecond + int64(stat.Btime.Nsec), nil
}
