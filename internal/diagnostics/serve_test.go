package diagnostics

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
)

type deadListener struct{ net.Listener }

func (deadListener) Accept() (net.Conn, error) { return nil, errors.New("accept failed") }

// An endpoint that no longer answers must not stay advertised.
func TestAFailedServeWithdrawsTheAdvertisement(t *testing.T) {
	root := t.TempDir()
	core, err := New(Options{Directory: filepath.Join(root, "captures"), Identity: Identity{InstanceID: uuid.NewString(), Version: "v", ConfigID: "c"}})
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	runtime := filepath.Join(root, "runtime")
	server, err := StartHTTP(context.Background(), core, HTTPOptions{RuntimeDirectory: runtime, StateRoot: filepath.Join(root, "state"), WorkspaceID: uuid.NewString()})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	discovery := filepath.Join(server.directory, "discovery.json")
	if _, err = os.Stat(discovery); err != nil {
		t.Fatalf("precondition: the endpoint is advertised: %v", err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	server.serve(deadListener{listener})

	if _, err = os.Stat(discovery); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the failed endpoint is still advertised: %v", err)
	}
}
