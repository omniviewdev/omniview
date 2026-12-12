package namesearch

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func openRankFixture(t testing.TB, routes []DiskSearchPartition) *DiskStore {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "rank-*.db")
	if err != nil {
		t.Fatal(err)
	}
	store, err := OpenDiskStore(file, DiskConfig{MaxBytes: 512 << 20, MaxOwnerBytes: 0})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	for i := range routes {
		routes[i].ID, err = store.NewPartition(t.Context(), t.Name())
		if err != nil {
			t.Fatal(err)
		}
	}
	return store
}

type diskRankFixture func(int) (DiskSearchPartition, DiskRow)

func writeRankFixture(t testing.TB, store *DiskStore, count int, fixture diskRankFixture) {
	t.Helper()
	pages := make(map[uint64][]DiskRow)
	write := func(partition uint64, rows []DiskRow) {
		report, err := store.WritePage(t.Context(), partition, rows)
		if err != nil || report.Admitted != len(rows) || report.Omitted != 0 {
			t.Fatalf("writing %d rows: %+v, %v", len(rows), report, err)
		}
	}
	for i := range count {
		part, row := fixture(i)
		page := pages[part.ID]
		page = append(page, row)
		if len(page) == maxDiskPageRows {
			write(part.ID, page)
			page = page[:0]
		}
		pages[part.ID] = page
	}
	for partition, rows := range pages {
		if len(rows) != 0 {
			write(partition, rows)
		}
	}
}

