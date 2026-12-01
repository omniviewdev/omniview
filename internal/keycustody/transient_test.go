package keycustody

import (
	"errors"
	"io/fs"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A failure that a later call may not meet says nothing about the key file: the key is unavailable now, and is not
// reported as damaged.
func TestAFailureOfTheFileSystemThatIsTransientIsUnavailableAndNotADamagedKey(t *testing.T) {
	for _, cause := range []error{syscall.EMFILE, syscall.ENFILE, syscall.EINTR, syscall.EIO, syscall.ENOMEM, syscall.EAGAIN} {
		require.ErrorIs(t, openError(&fs.PathError{Op: "open", Path: "a path", Err: cause}), ErrUnavailable)
		assert.True(t, transient(cause))
	}
	require.ErrorIs(t, openError(errors.New("anything else")), ErrDamaged, "any other failure to open stays damaged")
	assert.False(t, transient(nil))
}
