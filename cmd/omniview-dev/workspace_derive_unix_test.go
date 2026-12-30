//go:build !windows

package main

import (
	"context"
	"io"
	"net"
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devworkspace"
)

// The probe ends when the process is terminated, and says so. The registry check is held in flight by a proxy that takes the connection and never answers, and the
// test's own handler keeps the process alive whatever the code under test does with the signal: derivation that does not listen for it only ends at the registry
// check's own limit, with another sentence.
func TestDeriveLinkEvidenceEndsWhenTheProcessIsTerminated(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	connected := make(chan struct{}, 1)
	go func() {
		var held []net.Conn
		defer func() {
			for _, connection := range held {
				_ = connection.Close()
			}
		}()
		for {
			connection, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			held = append(held, connection)
			select {
			case connected <- struct{}{}:
			default:
			}
		}
	}()
	t.Cleanup(func() { _ = listener.Close() })
	t.Setenv("HTTPS_PROXY", "http://"+listener.Addr().String())
	for _, name := range []string{"https_proxy", "HTTP_PROXY", "http_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(name, "")
	}
	survive := make(chan os.Signal, 1)
	signal.Notify(survive, syscall.SIGTERM)
	defer signal.Stop(survive)
	done := make(chan error, 1)
	collection := t.TempDir()
	go func() {
		_, deriveErr := deriveLinkEvidence(context.Background(), collection, devworkspace.LaunchOptions{}, io.Discard)
		done <- deriveErr
	}()
	select {
	case <-connected:
	case deriveErr := <-done:
		t.Fatalf("derivation exited before contacting the registry proxy: %v", deriveErr)
	case <-time.After(time.Minute):
		t.Fatal("the registry check never reached the proxy")
	}

	require.NoError(t, syscall.Kill(syscall.Getpid(), syscall.SIGTERM))

	select {
	case deriveErr := <-done:
		require.ErrorContains(t, deriveErr, "it was interrupted")
	case <-time.After(time.Minute):
		t.Fatal("derivation did not end")
	}
}
