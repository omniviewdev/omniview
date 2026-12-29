package diagnostics

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
)

// dyingListener accepts nothing, and fails once die is closed.
type dyingListener struct {
	net.Listener
	die chan struct{}
}

func (l dyingListener) Accept() (net.Conn, error) {
	<-l.die
	return nil, errors.New("accept failed")
}

// An endpoint that no longer answers must not stay advertised, nor say where it listened.
func TestAFailedServeWithdrawsTheAdvertisement(t *testing.T) {
	root := t.TempDir()
	core, err := New(Options{Directory: filepath.Join(root, "captures"), Identity: Identity{InstanceID: uuid.NewString(), Version: "v", ConfigID: "c"}})
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	die := make(chan struct{})
	options := HTTPOptions{RuntimeDirectory: filepath.Join(root, "runtime"), StateRoot: filepath.Join(root, "state"), WorkspaceID: uuid.NewString()}
	options.listen = func(network, address string) (net.Listener, error) {
		listener, listenErr := net.Listen(network, address)
		return dyingListener{listener, die}, listenErr
	}
	server, err := StartHTTP(context.Background(), core, options)
	if err != nil {
		t.Fatal(err)
	}
	discovery := filepath.Join(server.directory, "discovery.json")
	if _, err = os.Stat(discovery); err != nil || server.Address() == "" {
		t.Fatalf("precondition: the endpoint is advertised: %v", err)
	}

	close(die)

	select {
	case <-server.done:
	case <-time.After(10 * time.Second):
		t.Fatal("the failed endpoint was not closed")
	}
	// Waits for the closing that the failure began.
	if err = server.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(discovery); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the failed endpoint is still advertised: %v", err)
	}
	if address := server.Address(); address != "" {
		t.Errorf("the failed endpoint still has the address %s", address)
	}
}
