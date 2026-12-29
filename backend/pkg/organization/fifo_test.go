//go:build !windows

package organization

import (
	"os"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A pipe in the place of the file would be waited for without end.
func TestAPipeInThePlaceOfTheFileIsNotRead(t *testing.T) {
	r := protected(t)
	r.Close()
	require.NoError(t, os.Remove(r.path(FileName)))
	require.NoError(t, syscall.Mkfifo(r.path(FileName), 0o600))
	_, err := r.open()
	assert.ErrorContains(t, err, "not a regular file")
}
