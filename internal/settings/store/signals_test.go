package store

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestASignalDocumentIsKeptAcrossARestartAndBoundedBeforeItIsRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.db")
	s, err := Open(path)
	require.NoError(t, err)
	missing, err := s.LoadSignalDocument("routes", 8)
	require.NoError(t, err)
	assert.Nil(t, missing)
	require.NoError(t, s.SaveSignalDocument("routes", []byte("document")))
	require.NoError(t, s.SaveCategory("routes", map[string]any{"a": "b"}), "a category of the same name is another thing")
	require.NoError(t, s.Close())

	s, err = Open(path)
	require.NoError(t, err)
	defer s.Close()
	held, err := s.LoadSignalDocument("routes", 8)
	require.NoError(t, err)
	assert.Equal(t, "document", string(held))
	_, err = s.LoadSignalDocument("routes", 7)
	require.Error(t, err, "longer than the limit")

	var none *Store
	_, err = none.LoadSignalDocument("routes", 8)
	require.ErrorIs(t, err, ErrUnavailable)
	require.ErrorIs(t, none.SaveSignalDocument("routes", nil), ErrUnavailable)
}
