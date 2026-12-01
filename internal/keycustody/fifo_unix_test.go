//go:build unix

package keycustody

import (
	"context"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A FIFO at the key's path is never opened: the open of a FIFO waits for a writer, and a context cannot end
// that wait. Open and Delete answer ErrDamaged, and leave it as it is.
func TestAFIFOAtTheKeyPathIsNeverOpenedAndIsDamaged(t *testing.T) {
	fixture := newDevelopment(t)
	scope := NewKeyID()
	path := fixture.keyPath(scope)
	require.NoError(t, syscall.Mkfifo(path, 0o600))
	t.Cleanup(func() {
		if release, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0); err == nil {
			_ = release.Close()
		}
	})
	ctx := context.Background()

	for name, call := range map[string]func() error{
		"Open":   func() error { _, err := fixture.custody.Open(ctx, scope); return err },
		"Delete": func() error { return fixture.custody.Delete(ctx, scope) },
		"Create": func() error { _, err := fixture.custody.Create(ctx, scope); return err },
	} {
		t.Run(name, func(t *testing.T) {
			done := make(chan error, 1)
			go func() { done <- call() }()
			select {
			case err := <-done:
				if name == "Create" {
					require.ErrorIs(t, err, ErrKeyExists)
				} else {
					require.ErrorIs(t, err, ErrDamaged)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("%s did not return: it waited on the FIFO", name)
			}
			info, err := os.Lstat(path)
			require.NoError(t, err)
			assert.NotZero(t, info.Mode()&os.ModeNamedPipe, "the FIFO is left as it is")
		})
	}
}
