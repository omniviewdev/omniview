package namesearch

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDiskRankRareFacetUsesSelectiveNamePosting(t *testing.T) {
	t.Parallel()
	const decoyPartitions = diskMaxRowReads / diskBitmapRareRows
	// The first partition has no exact posting. Each of the next 64
	// partitions has one exact row, but it doesn't have the required facet.
	const missingPartition = 1
	parts := make([]DiskSearchPartition, missingPartition+decoyPartitions+1)
	for i := range parts {
		parts[i] = DiskSearchPartition{Route: HostContext{Plugin: "fixture", Connection: "local"}, NavigationKind: "pod"}
	}
	store := openRankFixture(t, parts)
	deadline := time.Now().Add(time.Hour)
	for i, part := range parts[:len(parts)-1] {
		rows := make([]DiskRow, diskBitmapRareRows, diskBitmapRareRows+1)
		for j := range rows {
			rows[j] = rankFixtureRow(part, "unrelated", j, deadline)
		}
		if i >= missingPartition {
			wrongKind := rankFixtureRow(part, "zebra", len(rows), deadline)
			wrongKind.Document.Kind = "service"
			rows = append(rows, wrongKind)
		}
		require.Equal(t, len(rows), writeDiskTestPage(t, store, part.ID, rows...).Admitted)
	}
	target := parts[len(parts)-1]
	row := rankFixtureRow(target, "zebra", 0, deadline)
	writeDiskTestPage(t, store, target.ID, row)

	got := testDiskRank(t, store, Query{Text: "kind:pod zebra", Limit: 1, Profile: HostContextProfile}, DiskSearchOptions{Partitions: parts})
	require.False(t, got.Limited)
	require.Len(t, got.Hits, 1)
	require.Equal(t, target.ID, got.Hits[0].Partition)
	require.Equal(t, Exact, got.Hits[0].Hit.Tier)
}

func TestDiskRankOnlyChecksEvidenceForMatches(t *testing.T) {
	t.Parallel()
	parts := []DiskSearchPartition{{Route: HostContext{Plugin: "fixture", Connection: "local"}}}
	store := openRankFixture(t, parts)
	part := parts[0]
	deadline := time.Now().Add(time.Hour)
	// The false positive shares every substring anchor with zebra.
	decoy := rankFixtureRow(part, "zeb-ebr-bra", 0, deadline)
	provisional := rankFixtureRow(part, "prezebrapost", 1, deadline)
	confirmed := rankFixtureRow(part, "zebra", 2, deadline)
	writeDiskTestPage(t, store, part.ID, decoy, provisional, confirmed)

	var unacknowledged []string
	options := DiskSearchOptions{Partitions: parts, Allow: func(_ uint64, row DiskRow) bool {
		if row.Identity == confirmed.Identity {
			return true
		}
		unacknowledged = append(unacknowledged, row.Identity)
		return false
	}}
	got := testDiskRank(t, store, Query{Text: "zebra", Profile: HostContextProfile}, options)
	require.False(t, got.Limited)
	require.Equal(t, []string{provisional.Identity}, unacknowledged)
	require.Len(t, got.Hits, 1)
	require.Equal(t, confirmed.Identity, got.Hits[0].Evidence.Identity)
}
