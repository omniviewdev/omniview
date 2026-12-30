package contractindex

import (
	"bytes"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/contract"
)

const (
	maxSnapshotBytes = 1 << 20
	maxFolderBytes   = 4 << 20
)

// committed is the index file as the SDK's strict reader takes it.
func committed(t *testing.T) contract.Index {
	t.Helper()
	index, err := contract.ParseIndex(indexDocument)
	require.NoError(t, err)
	return index
}

// TestCommittedFilesAreTheSDKsBytes proves that the generator, which is not written in Go, writes exactly what the SDK
// writes and accepts.
func TestCommittedFilesAreTheSDKsBytes(t *testing.T) {
	index := committed(t)
	assert.Equal(t, "host", index.Build.Owner)
	assert.Equal(t, "dev", index.Build.Version)
	assert.Empty(t, index.Build.Commit)
	written, err := contract.MarshalIndex(index)
	require.NoError(t, err)
	assert.True(t, bytes.Equal(written, indexDocument), "index.json is not as MarshalIndex writes it")
	assert.LessOrEqual(t, len(indexDocument), contract.MaxIndexBytes)

	files, err := fs.ReadDir(Snapshots(), ".")
	require.NoError(t, err)
	require.Len(t, files, len(index.Surfaces))
	total := 0
	for _, row := range index.Surfaces {
		assert.Contains(t, row.ID, "host/")
		data, readErr := fs.ReadFile(Snapshots(), contract.SnapshotFile(row.ID))
		require.NoError(t, readErr, row.ID)
		total += len(data)
		assert.LessOrEqual(t, len(data), maxSnapshotBytes, row.ID)
		snapshot, parseErr := contract.ParseSnapshot(data)
		require.NoError(t, parseErr, row.ID)
		require.NoError(t, contract.ValidateSnapshot(snapshot), row.ID)
		marshaled, marshalErr := contract.MarshalSnapshot(snapshot)
		require.NoError(t, marshalErr, row.ID)
		assert.True(t, bytes.Equal(marshaled, data), "%s is not as MarshalSnapshot writes it", row.ID)
		assert.Equal(t, contract.ItemsDigest(snapshot.Items), snapshot.Digest, row.ID)

		structural := []contract.Item{}
		for _, item := range snapshot.Items {
			if !contract.IsDetail(item.Key) {
				structural = append(structural, item)
			}
		}
		snapshot.Items = structural
		assert.Equal(t, snapshot, row, "the row of %s is its snapshot without the detail", row.ID)
	}
	assert.LessOrEqual(t, total, maxFolderBytes)
}

// TestSharedSpecifiersAreTheWindowsList holds the Go side of the shared list to the file the window is built from.
func TestSharedSpecifiersAreTheWindowsList(t *testing.T) {
	source, err := os.ReadFile("../../../ui-next/plugins/loader/specifiers.ts")
	require.NoError(t, err)
	_, list, found := strings.Cut(string(source), "export const SHARED_SPECIFIERS_V1 = [")
	require.True(t, found)
	list, _, found = strings.Cut(list, "] as const;")
	require.True(t, found)
	var window []string
	for _, match := range regexp.MustCompile(`(?m)^\s*'([^']+)',`).FindAllStringSubmatch(list, -1) {
		window = append(window, match[1])
	}
	require.NotEmpty(t, window)

	shared, err := SharedSpecifiers()
	require.NoError(t, err)
	assert.ElementsMatch(t, window, shared)
}

func TestIndexAddsTheSDKRows(t *testing.T) {
	sdk, err := contract.SDKIndex()
	require.NoError(t, err)
	merged, err := Index()
	require.NoError(t, err)
	host := committed(t)
	assert.Equal(t, host.Build, merged.Build)
	assert.Equal(t, append(append([]contract.Snapshot{}, host.Surfaces...), sdk.Surfaces...), merged.Surfaces)
}

// TestCheckAgainstTheHostFolder holds that a plugin's use of an export and of a member of the kit is answered from the
// embedded files, and that an absent member is refused and not passed.
func TestCheckAgainstTheHostFolder(t *testing.T) {
	index, err := Index()
	require.NoError(t, err)
	check := func(items ...string) contract.VerifyReport {
		return contract.CheckWithFolder(contract.Facts{
			Format: contract.FactsFormat,
			Plugin: contract.Plugin{ID: "acme", Version: "1.0.0"},
			Uses:   []contract.Use{{Surface: "host/kit@0", Required: 0, Items: items}},
		}, index, Snapshots())
	}

	passed := check("export:DataTable", "member:DataTableProps.columns")
	assert.Equal(t, contract.VerifyPass, passed.Verdict, "%+v", passed.Findings)

	refused := check("export:DataTable", "member:DataTableProps.widgets")
	require.Equal(t, contract.VerifyFail, refused.Verdict, "%+v", refused.Findings)
	require.Len(t, refused.Findings, 1)
	assert.Equal(t, "K004", refused.Findings[0].Rule)
}
