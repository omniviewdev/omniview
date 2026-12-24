package namesearch

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"testing"
)

type judgment struct {
	id   string
	tier Tier
}

func expectHits(t *testing.T, r Result, want ...judgment) {
	t.Helper()
	if r.Limited {
		t.Fatalf("unexpected incomplete result: %+v", r)
	}
	got := make([]judgment, 0, len(r.Hits))
	for _, hit := range r.Hits {
		got = append(got, judgment{hit.ID, hit.Tier})
	}
	if !slices.Equal(got, want) {
		t.Fatalf("hits = %v, want %v", got, want)
	}
}

func TestJudgedResourceNameRelevance(t *testing.T) {
	tests := []struct {
		name string
		docs []Document
		q    Query
		want []judgment
	}{
		{
			name: "text evidence dominates popularity and context",
			docs: []Document{
				{ID: "typo", Name: "gatweay", Connection: "prod", Signals: Signals{Usage: 1000}},
				{ID: "substring", Name: "externalgateway"},
				{ID: "partial-token", Name: "external-gatewayworker"},
				{ID: "phrase", Name: "external-gateway"},
				{ID: "prefix", Name: "gateway-worker", Connection: "prod"},
				{ID: "exact", Name: "Gateway"},
				{ID: "miss", Name: "getawey"},
			},
			q: Query{Text: "gateway", Context: Context{Connection: "prod"}},
			want: []judgment{
				{"exact", Exact}, {"prefix", NamePrefix}, {"phrase", TokenPhrase},
				{"partial-token", AllTokens}, {"substring", Substring}, {"typo", Typo},
			},
		},
		{
			name: "punctuation in a canonical controller name survives",
			docs: []Document{
				{ID: "base", Name: "system:controller:certificate-controller"},
				{ID: "backup", Name: "system:controller:certificate-controller-v2"},
				{ID: "decoy", Name: "system:controller:ingress-controller"},
			},
			q:    Query{Text: " SYSTEM:controller:certificate-controller "},
			want: []judgment{{"base", Exact}, {"backup", NamePrefix}},
		},
		{
			name: "ordered whole tokens beat scattered tokens and a completion",
			docs: []Document{
				{ID: "ordered-gap", Name: "certificate-signer-controller", Signals: Signals{Usage: 1001}},
				{ID: "completion", Name: "certificate-signer-controllers", Signals: Signals{Usage: 1000}},
				{ID: "scattered", Name: "controller-v2-certificate"},
				{ID: "phrase", Name: "system:controller:certificate-controller"},
				{ID: "decoy", Name: "certificate-signer"},
			},
			q:    Query{Text: "certificate controller"},
			want: []judgment{{"phrase", TokenPhrase}, {"ordered-gap", AllTokens}, {"completion", AllTokens}, {"scattered", AllTokens}},
		},
		{
			name: "one transposition repairs a term in an adjacent phrase",
			docs: []Document{
				{ID: "target", Name: "system:controller:certificate-controller"},
				{ID: "two-bad-terms", Name: "certificate-controellr"},
				{ID: "ordered-gap", Name: "certificate-primary-controller"},
				{ID: "wrong-order", Name: "controller-primary-certificate"},
				{ID: "two-edits-one-term", Name: "certafcuate-controller"},
				{ID: "literal", Name: "certifciate controller"},
			},
			q:    Query{Text: "certifciate controller"},
			want: []judgment{{"literal", Exact}, {"target", Typo}},
		},
		{
			name: "explicit qualifiers require the authorized context",
			docs: []Document{
				{ID: "prod", Name: "coredns", Plugin: "kubernetes", Connection: "p1", Kind: "Deployment", Namespace: "infra", Aliases: Context{Connection: "Production East"}},
				{ID: "staging", Name: "coredsn", Plugin: "kubernetes", Connection: "p2", Kind: "Deployment", Namespace: "infra", Aliases: Context{Connection: "Staging"}},
				{ID: "wrong-kind", Name: "coredsn", Plugin: "kubernetes", Connection: "p1", Kind: "Secret", Namespace: "infra", Aliases: Context{Connection: "Production East"}},
			},
			q:    Query{Text: `coredsn conn:"Production East" kind:deployment ns:infra`, Filter: Context{Plugin: "kubernetes", Connection: "p1"}},
			want: []judgment{{"prod", Typo}},
		},
		{
			name: "implicit context can recover a typo without demoting an exact name",
			docs: []Document{
				{ID: "prod", Name: "coredns", Connection: "p1", Aliases: Context{Connection: "prod"}},
				{ID: "staging", Name: "coredsn", Connection: "staging"},
				{ID: "literal", Name: "prod coredsn", Connection: "staging"},
			},
			q:    Query{Text: "prod coredsn"},
			want: []judgment{{"literal", Exact}, {"prod", Typo}},
		},
		{
			name: "camel case and canonical Unicode form a phrase",
			docs: []Document{
				{ID: "good", Name: "CaféHTTPServer"},
				{ID: "one-word", Name: "caféhttpsserver"},
			},
			q:    Query{Text: "CAFE\u0301 HTTP"},
			want: []judgment{{"good", TokenPhrase}},
		},
		{
			name: "canonical equivalents split at the same case boundaries in names",
			docs: []Document{
				{ID: "composed", Name: "AÉc"},
				{ID: "decomposed", Name: "AE\u0301c"},
			},
			q:    Query{Text: "éc a"},
			want: []judgment{{"composed", AllTokens}, {"decomposed", AllTokens}},
		},
		{
			name: "decomposed query splits at the canonical case boundary",
			docs: []Document{{ID: "target", Name: "a-éc"}},
			q:    Query{Text: "AE\u0301c"},
			want: []judgment{{"target", TokenPhrase}},
		},
		{
			name: "escaped quote can start an exact name",
			docs: []Document{
				{ID: "quoted", Name: `"edge`},
				{ID: "plain", Name: "edge"},
			},
			q:    Query{Text: `"\"edge"`},
			want: []judgment{{"quoted", Exact}, {"plain", TokenPhrase}},
		},
		{
			name: "escapes work in names and explicit facet values",
			docs: []Document{
				{ID: "target", Name: `rack\path "east"\`, Kind: `Workload "blue"`},
				{ID: "other-kind", Name: `rack\path "east"\`, Kind: "Workload"},
			},
			q:    Query{Text: `kind:"Workload \"blue\"" "rack\path \"east\"\\"`},
			want: []judgment{{"target", Exact}},
		},
		{
			name: "an escaped quote does not close a quoted name",
			docs: []Document{{ID: "target", Name: "edge"}},
			q:    Query{Text: `"edge\"`},
		},
		{
			name: "short or purely numeric terms do not expand",
			docs: []Document{
				{ID: "similar-digits", Name: "job-12346-apj"},
				{ID: "literal", Name: "job-12345-api"},
				{ID: "short-typo", Name: "job-12345-abi"},
			},
			q:    Query{Text: "12345 api"},
			want: []judgment{{"literal", TokenPhrase}},
		},
		{
			name: "repeating a token needs distinct occurrences",
			docs: []Document{
				{ID: "once", Name: "worker-api"},
				{ID: "twice", Name: "api-worker-api"},
			},
			q:    Query{Text: "api api"},
			want: []judgment{{"twice", AllTokens}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			i := New()
			analyzed := make([]CandidateDocument, 0, len(tt.docs))
			for _, d := range tt.docs {
				i.Upsert(d)
				analyzed = append(analyzed, AnalyzeDocument(d))
			}
			expectHits(t, i.Search(tt.q), tt.want...)
			expectHits(t, Select(tt.q, slices.Values(tt.docs)), tt.want...)
			expectHits(t, SelectAnalyzed(tt.q, slices.Values(analyzed)), tt.want...)
		})
	}
}

func TestInlineFiltersPreserveNameSeparators(t *testing.T) {
	i := New()
	i.Upsert(Document{ID: "single", Name: "edge proxy", Kind: "Worker"})
	i.Upsert(Document{ID: "double", Name: "edge  proxy", Kind: "Worker"})
	i.Upsert(Document{ID: "unicode", Name: "edge\u00a0proxy", Kind: "Worker"})
	i.Upsert(Document{ID: "excluded", Name: "edge  proxy", Kind: "Other", Signals: Signals{Usage: 1000}})
	for _, tt := range []struct {
		query string
		want  string
	}{
		{"kind:Worker edge  proxy", "double"},
		{"edge  proxy kind:Worker", "double"},
		{`kind:Worker "edge"  proxy`, "double"},
		{"kind:Worker edge\u00a0proxy", "unicode"},
		{"edge  kind:Worker  proxy", "single"},
	} {
		t.Run(tt.query, func(t *testing.T) {
			r := i.Search(Query{Text: tt.query, Limit: 1})
			expectHits(t, r, judgment{tt.want, Exact})
			if r.NameWordCount != 2 {
				t.Errorf("name word count = %d, want 2", r.NameWordCount)
			}
		})
	}
}

func TestOneEditBoundaries(t *testing.T) {
	i := New()
	i.Upsert(Document{ID: "daemon", Name: "añolet"})
	for _, query := range []string{"añolset", "añoet", "añxlet", "añloet"} {
		t.Run(query, func(t *testing.T) {
			expectHits(t, i.Search(Query{Text: query}), judgment{"daemon", Typo})
		})
	}
	expectHits(t, i.Search(Query{Text: "ñaoelt"}))
}

func TestTopKIsStableWithinTier(t *testing.T) {
	docs := []Document{
		{ID: "prefix", Name: "gateway-v2", Connection: "prod", Signals: Signals{Usage: 100}},
		{ID: "stale", Name: "gateway", Signals: Signals{Usage: 1, UpdatedAt: 1}},
		{ID: "b", Name: "gateway", Signals: Signals{Usage: 1, UpdatedAt: 50}},
		{ID: "usage", Name: "gateway", Signals: Signals{Usage: 2}},
		{ID: "a", Name: "gateway", Signals: Signals{Usage: 1, UpdatedAt: 50}},
		{ID: "context", Name: "gateway", Connection: "prod"},
	}
	i := New()
	for _, d := range docs {
		i.Upsert(d)
	}
	q := Query{Text: "gateway", Limit: 4, Context: Context{Connection: "PROD"}}
	expectHits(t, i.Search(q), judgment{"context", Exact}, judgment{"usage", Exact}, judgment{"a", Exact}, judgment{"b", Exact})
	q.Limit = 1
	i.Upsert(Document{ID: "prod-update", Name: "gateway", Connection: "prod", Signals: Signals{UpdatedAt: 100}})
	expectHits(t, i.Search(q), judgment{"prod-update", Exact})
}

func TestHostContextRanksExactRouteBeforeScopeCollisions(t *testing.T) {
	docs := []Document{
		{ID: "a-other-provider", Name: "gateway", Plugin: "other", Connection: "prod", Namespace: "tools", Aliases: Context{Plugin: "cluster"}},
		{ID: "b-other-connection", Name: "gateway", Plugin: "cluster", Connection: "dev", Namespace: "tools"},
		{ID: "c-folded-route", Name: "gateway", Plugin: "Cluster", Connection: "prod", Namespace: "tools"},
		{ID: "d-unscoped", Name: "gateway", Plugin: "cluster", Connection: "prod", Namespace: "Tools", Aliases: Context{Namespace: "tools"}, Signals: Signals{Usage: 300}},
		{ID: "e-scope-alias", Name: "gateway", Plugin: "cluster", Connection: "prod", Namespace: "workloads", Aliases: Context{Namespace: "tools"}},
		{ID: "z-in-scope", Name: "gateway", Plugin: "cluster", Connection: "prod", Namespace: "tools"},
	}
	i := New()
	for _, d := range docs {
		i.Upsert(d)
	}
	q := Query{Text: "gateway", Limit: 1, HostContext: HostContext{Plugin: "cluster", Connection: "prod", Scope: "tools"}}
	expectHits(t, i.Search(q), judgment{"d-unscoped", Exact})

	q.Profile, q.Limit = HostContextProfile, len(docs)
	q.Context = Context{Plugin: "other"}
	expectHits(t, i.Search(q),
		judgment{"z-in-scope", Exact}, judgment{"d-unscoped", Exact}, judgment{"e-scope-alias", Exact},
		judgment{"a-other-provider", Exact}, judgment{"b-other-connection", Exact}, judgment{"c-folded-route", Exact})

	q.Limit, q.HostContext.Scope = 1, ""
	expectHits(t, i.Search(q), judgment{"d-unscoped", Exact})
	q.HostContext.Connection = ""
	expectHits(t, i.Search(q), judgment{"a-other-provider", Exact})
	q.HostContext = HostContext{Plugin: "Cluster", Connection: "prod", Scope: "tools"}
	expectHits(t, i.Search(q), judgment{"c-folded-route", Exact})
	expectHits(t, Select(q, slices.Values(docs)), judgment{"c-folded-route", Exact})
}

func TestHostContextPreservesTextTiersAndHardFilters(t *testing.T) {
	i := New()
	for _, d := range []Document{
		{ID: "exact", Name: "gateway", Plugin: "cluster", Connection: "test", Namespace: "tools"},
		{ID: "prefix", Name: "gateway-backup", Plugin: "cluster", Connection: "prod", Namespace: "tools"},
		{ID: "typo", Name: "gatxway", Plugin: "cluster", Connection: "prod", Namespace: "tools"},
		{ID: "filtered", Name: "gateway", Plugin: "cluster", Connection: "test", Namespace: "workloads"},
		{ID: "denied", Name: "gateway", Plugin: "cluster", Connection: "test", Namespace: "tools"},
	} {
		i.Upsert(d)
	}
	q := Query{
		Text: "gateway", Profile: HostContextProfile,
		HostContext: HostContext{Plugin: "cluster", Connection: "prod", Scope: "tools"},
		Allow:       func(id string) bool { return id != "denied" },
	}
	expectHits(t, i.Search(q), judgment{"exact", Exact}, judgment{"filtered", Exact}, judgment{"prefix", NamePrefix}, judgment{"typo", Typo})

	q.Text, q.Filter, q.Limit = "gateway conn:test", Context{Namespace: "tools"}, 1
	expectHits(t, i.Search(q), judgment{"exact", Exact})
}

func TestScopedCandidatesCannotConsumeResultBudget(t *testing.T) {
	i := New()
	for n := range maxCandidates + 16 {
		i.Upsert(Document{ID: strconv.Itoa(n), Name: "kube-apiserver", Namespace: "other", Signals: Signals{Usage: 100}})
	}
	i.Upsert(Document{ID: "admitted", Name: "kube-apiserver", Namespace: "control-plane"})

	q := Query{Text: "kube-apiserver", Limit: 1, Filter: Context{Namespace: "control-plane"}}
	expectHits(t, i.Search(q), judgment{"admitted", Exact})
	q.Filter = Context{}
	q.Allow = func(id string) bool { return id == "admitted" }
	result := i.Search(q)
	expectHits(t, result, judgment{"admitted", Exact})
	if result.Examined != 1 {
		t.Fatalf("examined %d eligible documents, want 1", result.Examined)
	}
	q.Text = ""
	expectHits(t, i.Search(q), judgment{"admitted", ContextOnly})

	broad := i.Search(Query{Text: "kube", Limit: 1})
	expectHits(t, broad, judgment{"0", NamePrefix})
	if broad.Examined > maxCandidates {
		t.Fatalf("broad prefix exceeded its candidate bound: %+v", broad)
	}
}

func TestBroadTopKMatchesOracle(t *testing.T) {
	i := New()
	corpus := make([]CandidateDocument, 0, maxCandidates+67)
	add := func(d Document) {
		t.Helper()
		if !i.Upsert(d) {
			t.Fatalf("upsert rejected %q", d.ID)
		}
		corpus = append(corpus, AnalyzeDocument(d))
	}
	for n := range maxCandidates + 64 {
		d := Document{
			ID:         fmt.Sprintf("early-%04d", n),
			Name:       fmt.Sprintf("runner-gateway-metrics-metadata-%04d", n),
			Plugin:     "cluster",
			Connection: "away",
			Kind:       "Job",
			Namespace:  "infra",
			Signals:    Signals{Usage: uint32(n % 17), UpdatedAt: int64(n)},
		}
		if n%5 == 0 {
			d.Name = fmt.Sprintf("runner-gateway-async-metrics-metadata-%04d", n)
		}
		if n%3 == 0 {
			d.Aliases.Connection = "preferred"
		}
		if n%2 == 0 {
			d.Aliases.Namespace = "workloads"
		}
		add(d)
	}
	late := Document{
		ID: "allowed-late", StableKey: "a", Name: "runner-gateway-metrics-metadata-zz",
		Plugin: "cluster", Connection: "away", Kind: "Job", Namespace: "infra",
		Aliases: Context{Connection: "preferred", Namespace: "workloads"},
		Signals: Signals{Usage: 100, UpdatedAt: 10},
	}
	competitor := late
	competitor.ID, competitor.StableKey = "a-competitor", "z"
	add(competitor)
	denied := late
	denied.ID, denied.Signals.Usage = "denied", 900
	add(denied)
	add(late)

	assert := func(text string, limit int) {
		t.Helper()
		q := Query{
			Text:    text,
			Limit:   limit,
			Context: Context{Plugin: "CLUSTER", Connection: "preferred", Kind: "job", Namespace: "workloads"},
			Allow:   func(id string) bool { return id != denied.ID },
		}
		got := i.Search(q)
		want := SelectAnalyzed(q, slices.Values(corpus))
		if got.Limited || !slices.Equal(got.Hits, want.Hits) {
			t.Fatalf("%q top-%d: got %+v, want %+v", text, limit, got, want)
		}
		if got.Examined >= maxCandidates {
			t.Fatalf("%q spent its whole candidate budget: %+v", text, got)
		}
	}
	for _, text := range []string{
		"runner-gat", "runner-gat ns:workloads", "gateway metrics", "preferred gateway metrics",
		"gateway met", "met", "eway-m", "gateawy metrics", "ns:infra",
	} {
		for _, k := range []int{5, 20} {
			assert(text, k)
		}
	}

	corpus = corpus[:len(corpus)-1]
	late.Signals.UpdatedAt = 5
	add(late)
	assert("runner-gat", 5)

	corpus = corpus[:len(corpus)-1]
	late.Name, late.Aliases = "nightly-metadata", Context{}
	add(late)
	assert("runner-gat", 5)
	assert("met", 5)
	assert("ns:workloads", 5)

	i.Remove(late.ID)
	corpus = corpus[:len(corpus)-1]
	late.ID, late.Name = "recreated", "runner-gateway-metrics-metadata-inserted"
	late.Aliases.Connection = "preferred"
	late.Aliases.Namespace = "workloads"
	late.Signals.Usage = 110
	add(late)
	assert("runner-gat", 5)
	assert("met", 5)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	canceled := i.SearchContext(ctx, Query{Text: "runner-gat", Allow: func(string) bool {
		cancel()
		return false
	}})
	if !canceled.Limited || len(canceled.Hits) != 0 {
		t.Fatalf("canceled broad search returned %+v", canceled)
	}
}

func TestBroadHostContextTopK(t *testing.T) {
	i := New()
	docs := make([]CandidateDocument, 0, maxCandidates+68)
	base := Document{Name: "runner-gateway-worker", Plugin: "cluster", Connection: "prod", Kind: "Job", Namespace: "tools"}
	earlyPreferred := base
	earlyPreferred.ID, earlyPreferred.StableKey = "early-preferred", "1b"
	i.Upsert(earlyPreferred)
	docs = append(docs, AnalyzeDocument(earlyPreferred))
	for n := range maxCandidates + 64 {
		d := base
		d.ID = fmt.Sprintf("early-%04d", n)
		switch n % 5 {
		case 0:
			d.Plugin = "Cluster"
		case 1:
			d.Connection = "Prod"
		case 2:
			d.Plugin, d.Aliases.Plugin = "other", base.Plugin
		case 3:
			d.Connection, d.Aliases.Connection = "other", base.Connection
		default:
			d.Namespace, d.Aliases.Namespace = "workloads", base.Namespace
		}
		i.Upsert(d)
		docs = append(docs, AnalyzeDocument(d))
	}
	routeOnly, scopeSecond, scopeFirst := base, base, base
	routeOnly.ID, routeOnly.StableKey, routeOnly.Namespace = "route-only", "0", "Tools"
	scopeSecond.ID, scopeSecond.StableKey, scopeSecond.Signals.Usage = "scope-second", "2", 300
	scopeFirst.ID, scopeFirst.StableKey = "scope-first", "1"
	for _, d := range []Document{routeOnly, scopeSecond, scopeFirst} {
		i.Upsert(d)
		docs = append(docs, AnalyzeDocument(d))
	}
	q := Query{
		Limit: 4, Profile: HostContextProfile,
		HostContext: HostContext{Plugin: base.Plugin, Connection: base.Connection, Scope: base.Namespace},
	}
	for _, test := range []struct {
		text string
		tier Tier
	}{
		{base.Name, Exact}, {"runner-gat", NamePrefix}, {"gateway worker", TokenPhrase},
		{"gateway wor", AllTokens}, {"atewa", Substring}, {"gatxway worker", Typo}, {"kind:job", ContextOnly},
	} {
		q.Text = test.text
		got := i.Search(q)
		expectHits(t, got, judgment{scopeFirst.ID, test.tier}, judgment{earlyPreferred.ID, test.tier},
			judgment{scopeSecond.ID, test.tier}, judgment{routeOnly.ID, test.tier})
		want := SelectAnalyzed(q, slices.Values(docs))
		if !slices.Equal(got.Hits, want.Hits) || got.Examined >= maxCandidates {
			t.Fatalf("%q: bounded search = %+v, exhaustive = %+v", q.Text, got, want)
		}
	}

	q.Text, q.Limit = base.Name, 1
	expectHits(t, i.Search(q), judgment{scopeFirst.ID, Exact})
	i.Remove(earlyPreferred.ID)
	scopeFirst.Plugin = "Cluster"
	i.Upsert(scopeFirst)
	expectHits(t, i.Search(q), judgment{scopeSecond.ID, Exact})
	scopeSecond.Namespace = "TOOLS"
	i.Upsert(scopeSecond)
	expectHits(t, i.Search(q), judgment{routeOnly.ID, Exact})

	i.Remove(routeOnly.ID)
	reused := routeOnly
	reused.ID, reused.Plugin, reused.Namespace = "slot-reused", "Cluster", "Tools"
	i.Upsert(reused)
	expectHits(t, i.Search(q), judgment{scopeSecond.ID, Exact})
	q.HostContext.Plugin = "Cluster"
	expectHits(t, i.Search(q), judgment{scopeFirst.ID, Exact})
}

func TestHostAffinityReseeksBetweenRankedSources(t *testing.T) {
	i := New()
	wantPrefix := "p" + strconv.Itoa(rankedAt-1)
	for n := range rankedAt {
		d := Document{ID: "p" + strconv.Itoa(n), Name: "edge-worker", Plugin: "cluster", Connection: "away"}
		if d.ID == wantPrefix {
			d.Connection = "here"
		}
		i.Upsert(d)
	}
	for n := range rankedAt {
		i.Upsert(Document{ID: "e" + strconv.Itoa(n), Name: "edge", Plugin: "cluster", Connection: "here"})
	}
	q := Query{
		Text: "edge", Limit: 2, Profile: HostContextProfile,
		HostContext: HostContext{Plugin: "cluster", Connection: "here"},
		Allow:       func(id string) bool { return id == "e0" || id[0] == 'p' },
	}
	expectHits(t, i.Search(q), judgment{"e0", Exact}, judgment{wantPrefix, NamePrefix})
}

func TestBroadPolicyStillRespectsWorkBound(t *testing.T) {
	i := New()
	for n := range maxPostingVisits + 1 {
		i.Upsert(Document{ID: strconv.Itoa(n), Name: "edge"})
	}
	calls := 0
	got := i.Search(Query{Text: "edge", Allow: func(string) bool {
		calls++
		return false
	}})
	if !got.Limited || len(got.Hits) != 0 || got.Examined != 0 || calls > maxPostingVisits {
		t.Fatalf("opaque policy exceeded its work bound: result %+v, calls %d", got, calls)
	}
}

func TestRankedPostingUsesRemainingVisitBudget(t *testing.T) {
	i := New()
	for n := range rankedAt - 1 {
		i.Upsert(Document{ID: strconv.Itoa(n), Name: "edge"})
	}
	i.Upsert(Document{ID: "best", Name: "edge", Signals: Signals{Usage: 1}})

	// Leave enough visits to cover this posting, but not in one batch with
	// the candidate reserve. The best match is in the final block.
	const candidateVisits = 2
	remaining := rankedAt/blockSlots + candidateVisits
	p := compileQuery(Query{Text: "edge", Limit: 1})
	r := retrieval{
		index: i, plan: &p, ctx: t.Context(), tier: Exact,
		steps: maxPostingVisits - remaining, out: collector{limit: p.limit},
	}
	r.stage(&p.primary, Exact, false)
	expectHits(t, r.out.result(r.stopped, p.nameWords), judgment{"best", Exact})
}

func TestSelectiveTrailingPrefixKeepsQueryComplete(t *testing.T) {
	i := New()
	for n := range maxCandidates + 16 {
		i.Upsert(Document{ID: strconv.Itoa(n), Name: "edge-worker"})
	}
	i.Upsert(Document{ID: "phrase", Name: "regionalEdgeRouter"})
	i.Upsert(Document{ID: "trailing-prefix", Name: "global-edge-routerworkers"})
	i.Upsert(Document{ID: "typo-end", Name: "global-edge-routex"})
	i.Upsert(Document{ID: "typo-start", Name: "global-edge-xouter"})
	expectHits(t, i.Search(Query{Text: "edge router"}),
		judgment{"phrase", TokenPhrase}, judgment{"trailing-prefix", AllTokens},
		judgment{"typo-end", Typo}, judgment{"typo-start", Typo})

	i.Upsert(Document{ID: "exact", Name: "edge-worker-1b"})
	i.Upsert(Document{ID: "trailing-serial", Name: "global-edge-worker-1bd"})
	expectHits(t, i.Search(Query{Text: "edge-worker-1b"}),
		judgment{"exact", Exact}, judgment{"trailing-serial", AllTokens})
}

func TestStableKeyBreaksTiesBeforeTransientLocator(t *testing.T) {
	docs := []Document{
		{ID: "locator-z", StableKey: "identity-a", Name: "gateway"},
		{ID: "locator-a", StableKey: "identity-z", Name: "gateway"},
	}
	i := New()
	for _, d := range docs {
		i.Upsert(d)
	}
	q := Query{Text: "gateway"}
	want := []judgment{{"locator-z", Exact}, {"locator-a", Exact}}
	expectHits(t, i.Search(q), want...)
	expectHits(t, Select(q, slices.Values(docs)), want...)
}

func TestRenameAndRemovalWithdrawOldMatches(t *testing.T) {
	i := New()
	for n := range 80 {
		i.Upsert(Document{ID: strconv.Itoa(n), Name: fmt.Sprintf("alpha-service-%02d", n), Namespace: "infra"})
	}
	i.Upsert(Document{ID: "keep", Name: "alpha-service-resolver", Namespace: "infra"})
	for n := range 80 {
		i.Remove(strconv.Itoa(n))
	}
	expectHits(t, i.Search(Query{Text: "ns:infra"}), judgment{"keep", ContextOnly})
	i.Upsert(Document{ID: "keep", Name: "NetworkPolicy", Namespace: "security"})
	i.Upsert(Document{ID: "replacement", Name: "billing-proxy"})
	expectHits(t, i.Search(Query{Text: "alpha-service"}))
	expectHits(t, i.Search(Query{Text: "ns:infra"}))
	expectHits(t, i.Search(Query{Text: "ns:security network pol"}), judgment{"keep", AllTokens})

	i.Remove("keep")
	expectHits(t, i.Search(Query{Text: "networkpolicy"}))
	expectHits(t, i.Search(Query{Text: "billing-proxy"}), judgment{"replacement", Exact})
}

func TestCanceledSearchReportsIncomplete(t *testing.T) {
	i := New()
	i.Upsert(Document{ID: "api", Name: "api-server"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := i.SearchContext(ctx, Query{Text: "api"})
	if !r.Limited || len(r.Hits) != 0 {
		t.Fatalf("canceled search returned %+v", r)
	}
}

// Cancel after a chosen check observes the live context, without a timing race.
type cancelAfterChecks struct {
	context.Context
	cancel    context.CancelFunc
	remaining int
}

func (c *cancelAfterChecks) Err() error {
	err := c.Context.Err()
	c.remaining--
	if c.remaining == 0 {
		c.cancel()
	}
	return err
}

func TestSearchReportsCancellationAtPostLockCheck(t *testing.T) {
	i := New()
	i.Upsert(Document{ID: "api", Name: "api-server"})
	expectCanceledAfterChecks(t, i, Query{Text: "api"}, 1)
}

func TestMissingFilterReportsCancellationAfterLock(t *testing.T) {
	i := New()
	i.Upsert(Document{ID: "api", Name: "api-server", Kind: "Worker"})
	q := Query{Text: "api kind:Missing"}
	expectHits(t, i.Search(q))
	// Let both entry and post-lock checks see nil; the missing filter must
	// still return an incomplete result.
	expectCanceledAfterChecks(t, i, q, 2)
}

func expectCanceledAfterChecks(t *testing.T, i *Index, q Query, checks int) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := i.SearchContext(&cancelAfterChecks{Context: ctx, cancel: cancel, remaining: checks}, q)
	if !r.Limited || len(r.Hits) != 0 {
		t.Fatalf("search %q canceled after check %d returned %+v", q.Text, checks, r)
	}
}