func testDiskRank(t testing.TB, store *DiskStore, q Query, options DiskSearchOptions) DiskResult {
	t.Helper()
	ctx := t.Context()
	var out DiskResult
	err := store.View(ctx, func(read *DiskRead) error {
		var err error
		out, err = read.Search(ctx, q, options)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func checkDiskRank(t testing.TB, store *DiskStore, count int, fixture diskRankFixture, q Query, options DiskSearchOptions) DiskResult {
	t.Helper()
	got := testDiskRank(t, store, q, options)
	oracle := q
	if oracle.Allow == nil {
		// The chosen partitions are hard scope, including for a textless query.
		oracle.Allow = func(string) bool { return true }
	}
	want := Select(oracle, func(yield func(Document) bool) {
		for i := range count {
			part, row := fixture(i)
			if options.ExactName != "" && row.Document.Name != options.ExactName ||
				options.Allow != nil && !options.Allow(part.ID, row) {
				continue
			}
			if !yield(row.Document) {
				return
			}
		}
	})
	if got.Limited || got.NameWordCount != want.NameWordCount || len(got.Hits) != len(want.Hits) {
		t.Fatalf("%q: got %d hits (limited=%v, words=%d, examined=%d), want %d (words=%d)",
			q.Text, len(got.Hits), got.Limited, got.NameWordCount, got.Examined, len(want.Hits), want.NameWordCount)
	}
	for i, m := range got.Hits {
		// The store assigns its own handles. Fixture stable keys are distinct.
		if h := want.Hits[i]; m.Hit.Tier != h.Tier || m.Hit.rank != h.rank {
			t.Fatalf("%q: hit %d = %q/%s (%+v), want %q/%s (%+v)", q.Text, i,
				m.Evidence.Document.Name, m.Hit.Tier, m.Hit.rank, h.rank.name, h.Tier, h.rank)
		}
	}
	return got
}

func rankFixtureRow(part DiskSearchPartition, name string, n int, expires time.Time) DiskRow {
	// A reproducible mix spreads equal names across different comparator ties.
	stable := fmt.Sprintf("%08x", uint32(n)*2654435761)
	return DiskRow{Run: 1, ExpiresAt: expires, Identity: strconv.Itoa(n), Document: Document{
		ID: stable, StableKey: stable, Name: name, Plugin: part.Route.Plugin, Connection: part.Route.Connection,
		Kind: part.NavigationKind, NavigationKind: part.NavigationKind,
	}}
}

func TestDiskRankMatchesSelectWithContext(t *testing.T) {
	parts := []DiskSearchPartition{
		{Route: HostContext{Plugin: "alpha", Connection: "west"}, NavigationKind: "native::pod"},
		{Route: HostContext{Plugin: "Alpha", Connection: "west"}, NavigationKind: "native::pod"},
		{Route: HostContext{Plugin: "Alpha", Connection: "west"}, NavigationKind: "native::service"},
		{Route: HostContext{Plugin: "Alpha", Connection: "West"}, NavigationKind: "native::pod"},
	}
	store := openRankFixture(t, parts)
	names := [...]string{
		"payments", "Payments", "payments-blue", "payments-staging", "blue-Payments-API", "API-v2-payments",
		"audit-payments-API-worker", "billing-api-v2", "paymants-API", "blue-pyaments-api", "api-PaymentS",
		"blue-paymentsapi", "green-paymentsapi", "Éclair-API", "blue-E\u0301clair-api", "cache-éclira-api",
		"cou-nt", "count-adapter", "catalog-warm", "odd\x00colon", "A\x00BCD", "cache-你好世界",
	}
	expires := time.Now().Add(time.Hour)
	fixture := func(i int) (DiskSearchPartition, DiskRow) {
		x := uint32(i+1) * 2654435761
		x ^= x >> 11
		part := parts[(x>>10)%uint32(len(parts))]
		name := names[x%uint32(len(names))]
		if x%3 == 0 {
			name += "-" + strconv.Itoa(i%17)
		}
		row := rankFixtureRow(part, name, i, expires)
		row.Document.Namespace = [...]string{"prod", "Prod", "staging", ""}[(x>>16)%4]
		row.Document.Aliases.Namespace = [...]string{"production", "prod-east", "", "prod"}[(x>>17)%4]
		row.Document.Aliases.Kind = strings.TrimPrefix(part.NavigationKind, "native::")
		row.Document.Signals = Signals{Usage: x % 11, UpdatedAt: int64(x >> 24)}
		return part, row
	}
	const count = 1600
	writeRankFixture(t, store, count, fixture)
	base := Query{Limit: 17, Profile: HostContextProfile, HostContext: HostContext{Plugin: "Alpha", Connection: "west", Scope: "Prod"},
		ActiveKind: "native::pod", KindPriorities: map[string]KindPriority{"native::pod": LowKindPriority, "native::service": HighKindPriority}}
	options := DiskSearchOptions{Partitions: parts}
	for _, text := range []string{
		"payments", "payments-B", "api paym", "payments api", "prod payments", "kind:pod ns:prod payments",
		"namespace:production api", "conn:west", "paymants", "pyamants", "écliar", "éclair", "count", "\x00", "你好世",
	} {
		t.Run(text, func(t *testing.T) {
			q := base
			q.Text = text
			checkDiskRank(t, store, count, fixture, q, options)
		})
	}
	t.Run("baseline signals and aliases", func(t *testing.T) {
		q := Query{Text: "kind:pod", Context: Context{Plugin: "ALPHA", Namespace: "prod"}, Limit: 18}
		checkDiskRank(t, store, count, fixture, q, options)
	})
	t.Run("byte exact native ID and plugin", func(t *testing.T) {
		q := base
		q.ExactPlugin = "Alpha"
		options.ExactName = "Payments"
		got := checkDiskRank(t, store, count, fixture, q, options)
		for _, hit := range got.Hits {
			if hit.Evidence.Document.Name != "Payments" || hit.Evidence.Document.Plugin != "Alpha" {
				t.Fatalf("received differently spelled row: %s / %s", hit.Evidence.Document.Plugin, hit.Evidence.Document.Name)
			}
		}
	})
}

const diskRankTail = "prefix-routzzworker-tail"

func openDiskRankTailFixture(t testing.TB, count int) (*DiskStore, diskRankFixture, DiskSearchOptions) {
	t.Helper()
	parts := []DiskSearchPartition{{Route: HostContext{Plugin: "fixture", Connection: "local"}}}
	store := openRankFixture(t, parts)
	expires := time.Now().Add(time.Hour)
	fixture := func(i int) (DiskSearchPartition, DiskRow) {
		name := "zz-rout" + strconv.Itoa(i+100_000)
		if i == count-1 {
			name = diskRankTail
		}
		return parts[0], rankFixtureRow(parts[0], name, i, expires)
	}
	writeRankFixture(t, store, count, fixture)
	return store, fixture, DiskSearchOptions{Partitions: parts}
}

func TestDiskRankTailMatchesSelect(t *testing.T) {
	const count = diskMaxRowReads + 1
	store, fixture, options := openDiskRankTailFixture(t, count)
	checkDiskRankTailCoverage(t, store, count, fixture, options)
}

func checkDiskRankTailCoverage(t testing.TB, store *DiskStore, count int, fixture diskRankFixture, options DiskSearchOptions) {
	t.Helper()
	checkDiskRankTailTrials(t, store, count, fixture, options)
	checkDiskRankCommonBounds(t, store, count, fixture, options)
	common := Query{Text: "rout", Profile: HostContextProfile, Limit: 20}
	options.Allow = func(_ uint64, row DiskRow) bool {
		n, _ := strconv.Atoi(row.Identity)
		return n >= 80
	}
	checkDiskRank(t, store, count, fixture, common, options)
	options.Allow = func(uint64, DiskRow) bool { return false }
	partial := testDiskRank(t, store, common, options)
	if !partial.Limited || len(partial.Hits) != 0 {
		t.Fatalf("denied rows must never escape a bounded search: %+v", partial)
	}
}

func checkDiskRankTailTrials(t testing.TB, store *DiskStore, count int, fixture diskRankFixture, options DiskSearchOptions) {
	t.Helper()
	for _, trial := range []struct {
		text string
		tier Tier
	}{
		{diskRankTail, Exact}, {"prefix-routzzwork", NamePrefix}, {"routzz", AllTokens},
		{"zzwork", Substring}, {"prefix-routzzwokrer-tail", Typo}, {"routzzworker", TokenPhrase},
	} {
		q := Query{Text: trial.text, Profile: HostContextProfile, Limit: 20}
		got := checkDiskRank(t, store, count, fixture, q, options)
		if len(got.Hits) != 1 || got.Hits[0].Hit.Tier != trial.tier || got.Hits[0].Evidence.Document.Name != diskRankTail {
			t.Fatalf("%q did not find the late %s match: %+v", trial.text, trial.tier, got.Hits)
		}
	}
}

func checkDiskRankCommonBounds(t testing.TB, store *DiskStore, count int, fixture diskRankFixture, options DiskSearchOptions) {
	t.Helper()
	for _, text := range []string{"rout", "out"} {
		common := Query{Text: text, Profile: HostContextProfile, Limit: 20}
		got := checkDiskRank(t, store, count, fixture, common, options)
		if got.Examined > 2*common.Limit {
			t.Fatalf("%q scored %d rows for %d hits", text, got.Examined, common.Limit)
		}
	}
}

func TestDiskRankDistinctAddressBeforeLimit(t *testing.T) {
	parts := []DiskSearchPartition{
		{Route: HostContext{Plugin: "alpha", Connection: "west"}},
		{Route: HostContext{Plugin: "alpha", Connection: "west"}},
	}
	store := openRankFixture(t, parts)
	expires := time.Now().Add(time.Hour)
	fixture := func(i int) (DiskSearchPartition, DiskRow) {
		part := parts[i%len(parts)]
		row := rankFixtureRow(part, "service", i, expires)
		row.Document.StableKey = []string{"a", "b", "c"}[i]
		if i < 2 {
			row.Identity = "duplicate"
		}
		return part, row
	}
	writeRankFixture(t, store, 3, fixture)
	options := DiskSearchOptions{Partitions: []DiskSearchPartition{parts[1], parts[0]}}
	got := testDiskRank(t, store, Query{Text: "service", Limit: 2, Profile: HostContextProfile}, options)
	if got.Limited || len(got.Hits) != 2 || got.Hits[0].Partition != parts[0].ID || got.Hits[1].Evidence.Identity != "2" {
		t.Fatalf("top two distinct authorized addresses: %+v", got)
	}
}

func TestDiskRankLongNameAndReplacement(t *testing.T) {
	parts := []DiskSearchPartition{{Route: HostContext{Plugin: "fixture", Connection: "long"}}}
	store := openRankFixture(t, parts)
	expires := time.Now().Add(time.Hour)
	common := strings.Repeat("x", diskRankNameBytes)
	long := make([]byte, maxNameBytes)
	x := uint32(1)
	for i := range long {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		long[i] = 33 + byte(x%94)
	}
	fixture := func(i int) (DiskSearchPartition, DiskRow) {
		name := []string{common + "z", common + "a", string(long)}[i]
		row := rankFixtureRow(parts[0], name, i, expires)
		row.Document.StableKey = []string{"a", "z", "opaque"}[i]
		return parts[0], row
	}
	writeRankFixture(t, store, 3, fixture)
	options := DiskSearchOptions{Partitions: parts}
	got := checkDiskRank(t, store, 3, fixture, Query{Text: common, Limit: 1, Profile: HostContextProfile}, options)
	if len(got.Hits) != 1 || got.Hits[0].Evidence.Document.Name != common+"a" {
		t.Fatalf("bounded rank dropped lexicographically earlier long name: %+v", got.Hits)
	}
	_, row := fixture(2)
	row.Run++
	row.Incarnation = "replacement"
	report, err := store.WritePage(t.Context(), parts[0].ID, []DiskRow{row})
	if err != nil || !report.Replaced || report.Admitted != 1 {
		t.Fatalf("replacing valid long opaque identity: %+v, %v", report, err)
	}
	options.ExactName = row.Document.Name
	got = testDiskRank(t, store, Query{Limit: 1, Profile: HostContextProfile}, options)
	if got.Limited || len(got.Hits) != 1 || got.Hits[0].Evidence.Incarnation != "replacement" {
		t.Fatalf("long name did not return its new proof: %+v", got)
	}
}

func TestDiskRankCanceled(t *testing.T) {
	parts := []DiskSearchPartition{{Route: HostContext{Plugin: "alpha", Connection: "west"}}}
	store := openRankFixture(t, parts)
	ctx, cancel := context.WithCancel(t.Context())
	err := store.View(t.Context(), func(r *DiskRead) error {
		cancel()
		got, err := r.Search(ctx, Query{Text: "service", Profile: HostContextProfile}, DiskSearchOptions{Partitions: parts})
		if !got.Limited || len(got.Hits) != 0 {
			t.Fatalf("canceled query reported full coverage: %+v", got)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDiskRankSelectiveEvidenceAfterDecoys(t *testing.T) {
	for _, tc := range []struct {
		name, decoy, tail, query string
		count                    int
	}{
		{"qualifying prefix despite gram collisions", "x-rout00routzz00-", "cloud-tail-routzzworker-long", "routzz", 4501},
		{"repeated term across stages", "zz-alpha-router-", "longer-tail-alpha-alpha-routerworker", "alpha alpha router", 2501},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parts := []DiskSearchPartition{{Route: HostContext{Plugin: "fixture", Connection: "local"}}}
			store := openRankFixture(t, parts)
			expires := time.Now().Add(time.Hour)
			fixture := func(i int) (DiskSearchPartition, DiskRow) {
				name := tc.decoy + strconv.Itoa(100_000+i)
				if i == tc.count-1 {
					name = tc.tail
				}
				return parts[0], rankFixtureRow(parts[0], name, i, expires)
			}
			writeRankFixture(t, store, tc.count, fixture)
			q := Query{Text: tc.query, Limit: 1, Profile: HostContextProfile}
			got := checkDiskRank(t, store, tc.count, fixture, q, DiskSearchOptions{Partitions: parts})
			if len(got.Hits) != 1 || got.Hits[0].Hit.Tier != AllTokens || got.Hits[0].Evidence.Document.Name != tc.tail {
				t.Fatalf("decoys hid late token-prefix match: %+v", got)
			}
		})
	}
}

func TestDiskRankExactRawNameAmongFoldedPeers(t *testing.T) {
	parts := []DiskSearchPartition{{Route: HostContext{Plugin: "fixture", Connection: "local"}}}
	store := openRankFixture(t, parts)
	expires := time.Now().Add(time.Hour)
	const lower = "abcdefghijklm"
	const count = 1 << len(lower)
	fixture := func(i int) (DiskSearchPartition, DiskRow) {
		var name [len(lower)]byte
		for j := range name {
			name[j] = lower[j]
			if i&(1<<j) != 0 {
				name[j] -= 'a' - 'A'
			}
		}
		row := rankFixtureRow(parts[0], string(name[:]), i, expires)
		row.Document.StableKey = fmt.Sprintf("%08d", i)
		return parts[0], row
	}
	writeRankFixture(t, store, count, fixture)
	options := DiskSearchOptions{Partitions: parts, ExactName: strings.ToUpper(lower)}
	q := Query{Limit: 1, Profile: HostContextProfile}
	got := checkDiskRank(t, store, count, fixture, q, options)
	if len(got.Hits) != 1 || got.Hits[0].Evidence.Document.Name != options.ExactName {
		t.Fatalf("folded peers hid byte-exact ID: %+v", got)
	}
}

func TestDiskRankSelectsLateSignal(t *testing.T) {
	parts := []DiskSearchPartition{{Route: HostContext{Plugin: "fixture", Connection: "local"}}}
	store := openRankFixture(t, parts)
	expires := time.Now().Add(time.Hour)
	const count = 4500
	fixture := func(i int) (DiskSearchPartition, DiskRow) {
		row := rankFixtureRow(parts[0], "dashboard", i, expires)
		row.Document.StableKey = fmt.Sprintf("%08d", i)
		if i == count-1 {
			row.Document.Signals.Usage = 1
		}
		return parts[0], row
	}
	writeRankFixture(t, store, count, fixture)
	q := Query{Text: "dashboard", Limit: 1}
	got := checkDiskRank(t, store, count, fixture, q, DiskSearchOptions{Partitions: parts})
	if len(got.Hits) != 1 || got.Hits[0].Evidence.Document.Signals.Usage != 1 {
		t.Fatalf("zero-signal peers hid best baseline match: %+v", got)
	}
}

// BenchmarkDiskRankCommon keeps the full rank oracle and allocation gates
// at both scales out of the unit suite.
func BenchmarkDiskRankCommon(b *testing.B) {
	for _, count := range [...]int{5_000, 100_000} {
		b.Run(strconv.Itoa(count), func(b *testing.B) {
			store, fixture, options := openDiskRankTailFixture(b, count)
			checkDiskRankTailCoverage(b, store, count, fixture, options)
			for _, text := range []string{"rout", "out"} {
				b.Run(text, func(b *testing.B) {
					q := Query{Text: text, Profile: HostContextProfile, Limit: 20}
					b.Run("cold", func(b *testing.B) { benchDiskRankAllocations(b, store, q, options, 0, 600) })
					b.Run("warm", func(b *testing.B) { benchDiskRankAllocations(b, store, q, options, 1<<20, 350) })
				})
			}
		})
	}
}

func benchDiskRankAllocations(b *testing.B, store *DiskStore, q Query, options DiskSearchOptions, cacheBytes int64, budget float64) {
	b.Helper()
	store.SetRowCacheBytes(cacheBytes)
	if allocs := testing.AllocsPerRun(3, func() { testDiskRank(b, store, q, options) }); allocs > budget {
		b.Fatalf("%q: %.0f allocations exceed %.0f with a %d-byte cache", q.Text, allocs, budget, cacheBytes)
	}
	b.ReportAllocs()
	for b.Loop() {
		testDiskRank(b, store, q, options)
	}
}
