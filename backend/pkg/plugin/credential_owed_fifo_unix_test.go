//go:build !windows

package plugin

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A list that is a pipe is never opened: the open of a pipe waits for a writer, and nothing can end that wait. And a list
// that others can read is not private: it is not trusted, as a store file that is not private is not.
func TestAListThatIsAPipeOrIsNotPrivateCannotBeRead(t *testing.T) {
	cases := map[string]func(t *testing.T, path string){
		"a pipe": func(t *testing.T, path string) {
			require.NoError(t, makeFIFO(path))
			t.Cleanup(func() {
				if release, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0); err == nil {
					_ = release.Close()
				}
			})
		},
		"a file that others can read": func(t *testing.T, path string) {
			require.NoError(t, os.WriteFile(path, canonicalOwed("flux"), 0o644))
			require.NoError(t, os.Chmod(path, 0o644))
		},
	}
	for name, damage := range cases {
		t.Run(name, func(t *testing.T) {
			s := newReadyScenario(t)
			path := filepath.Join(s.root(), owedFile)
			damage(t, path)
			before := listState(t, path)

			done := make(chan error, 1)
			go func() {
				_, err := s.records.OwnerView(context.Background(), uninstalledPlugin)
				done <- err
			}()
			select {
			case err := <-done:
				require.ErrorIs(t, err, ErrOwedListUnreadable)
			case <-time.After(30 * time.Second):
				// Only the backstop that fails the test: what decides it is the call, which returns.
				t.Fatal("OwnerView did not return: it waited on the list")
			}

			assert.Equal(t, before, listState(t, path), "the list is left as it is")
		})
	}
}
