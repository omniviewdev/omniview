package namesearch

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func BenchmarkDiskPostingBatch(b *testing.B) {
	// Match a full estate inventory page: repeated service stems, distinct
	// four-digit IDs, and shared route, kind, namespace, and alias facets.
	const pageRows = 128
	stems := [...]string{
		"payments-api-", "payments-worker-", "catalog-api-", "frontend-",
		"audit-store-", "metrics-collector-", "storage-controller-", "web-cache-",
	}
	var docs [pageRows]Document
	for i := range docs {
		name := stems[i%len(stems)] + strconv.Itoa(1024+i)
		key := sha256.Sum256([]byte(name))
		docs[i] = Document{
			ID: name, StableKey: hex.EncodeToString(key[:]), Name: name,
			Plugin: "estate-perf", Connection: "cluster-01", Kind: "native::Pod", Namespace: "fixtures",
			Aliases: Context{Kind: "Pod"}, NavigationKind: "native::Pod",
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		var entry diskPostingEntry
		for i := range docs {
			if !entry.prepare(&docs[i]) {
				b.Fatal("valid inventory name rejected")
			}
		}
	}
	b.ReportMetric(pageRows, "rows/op")
}

func TestDiskPostingsForLongUnicodePage(t *testing.T) {
	t.Parallel()
	parts := []DiskSearchPartition{{Route: HostContext{Plugin: "fixture", Connection: "unicode"}}}
	store := openRankFixture(t, parts)
	deadline := time.Now().Add(time.Hour)
	var name strings.Builder
	name.WriteString("Ame\u0301lie\x00")
	for r := '一'; r < '一'+330; r++ {
		name.WriteRune(r)
	}
	name.WriteString("-𐐀lphaStraße")
	long := rankFixtureRow(parts[0], name.String(), 0, deadline)
	long.Document.Aliases.Kind = "Ki\u0301nd-A"
	short := rankFixtureRow(parts[0], "apiZürich-短い", 1, deadline)
	short.Document.Aliases.Kind = "Kind-B"
	require.Equal(t, 2, writeDiskTestPage(t, store, parts[0].ID, long, short).Admitted)

	filter := Context{Kind: "KÍND-A"}
	options := DiskSearchOptions{Partitions: parts}
	probes := []struct {
		text string
		tier Tier
	}{
		{"𐐨lpha straße", TokenPhrase},
		{"straß", AllTokens},
		{string([]rune{'一' + 160, '一' + 161, '一' + 162}), Substring},
	}
	for _, probe := range probes {
		got := testDiskRank(t, store, Query{Text: probe.text, Filter: filter}, options)
		require.False(t, got.Limited)
		require.Len(t, got.Hits, 1, probe.text)
		require.Equal(t, long.Identity, got.Hits[0].Evidence.Identity)
		require.Equal(t, probe.tier, got.Hits[0].Hit.Tier)
	}
	raw := options
	raw.ExactName = name.String()
	require.Len(t, testDiskRank(t, store, Query{Filter: filter}, raw).Hits, 1)

	long.Run++
	long.Document.Name, long.Document.Aliases.Kind = "serviceÅngström", "Kind-C"
	short.Run++
	short.Document.Name = "apiZürich-中間"
	require.Equal(t, 2, writeDiskTestPage(t, store, parts[0].ID, long, short).Admitted)
	require.Empty(t, testDiskRank(t, store, Query{Filter: filter}, raw).Hits)
	checkDiskPosting(t, store, parts[0].ID, "strasse", false)
	got := testDiskRank(t, store, Query{Text: "ångstr", Filter: Context{Kind: "kind-c"}}, options)
	require.Len(t, got.Hits, 1)
	require.Equal(t, long.Identity, got.Hits[0].Evidence.Identity)
	got = testDiskRank(t, store, Query{Text: "zür", Filter: Context{Kind: "kind-b"}}, options)
	require.Len(t, got.Hits, 1)
	require.Equal(t, short.Identity, got.Hits[0].Evidence.Identity)
}

func TestDiskPostingsLargeFacetDoesNotRejectSibling(t *testing.T) {
	t.Parallel()
	parts := []DiskSearchPartition{{Route: HostContext{Plugin: "fixture", Connection: "local"}}}
	store := openRankFixture(t, parts)
	part := parts[0]
	deadline := time.Now().Add(time.Hour)
	oversized := rankFixtureRow(part, "oversized", 0, deadline)
	// Escaping would make this facet wider than bbolt's key limit.
	oversized.Document.Kind = strings.Repeat("\x00", 17_000)
	sibling := rankFixtureRow(part, "normal", 1, deadline)
	writeDiskTestPage(t, store, part.ID, oversized, sibling)

	options := DiskSearchOptions{Partitions: parts}
	got := testDiskRank(t, store, Query{Text: sibling.Document.Name, Profile: HostContextProfile}, options)
	require.False(t, got.Limited)
	require.Len(t, got.Hits, 1)
	require.Equal(t, sibling.Identity, got.Hits[0].Evidence.Identity)
}
