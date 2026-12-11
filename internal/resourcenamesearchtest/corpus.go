// Package resourcenamesearchtest provides synthetic public names and independent
// judgments for the resource name search tests and the isolated comparison.
package resourcenamesearchtest

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"

	_ "embed"
)

const Seed uint64 = 20261210

const (
	defaultLimit = 20
	seedStream   = 29
	podKind      = "Pod"
	usageRange   = 32
	secondsInDay = 24 * 60 * 60
)

//go:embed testdata/resources.json
var resourceFixture []byte

//go:embed testdata/judgments.json
var judgmentFixture []byte

func decodeFixture[T any](data []byte, rows []T) []T {
	if err := json.Unmarshal(data, &rows); err != nil {
		panic(err)
	}
	return rows
}

// Corpus preserves the same records and insertion order at every size. The
// scale tail adds realistic name shapes, repeated names and skewed prefixes,
// not more examples learned from the held-out queries.
func Corpus(size int) []namesearch.Document {
	docs := decodeFixture(resourceFixture, make([]namesearch.Document, 0, size))
	return fillCorpus(size, docs)
}

func fillCorpus(size int, docs []namesearch.Document) []namesearch.Document {
	if size < len(docs) {
		return docs[:size]
	}

	rng := rand.New(rand.NewPCG(Seed, seedStream)) //nolint:gosec // Benchmark inputs must be reproducible.
	services := [...]string{"api", "billing", "catalog", "cache", "checkout", "edge", "identity", "payments", "orders", "storage", "worker", "sync", "metrics"}
	components := [...]string{"gateway", "proxy", "worker", "consumer", "operator", "agent", "collector", "controller", "manager"}
	connections := [...]string{"prod", "dev", "staging", "prod-eu", "canary", "dev-west"}
	namespaces := [...]string{"platform", "monitoring", "billing", "apps", "system", "tools", "storage", "default", "shared"}
	shapes := [...]string{"Service", "Job", "ClusterRole", "Alarm", "Bucket", "Deployment", "Container", podKind, podKind, podKind, podKind}
	for i := len(docs); i < size; i++ {
		serial := strconv.FormatInt(int64(i), 36)
		stem := services[rng.IntN(len(services))] + "-" + components[rng.IntN(len(components))]
		name, plugin, kind := stem+"-77b4d9d8f5-"+serial, "cluster", shapes[i%len(shapes)]
		connection := connections[rng.IntN(len(connections))]
		namespace := namespaces[rng.IntN(len(namespaces))]
		switch kind {
		case "Service":
			name = "api-gateway"
		case "Job":
			name = stem + "-batch-" + serial
		case "ClusterRole":
			name, namespace = "system:node:"+stem+"-"+serial, ""
		case "Alarm":
			name, plugin, namespace = "ops/"+stem+".latency:"+serial, "cloud", ""
		case "Bucket":
			name, plugin, namespace = "projects/"+connection+"/Buckets/"+stem+"_"+serial, "cloud", ""
		case "Deployment":
			name = "api-gateway-canary-" + serial
		case "Container":
			name, plugin, namespace = "runtime-"+stem+"_"+serial, "containers", ""
		}
		var d namesearch.Document
		d.ID, d.Name, d.Plugin = "row-"+serial, name, plugin
		d.Connection, d.Kind, d.Namespace = connection, kind, namespace
		d.Signals = namesearch.Signals{Usage: rng.Uint32N(usageRange), UpdatedAt: rng.Int64N(secondsInDay)}
		docs = append(docs, d)
	}
	return docs
}

// Trial labels queries by user intent, independent of the tier an arm returns.
type Trial struct {
	Label string
	Class string
	Query namesearch.Query
}

func trial(label, class, text string) Trial {
	var q namesearch.Query
	q.Text, q.Limit = text, defaultLimit
	return Trial{Label: label, Class: class, Query: q}
}

// Trace is the timing workload. Keep it separate from the judged holdout.
func Trace() []Trial {
	structured := trial("scope-chip", "scope", "api")
	structured.Query.Filter = namesearch.Context{Plugin: "cluster", Connection: "dev", Kind: podKind, Namespace: ""}
	allowOnly := trial("allowed-ids-only", "policy", "")
	allowOnly.Query.Allow = func(id string) bool {
		return id == "listener-blue" || id == "listener-shadow"
	}
	return []Trial{
		trial("role", "exact", "system:controller:certificate-controller"),
		trial("dns", "exact", "coredns"),
		trial("pod-prefix", "prefix", "api-gateway-can"),
		trial("api", "prefix", "api"),
		trial("short", "prefix", "a"),
		trial("certificate", "phrase", "certificate controller"),
		trial("cluster-user", "all-tokens", "controller cluster"),
		trial("partial", "substring", "ate-rotat"),
		trial("certificate-transposition", "typo", "certifciate controller"),
		trial("dns-transposition", "typo", "coredsn"),
		trial("qualifier", "scope", "conn:prod coredsn"),
		trial("implicit-context", "scope", "prod coredsn"),
		structured,
		trial("scoped-prefix", "scope", "plugin:cluster conn:dev kind:Pod api"),
		trial("scope-only", "scope", "conn:prod ns:platform"),
		allowOnly,
		trial("not-observed", "miss", "inventory-export-vault"),
	}
}

// Judgment uses 3 for the intended resource, 1 or 2 for useful alternatives,
// and 0 for irrelevant results. Missing IDs have grade 0.
type Judgment struct {
	Trial
	Grades    map[string]uint8
	First     string
	Exact     bool
	Forbidden []string
}

// HeldOut holds hand-labeled intents, not generated edits of the timed trace.
func HeldOut() []Judgment {
	type example struct {
		Label, Category, Text string
		Context               namesearch.Context
		First                 string
		Exact                 bool
		Grades                map[string]uint8
		Forbidden             []string
	}
	rows := decodeFixture(judgmentFixture, []example(nil))
	out := make([]Judgment, len(rows))
	for i, row := range rows {
		t := trial(row.Label, row.Category, row.Text)
		t.Query.Context = row.Context
		out[i] = Judgment{Trial: t, First: row.First, Exact: row.Exact, Grades: row.Grades, Forbidden: row.Forbidden}
	}
	return out
}

// Scores returns reciprocal rank and normalized discounted cumulative gain at
// five. Miss judgments have neither score; check their false positives directly.
func Scores(hits []namesearch.Hit, grades map[string]uint8) (float64, float64) {
	const depth = 5
	return scoresAt(hits, grades, depth)
}

func scoresAt(hits []namesearch.Hit, grades map[string]uint8, depth int) (float64, float64) {
	var rr, ndcg float64
	gain := func(grade uint8, rank int) float64 {
		return float64((uint64(1)<<grade)-1) / math.Log2(float64(rank+1))
	}
	for i, hit := range hits[:min(depth, len(hits))] {
		if slices.ContainsFunc(hits[:i], func(prior namesearch.Hit) bool { return prior.ID == hit.ID }) {
			continue
		}
		grade := grades[hit.ID]
		if rr == 0 && grade > 0 {
			rr = 1 / float64(i+1)
		}
		ndcg += gain(grade, i+1)
	}
	ideal := make([]uint8, 0, len(grades))
	for _, grade := range grades {
		ideal = append(ideal, grade)
	}
	slices.Sort(ideal)
	var best float64
	for i := range min(depth, len(ideal)) {
		best += gain(ideal[len(ideal)-1-i], i+1)
	}
	if best != 0 {
		ndcg /= best
	}
	return rr, ndcg
}
