package hostgraph

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// MaxIssuers is the most issuers the writer records in all.
const MaxIssuers = 256

// IssuerScope returns the scope key of the population of the issuers of a plugin.
func IssuerScope(plugin string) string {
	return graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: ScopePlugin, Value: plugin}})
}

// IssuerName is the name of the node of an issuer of a plugin.
func IssuerName(plugin, issuer string) string { return plugin + "/" + issuer }

// issuerPlugin returns the plugin whose issuers a scope key names.
func issuerPlugin(scope string) (string, bool) {
	entries, err := graphhistory.ParseScopeKey(scope)
	if err != nil || len(entries) != 1 || entries[0].Dimension != ScopePlugin {
		return "", false
	}
	return entries[0].Value, true
}

// IssuerWriter is the writer of what issues credentials: one node for each issuer a plugin declares, named
// "<plugin>/<issuer>", in a population of the plugin's, with no label. A plugin's issuers are listed while its
// declarations are bound, vouched for by no one while it does not run, and ended once it is installed no more.
type IssuerWriter struct {
	source    CredentialSource
	installed Installed

	// mu guards the fields below and nothing else.
	mu sync.Mutex
	// listed holds the plugins whose scope was listed, in this run or an earlier one, and not ended.
	listed map[string]struct{}
	over   int
}

// NewIssuerWriter returns the writer of the issuers over what the host knows of them and of the installed plugins.
func NewIssuerWriter(source CredentialSource, installed Installed) *IssuerWriter {
	return &IssuerWriter{source: source, installed: installed, mu: sync.Mutex{}, listed: make(map[string]struct{}), over: 0}
}

// Name is the type of the issuers.
func (*IssuerWriter) Name() string { return IssuerType }

// Sensitivity is sensitive: an issuer is its identity, and nothing else.
func (*IssuerWriter) Sensitivity() Sensitivity { return Sensitive }

// Remembers takes in the plugins of which the history holds a live issuer.
func (w *IssuerWriter) Remembers(scopes []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, scope := range scopes {
		if plugin, ok := issuerPlugin(scope); ok {
			w.listed[plugin] = struct{}{}
		}
	}
}

// Marks counts the issuers left out for the bound.
func (w *IssuerWriter) Marks() Marks {
	w.mu.Lock()
	defer w.mu.Unlock()
	return Marks{OverCap: w.over, Withheld: 0, Invalid: 0, KeysRefused: 0}
}

// Lists says what the host sees of the issuers. A topic that names a plugin asks only whether the plugin is gone: a
// change of what a plugin declares has its own topic. It never fails.
func (w *IssuerWriter) Lists(ctx context.Context, topic string) ([]Listing, error) {
	installed, known := w.installed()
	if !readsFacts(topic) {
		w.mu.Lock()
		defer w.mu.Unlock()
		if _, listed := w.listed[topic]; !listed || !gone(topic, installed, known) {
			return nil, nil
		}
		delete(w.listed, topic)
		return []Listing{{Scope: IssuerScope(topic), Members: nil, Fate: Ended, Owner: ""}}, nil
	}
	facts := w.source(ctx)
	w.mu.Lock()
	defer w.mu.Unlock()
	members, bound, cut := w.membersOf(facts)
	var ended, unvouched, listed []Listing
	for _, plugin := range slices.Sorted(maps.Keys(w.listed)) {
		switch _, runs := bound[plugin]; {
		case runs && !cut[plugin]:
		case runs:
			unvouched = append(unvouched, Listing{Scope: IssuerScope(plugin), Members: nil, Fate: Unvouched, Owner: ""})
		case gone(plugin, installed, known):
			delete(w.listed, plugin)
			ended = append(ended, Listing{Scope: IssuerScope(plugin), Members: nil, Fate: Ended, Owner: ""})
		default:
			unvouched = append(unvouched, Listing{Scope: IssuerScope(plugin), Members: nil, Fate: Unvouched, Owner: ""})
		}
	}
	for _, plugin := range slices.Sorted(maps.Keys(bound)) {
		// A plugin that declares no issuer and never did has no population.
		if _, was := w.listed[plugin]; cut[plugin] || !was && len(members[plugin]) == 0 {
			continue
		}
		w.listed[plugin] = struct{}{}
		listed = append(listed, Listing{Scope: IssuerScope(plugin), Members: members[plugin], Fate: Listed, Owner: plugin})
	}
	return slices.Concat(ended, unvouched, listed), nil
}

// gone says whether a plugin is installed no more, which the host cannot say until the plugin system has initialized.
func gone(plugin string, installed map[string]struct{}, known bool) bool {
	_, present := installed[plugin]
	return known && !present
}

// membersOf is the nodes of the issuers of each bound plugin, the bound plugins, and the ones whose issuers do not all fit
// in the bound: such a plugin has no nodes here, so that it is not said to have fewer than it has. The bound is filled in
// the order of the plugins. Facts that are not known bind no plugin. Caller holds mu.
func (w *IssuerWriter) membersOf(facts Credentials) (map[string][]graphhistory.Upsert, map[string]struct{}, map[string]bool) {
	bound := make(map[string]struct{}, len(facts.BoundPlugins))
	if !facts.Known {
		return nil, bound, nil
	}
	for _, plugin := range facts.BoundPlugins {
		bound[plugin] = struct{}{}
	}
	issuers := slices.Clone(facts.Issuers)
	slices.SortFunc(issuers, func(a, b Issuer) int {
		return cmp.Or(strings.Compare(a.Plugin, b.Plugin), strings.Compare(a.Issuer, b.Issuer))
	})
	members, taken := make(map[string][]graphhistory.Upsert), 0
	cut := make(map[string]bool)
	w.over = 0
	for _, issuer := range issuers {
		if _, runs := bound[issuer.Plugin]; !runs || issuer.Issuer == "" {
			continue
		}
		members[issuer.Plugin] = append(members[issuer.Plugin], graphhistory.Upsert{
			Scope: "", Name: IssuerName(issuer.Plugin, issuer.Issuer), Incarnation: "", Keys: nil, Labels: nil, WithheldLabels: nil,
			Attributes: nil, SourceRevision: "", EventTime: "", Edges: nil, EdgeOrigins: nil,
		})
	}
	for _, plugin := range slices.Sorted(maps.Keys(members)) {
		if count := len(members[plugin]); taken+count > MaxIssuers {
			w.over += count
			cut[plugin] = true
			delete(members, plugin)
		} else {
			taken += count
		}
	}
	return members, bound, cut
}
