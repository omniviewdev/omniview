//go:build unix

package resource

import (
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// The record is read at startup, and a file that is not the record must never stop the host from starting or make it read more than the
// record may be.

func TestTheRecordIsNotReadFromAPipeThatWouldWaitForAWriter(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	require.NoError(t, syscall.Mkfifo(root.ResolvePath(graphHistoryDetailsFile), 0o600))
	opened := make(chan *GraphHistoryDetailsRecord, 1)
	go func() { opened <- NewGraphHistoryDetailsRecord(root, logging.NewNop()) }()

	select {
	case record := <-opened:
		assert.Empty(t, record.listing(), "the host starts without a record")
		assert.Len(t, detailsFileNames(t, root), 1, "and the file is moved aside")
	case <-time.After(5 * time.Second):
		// Open the pipe for writing, so that the reader that waits for it ends with the test.
		if writer, err := os.OpenFile(root.ResolvePath(graphHistoryDetailsFile), os.O_WRONLY, 0); err == nil {
			_ = writer.Close()
		}
		t.Fatal("the host waited for a writer of a pipe at startup")
	}
}

func TestTheRecordIsNotReadFromAFileLargerThanItMayBe(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	file, err := root.OpenFile(graphHistoryDetailsFile, os.O_WRONLY|os.O_CREATE, 0o600)
	require.NoError(t, err)
	require.NoError(t, file.Truncate(graphHistoryDetailsFileBytes+1))
	require.NoError(t, file.Close())

	record := NewGraphHistoryDetailsRecord(root, logging.NewNop())

	assert.Empty(t, record.listing())
	names := detailsFileNames(t, root)
	require.Len(t, names, 1)
	assert.True(t, appstate.IsQuarantineName(names[0]), "it is moved aside without being read")
}
