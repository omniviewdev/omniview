//go:build !production

package crashcapture

import (
	"fmt"
	"os"
	"sync"
	"syscall"
	"time"
)

// envTestCrash makes a development build crash on purpose once crash capture is on, to prove a report is left and collected
// at the next start. A release build (-tags production) has no trigger at all: crash_trigger_release.go.
const envTestCrash = "OMNIVIEW_TEST_CRASH"

type testCrash string

const (
	testCrashPanic          testCrash = "panic"
	testCrashFatal          testCrash = "fatal"
	testCrashSegv           testCrash = "segv"
	testCrashGoroutinePanic testCrash = "goroutine-panic"
)

// parseTestCrash reads the trigger value. An empty or unknown value is no trigger.
func parseTestCrash(value string) (testCrash, bool) {
	switch c := testCrash(value); c {
	case testCrashPanic, testCrashFatal, testCrashSegv, testCrashGoroutinePanic:
		return c, true
	default:
		return "", false
	}
}

// FireTestCrash crashes the process as OMNIVIEW_TEST_CRASH says. It returns when the variable is unset or unknown.
func FireTestCrash(getenv func(string) string) {
	c, ok := parseTestCrash(getenv(envTestCrash))
	if !ok {
		return
	}
	fmt.Fprintf(os.Stderr, "%s=%s: crashing on purpose\n", envTestCrash, c)
	crashNow(c)
}

func crashNow(c testCrash) {
	switch c {
	case testCrashPanic:
		crashPanic()
	case testCrashFatal:
		crashFatal()
	case testCrashSegv:
		crashSegv()
	case testCrashGoroutinePanic:
		crashGoroutinePanic()
	}
}

func crashPanic() { panic("omniview test crash") }

// crashFatal ends with "fatal error: sync: unlock of unlocked mutex", which no recover can catch.
func crashFatal() {
	var mu sync.Mutex
	mu.Unlock()
}

// crashSegv sends the process a SIGSEGV, which the runtime reports as a signal crash (a nil dereference it turns into a panic).
func crashSegv() {
	self, err := os.FindProcess(os.Getpid())
	if err == nil {
		err = self.Signal(syscall.SIGSEGV)
	}
	fmt.Fprintf(os.Stderr, "%s: cannot signal the process: %v\n", envTestCrash, err)
	time.Sleep(time.Minute)
}

func crashGoroutinePanic() {
	go func() { panic("omniview test crash in a goroutine") }()
	time.Sleep(time.Minute)
}
