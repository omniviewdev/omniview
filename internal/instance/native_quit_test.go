package instance

import (
	"os"
	"syscall"
	"testing"

	"github.com/omniviewdev/omniview/internal/devsession"
)

func TestNativeQuitExcludesSignalDrivenAndIncompleteShutdown(t *testing.T) {
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			var quit NativeQuit
			quit.Start(devsession.ProcessBridgeConfig{})
			defer quit.Close()
			quit.signals <- sig
			if !quit.ShouldQuit() || quit.completed() {
				t.Fatal("signal must allow graceful shutdown without certifying a desktop quit")
			}
		})
	}
	var quit NativeQuit
	quit.Start(devsession.ProcessBridgeConfig{})
	defer quit.Close()
	if quit.completed() {
		t.Fatal("shutdown without a quit decision was certified")
	}
}
