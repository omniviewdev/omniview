//go:build darwin || linux

package devcompose

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A FIFO in place of a tarball blocks the first read for ever: the installer's own checks read each input again, so the guard has to stop it.
func TestCheckInputsDoesNotReadAFIFOInPlaceOfATarball(t *testing.T) {
	w, roots, targets := vendoring(t)
	p, err := New(w, roots, targets)
	must(t, err)
	file := filepath.Join(w.Root, pointsFile)
	must(t, os.Remove(file))
	must(t, unix.Mkfifo(file, 0o600))
	done := make(chan error, 1)
	go func() { done <- CheckInputs(p) }()
	select {
	case checkErr := <-done:
		if checkErr == nil || !strings.Contains(checkErr.Error(), "not a regular file") {
			t.Fatalf("a FIFO in place of a tarball was not refused as one: %v", checkErr)
		}
	case <-time.After(10 * time.Second):
		// Let the blocked reader go before the test ends. A write-only open of a FIFO waits for a reader, and the reader may be gone: the open must not wait
		// (it fails with ENXIO then, and there is nothing to release).
		if release, openErr := os.OpenFile(file, os.O_WRONLY|unix.O_NONBLOCK, 0); openErr == nil {
			must(t, release.Close())
		}
		t.Fatal("CheckInputs waited on a FIFO that stands in place of a tarball")
	}
}
