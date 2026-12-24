//go:build darwin || linux || windows

package diskspace_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/diskspace"
)

func TestAvailableReadsTheFreeSpaceOfTheDiskThatHoldsAPath(t *testing.T) {
	free, err := diskspace.Available(t.TempDir())

	require.NoError(t, err)
	assert.Positive(t, free, "a disk that holds a directory this test just made has room for a file")
}

func TestAvailableSaysSoForAPathThatIsNotThere(t *testing.T) {
	free, err := diskspace.Available(filepath.Join(t.TempDir(), "missing"))

	require.Error(t, err)
	assert.Zero(t, free, "a figure is never given with an error")
}
