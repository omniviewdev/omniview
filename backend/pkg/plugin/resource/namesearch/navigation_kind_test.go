package namesearch

import (
	"slices"
	"strconv"
	"testing"
)

// Judge which observation someone on the workload page meant, independently
// of the scorer. "grafa" gives these names the same textual tier; "grafana"
// gives the config its own exact tier and leaves a misspelled workload last.
func TestJudgedNavigationKindRelevance(t *testing.T) {
	const config, endpoint, workload = "provider/config", "provider/endpoint", "provider/workload"
	docs := []Document{
		{ID: "config", Name: "grafana", Plugin: "cluster", Connection: "prod", Namespace: "monitoring", NavigationKind: config},
		{ID: "endpoint", Name: "grafana-edge", Plugin: "cluster", Connection: "prod", Namespace: "monitoring", NavigationKind: endpoint},
		{ID: "dashboard", Name: "grafana-dashboard", Plugin: "cluster", Connection: "prod", Namespace: "monitoring"},
		{ID: "workload", Name: "grafana-65b7f8dc-2wkxp", Plugin: "cluster", Connection: "prod", Namespace: "monitoring", NavigationKind: workload},
		{ID: "other-scope", Name: "grafana-dev", Plugin: "cluster", Connection: "prod", Namespace: "dev", NavigationKind: workload},
		{ID: "remote", Name: "grafana-a", Plugin: "remote", Connection: "prod", Namespace: "monitoring", NavigationKind: workload},
		{ID: "other-route", Name: "grafana-b", Plugin: "cluster", Connection: "staging", Namespace: "monitoring", NavigationKind: workload},
		{ID: "typo", Name: "grafnaa", Plugin: "cluster", Connection: "prod", Namespace: "monitoring", NavigationKind: workload},
	}
	index := New()
	for _, d := range docs {
		if !index.Upsert(d) {
			t.Fatalf("unindexable document %s", d.ID)
		}
	}
	q := Query{
		Text: "grafa", Limit: 4, Profile: HostContextProfile,
		HostContext: HostContext{Plugin: "cluster", Connection: "prod", Scope: "monitoring"},
	}
	// Prior ordering: route/scope ties resolved by the shortest folded name.
	expectHits(t, index.Search(q), judgment{"config", NamePrefix}, judgment{"endpoint", NamePrefix},
		judgment{"dashboard", NamePrefix}, judgment{"workload", NamePrefix})
	q.ActiveKind = workload
	q.KindPriorities = map[string]KindPriority{config: LowKindPriority, endpoint: HighKindPriority, workload: LowKindPriority}
	q.Limit = 7
	expectHits(t, index.Search(q), judgment{"workload", NamePrefix}, judgment{"endpoint", NamePrefix},
		judgment{"dashboard", NamePrefix}, judgment{"config", NamePrefix}, judgment{"other-scope", NamePrefix},
		judgment{"remote", NamePrefix}, judgment{"other-route", NamePrefix})
	q.Text, q.Limit = "grafana", 8
	expectHits(t, index.Search(q), judgment{"config", Exact}, judgment{"workload", NamePrefix},
		judgment{"endpoint", NamePrefix}, judgment{"dashboard", NamePrefix}, judgment{"other-scope", NamePrefix},
		judgment{"remote", NamePrefix}, judgment{"other-route", NamePrefix}, judgment{"typo", Typo})

	q.HostContext, q.ActiveKind, q.Text, q.Limit = HostContext{}, "", "grafa", 4
	q.KindPriorities = map[string]KindPriority{config: LowKindPriority, workload: HighKindPriority}
	expectHits(t, index.Search(q), judgment{"config", NamePrefix}, judgment{"remote", NamePrefix},
		judgment{"other-route", NamePrefix}, judgment{"other-scope", NamePrefix})
	q.ExactPlugin = "cluster"
	expectHits(t, index.Search(q), judgment{"other-route", NamePrefix}, judgment{"other-scope", NamePrefix},
		judgment{"workload", NamePrefix}, judgment{"endpoint", NamePrefix})
}

