package testexec_test

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"

	"github.com/omniviewdev/omniview/backend/internal/testexec"
)

// A written file runs at once, also while other goroutines fork: with os.WriteFile in its place Linux answers "text
// file busy" within the first few files.
func TestAWrittenFileRunsWhileOtherGoroutinesFork(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script is not run by Windows")
	}
	dir := t.TempDir()
	stop := make(chan struct{})
	var forks sync.WaitGroup
	for range 8 {
		forks.Add(1)
		go func() {
			defer forks.Done()
			for {
				select {
				case <-stop:
					return
				default:
					_ = exec.Command("/bin/sh", "-c", ":").Run()
				}
			}
		}()
	}
	defer func() {
		close(stop)
		forks.Wait()
	}()

	for i := range 100 {
		script := filepath.Join(dir, strconv.Itoa(i))
		if err := testexec.WriteFile(script, []byte("#!/bin/sh\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := exec.Command(script).Run(); err != nil {
			t.Fatalf("file %d: %v", i, err)
		}
	}
}
