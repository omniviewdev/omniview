//go:build darwin && cgo && !ios && !server && !purego

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation
#include <stdlib.h>
#include <string.h>
#import <Foundation/Foundation.h>

static char *ovTemporaryDirectory(void) {
    @autoreleasepool { return strdup(NSTemporaryDirectory().fileSystemRepresentation); }
}
*/
import "C"

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/omniviewdev/omniview/internal/telemetry/crashcapture"
)

// temporaryFileLife is how long macOS keeps a file nobody reads in the temporary directory (com.apple.bsd.dirhelper).
const temporaryFileLife = 3 * 24 * time.Hour

// temporaryDirectory is where Wails keeps the lock file: NSTemporaryDirectory, whatever TMPDIR says.
func temporaryDirectory() string {
	dir := C.ovTemporaryDirectory()
	defer C.free(unsafe.Pointer(dir))
	return C.GoString(dir)
}

// quitCheckedSuffix names, beside the crash directory, the file that says discardFinishedQuit has run for this state directory.
const quitCheckedSuffix = ".quit-checked"

// discardFinishedQuit drops the crash marker of the previous session when that session is known to have quit normally. Earlier builds left a marker after every
// quit on macOS, so it looks once for each state directory: a marker that this build leaves is always reported. Wails removes its single-instance lock file once
// every service has stopped, and a process that crashes, is killed or hangs before then leaves it, so its absence tells the two apart; but macOS clears the
// directory too, at boot and of old files, and then the absence tells nothing and the marker stays.
// The lock is one for each channel: a kill in one state directory is missed when another of the same channel has quit since. Call it before application.New, which makes the lock file again.
func discardFinishedQuit(crashDir, session, uniqueID string) error {
	checked, err := os.OpenFile(crashDir+quitCheckedSuffix, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_ = checked.Close()
	if _, lockErr := os.Lstat(filepath.Join(temporaryDirectory(), uniqueID+".lock")); !errors.Is(lockErr, fs.ErrNotExist) {
		return lockErr
	}
	boot, err := unix.SysctlTimeval("kern.boottime")
	if err != nil {
		return err
	}
	since := time.Now().Add(-temporaryFileLife)
	if booted := time.Unix(boot.Unix()); booted.After(since) {
		since = booted
	}
	return crashcapture.DiscardLatestUnclean(crashDir, session, since)
}