func TestBroadNavigationKindTopKMatchesExhaustive(t *testing.T) {
	index := New()
	corpus := make([]CandidateDocument, 0, maxCandidates+131)
	add := func(d Document) {
		t.Helper()
		if !index.Upsert(d) {
			t.Fatalf("unindexable document %s", d.ID)
		}
		corpus = append(corpus, AnalyzeDocument(d))
	}
	base := Document{
		Name: "runner-gateway-monitor", Kind: "asset", NavigationKind: "config",
		Plugin: "cluster", Connection: "prod", Namespace: "monitoring",
	}
	for n := range maxCandidates + 128 {
		d := base
		d.ID = strconv.Itoa(n)
		switch n % 7 {
		case 0:
			d.Plugin, d.NavigationKind = "Cluster", "workload"
		case 1:
			d.Plugin, d.Aliases.Plugin, d.NavigationKind = "other", "cluster", "endpoint"
		case 2:
			d.Connection, d.Aliases.Connection, d.NavigationKind = "staging", "prod", "workload"
		case 3:
			d.Namespace, d.Aliases.Namespace, d.NavigationKind = "dev", "monitoring", "workload"
		case 4:
			d.Aliases.Kind = "workload"
		case 5:
			d.NavigationKind = "dashboard"
		}
		add(d)
	}
	activeAt := len(corpus)
	active, high, denied := base, base, base
	active.ID, active.NavigationKind = "late-active", "workload"
	high.ID, high.NavigationKind = "late-endpoint", "endpoint"
	denied.ID, denied.StableKey, denied.NavigationKind = "denied", "!", "workload"
	add(active)
	add(high)
	add(denied)

	q := Query{
		Limit: 5, Profile: HostContextProfile, ActiveKind: "workload",
		HostContext:    HostContext{Plugin: "cluster", Connection: "prod", Scope: "monitoring"},
		KindPriorities: map[string]KindPriority{"config": LowKindPriority, "endpoint": HighKindPriority, "workload": LowKindPriority},
		Allow:          func(id string) bool { return id != denied.ID },
	}
	check := func(first string, tier Tier) {
		t.Helper()
		got := index.Search(q)
		want := SelectAnalyzed(q, slices.Values(corpus))
		if got.Limited || !slices.Equal(got.Hits, want.Hits) || got.Examined >= maxCandidates {
			t.Fatalf("%q top-%d: got %+v, want %+v", q.Text, q.Limit, got, want)
		}
		if len(got.Hits) != q.Limit || got.Hits[0].ID != first || got.Hits[0].Tier != tier {
			t.Fatalf("%q top-%d: want %s (%s) first, got %+v", q.Text, q.Limit, first, tier, got)
		}
	}
	previous := index.Search(Query{Text: base.Name, Limit: q.Limit, Profile: q.Profile, HostContext: q.HostContext, Allow: q.Allow})
	if previous.Limited || len(previous.Hits) != q.Limit || slices.ContainsFunc(previous.Hits, func(hit Hit) bool {
		return hit.ID == active.ID || hit.ID == high.ID
	}) {
		t.Fatalf("preferred kinds must start outside the previous top-K: %+v", previous)
	}
	for _, trial := range []struct {
		text string
		tier Tier
	}{
		{base.Name, Exact}, {"runner-gat", NamePrefix}, {"gateway monitor", TokenPhrase},
		{"runner mon", AllTokens}, {"atewa", Substring}, {"gatxway monitor", Typo}, {"kind:asset", ContextOnly},
	} {
		q.Text = trial.text
		check(active.ID, trial.tier)
	}
	// Changing a native kind without touching the name must replace its posting.
	active.NavigationKind = "config"
	if !index.Upsert(active) {
		t.Fatal("cannot update native kind")
	}
	corpus[activeAt] = AnalyzeDocument(active)
	q.Text = base.Name
	check(high.ID, Exact)

	q.HostContext, q.ExactPlugin = HostContext{}, "cluster"
	check(high.ID, Exact)
	index.Remove(high.ID)
	corpus = slices.Delete(corpus, activeAt+1, activeAt+2)
	reused := base
	reused.ID, reused.StableKey, reused.NavigationKind = "reused", "!", "dashboard"
	add(reused)
	check(reused.ID, Exact)
}

func BenchmarkBroadNavigationKind(b *testing.B) {
	index := New()
	kinds := [...]string{"config", "endpoint", "workload"}
	stems := [...]string{"grafana-config-", "grafana-endpoint-", "grafana-workload-canary-"}
	for n := range 100_000 {
		at := n % len(kinds)
		plugin, connection := "cluster", "prod"
		if n%7 == 0 {
			plugin = "remote"
		}
		if n%2 == 0 {
			connection = "staging"
		}
		id := strconv.Itoa(n)
		if !index.Upsert(Document{ID: id, Name: stems[at] + id, Kind: kinds[at], NavigationKind: kinds[at], Plugin: plugin, Connection: connection, Namespace: "monitoring"}) {
			b.Fatalf("unindexable row %s", id)
		}
	}
	q := Query{
		Text: "grafana", Limit: 20, Profile: HostContextProfile,
		HostContext: HostContext{Plugin: "cluster", Connection: "prod", Scope: "monitoring"},
		ActiveKind:  "workload", KindPriorities: map[string]KindPriority{"config": LowKindPriority, "endpoint": HighKindPriority},
	}
	b.ReportAllocs()
	var got Result
	for b.Loop() {
		got = index.Search(q)
	}
	if got.Limited || len(got.Hits) != q.Limit {
		b.Fatalf("incomplete broad search: %+v", got)
	}
	first, err := strconv.Atoi(got.Hits[0].ID)
	if err != nil || kinds[first%len(kinds)] != q.ActiveKind {
		b.Fatalf("active kind did not rank first: %+v", got.Hits[0])
	}
	b.ReportMetric(float64(got.Examined), "scored/op")
}
