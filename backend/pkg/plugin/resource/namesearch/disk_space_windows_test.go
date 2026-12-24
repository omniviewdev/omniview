package namesearch

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

func TestDiskStoreReadableAfterWindowsGrowthFailure(t *testing.T) {
	t.Parallel()
	disk, path := openTestDisk(t)
	partition := diskTestPartition(t, disk)
	deadline := time.Now().Add(time.Hour)
	committed := testDiskDocument("zebra", 1, deadline)
	writeDiskTestPage(t, disk, partition, committed)
	proof := diskTestIdentity(t, disk, partition, committed.Identity)
	previousSize := diskTestFileSize(t, path)

	rows := make([]DiskRow, 16)
	rows[0] = committed
	rows[0].Document.Name = "replacement"
	rows[0].Incarnation = "replacement"
	for i := 1; i < len(rows); i++ {
		rows[i] = testDiskDocument("candidate-"+strconv.Itoa(i), 1, deadline)
		rows[i].Identity += strings.Repeat("x", diskPageSize)
	}
	disk.mapping.resize = func(file *os.File, size int64) error {
		if size > previousSize {
			// A growth can reach the file before mapping the larger extent fails.
			if err := file.Truncate(size); err != nil {
				return err
			}
			return &os.PathError{Op: "truncate", Path: file.Name(), Err: windows.ERROR_DISK_FULL}
		}
		return file.Truncate(size)
	}
	refused := writeDiskTestPage(t, disk, partition, rows...)
	require.True(t, refused.Quota)
	require.Zero(t, refused.Admitted)
	require.Equal(t, 1, refused.Retained)
	require.Equal(t, previousSize, diskTestFileSize(t, path))
	options := DiskSearchOptions{Partitions: []DiskSearchPartition{{ID: partition, Route: HostContext{Plugin: "p", Connection: "c"}}}}
	got := testDiskRank(t, disk, Query{Text: "zebra", Profile: HostContextProfile}, options)
	require.False(t, got.Limited)
	require.Len(t, got.Hits, 1)
	require.Equal(t, proof.Document.ID, got.Hits[0].Evidence.Document.ID)
	require.Equal(t, proof.Revision, got.Hits[0].Evidence.Revision)

	disk.mapping.resize = (*os.File).Truncate
	require.Equal(t, len(rows), writeDiskTestPage(t, disk, partition, rows...).Admitted)
	checkDiskHandleAbsent(t, disk, proof.Document.ID)
	got = testDiskRank(t, disk, Query{Text: "replacement", Profile: HostContextProfile}, options)
	require.Len(t, got.Hits, 1)
	require.Equal(t, rows[0].Incarnation, got.Hits[0].Evidence.Incarnation)
}
