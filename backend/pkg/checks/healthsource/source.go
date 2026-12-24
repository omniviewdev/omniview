// Package healthsource says to page context what the checks found on one resource: what the findings section of its page
// shows, without the sentence and the evidence of any finding.
package healthsource

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/problemsource"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
)

// quiet is the least time between two words that something changed. What follows computes its answers again at each
// word, which reads the coverage of a connection and the whole list.
const quiet = 100 * time.Millisecond

// Host is what the source asks about connections. [resource.CheckHost] implements it.
type Host interface {
	Serves(pluginID, connection string) bool
	Coverage(pluginID, connection string) resource.CheckConnectionCoverage
	OnChange(subscriber func(pluginID, connection string)) func()
}

// Registry is the list of problems. [problems.Registry] implements it.
type Registry interface {
	ForSubject(plugin, connection, addressKey string) []*problems.Record
	Subscribe(changed func(revision uint64)) func()
}

// Config is what the source stands on. Every member is required.
type Config struct {
	Host     Host
	Registry Registry
	// Checks lists the loaded checks.
	Checks func() []checks.LoadedCheck
}

// Source is the [agentcontext.Health] of the host.
type Source struct{ config Config }

var _ agentcontext.Health = (*Source)(nil)

// New returns a source over the ports of config.
func New(config Config) *Source { return &Source{config: config} }

// Findings is what the checks say of one object. It reads the records that the findings section of the object's page
// reads, and serves them under the same rules: none of a connection that checks do not serve. Of a record it reads the
// state, the severity and the check's id, never its sentence; a check's name is the one of the loaded check.
func (s *Source) Findings(plugin, connection, typ, addressKey string, named func(owner string) bool) agentcontext.Findings {
	coverage := s.config.Host.Coverage(plugin, connection)
	var out agentcontext.Findings
	out.Uncovered = string(coverage.Uncovered(typ))
	records := s.config.Registry.ForSubject(plugin, connection, addressKey)
	// Asked after the records are read: what ended meanwhile is not said.
	if !s.config.Host.Serves(plugin, connection) {
		out.Uncovered = cmp.Or(out.Uncovered, string(resource.CheckCoverageWaiting))
		return out
	}
	// The checks that have a finding on the object, of any state, judged it.
	judged := map[string]bool{}
	var loaded []checks.LoadedCheck
	for _, record := range records {
		if record.Source.Name != problemsource.Name || !strings.HasPrefix(record.Key, problemsource.FindingKey) {
			continue
		}
		id := record.Labels["check"]
		judged[id] = true
		if !count(&out, record) || len(out.Listed) == agentcontext.MaxListedFindings {
			continue
		}
		if loaded == nil {
			loaded = s.config.Checks()
		}
		// A check that is not loaded has no known owner, and is not named.
		i := slices.IndexFunc(loaded, func(one checks.LoadedCheck) bool { return one.Data.ID == id })
		if i >= 0 && named(loaded[i].Owner) {
			out.Listed = append(out.Listed, agentcontext.Finding{Check: id, Title: loaded[i].Data.Title, Severity: record.Severity})
		}
	}
	if out.Uncovered == "" {
		out.CouldNotJudge = coverage.Unjudged(typ, func(check string) bool { return judged[check] })
	}
	return out
}

// count counts one finding under where it stands, and says whether it is open and confirmed, which alone is listed.
func count(out *agentcontext.Findings, record *problems.Record) bool {
	switch {
	case record.State == problems.StateSuppressed:
		out.Suppressed++
	case record.State == problems.StateSnoozed:
		out.Snoozed++
	case record.State == problems.StateResolving:
		out.Resolving++
	case record.Stale || record.Unknown:
		out.Stale++
	default:
		out.Open++
		if record.Severity.Rank() > out.Worst.Rank() {
			out.Worst = record.Severity
		}
		return true
	}
	return false
}

// Follow tells changed of every change of the list of problems, and of every change of what the checks of a connection
// hold, which can change what is covered without changing the list. A burst of them is told once: changed is called at
// most once in each [quiet], and not after the function that Follow answers has returned.
func (s *Source) Follow(changed func()) func() {
	var (
		mu     sync.Mutex
		timer  *time.Timer
		closed bool
	)
	tell := func() {
		mu.Lock()
		defer mu.Unlock()
		timer = nil
		// changed does not block ([agentcontext.Health]), so that it is called under the lock that stop takes.
		if !closed {
			changed()
		}
	}
	gather := func() {
		mu.Lock()
		defer mu.Unlock()
		if !closed && timer == nil {
			timer = time.AfterFunc(quiet, tell)
		}
	}
	list := s.config.Registry.Subscribe(func(uint64) { gather() })
	host := s.config.Host.OnChange(func(string, string) { gather() })
	return func() {
		list()
		host()
		mu.Lock()
		defer mu.Unlock()
		closed = true
		if timer != nil {
			timer.Stop()
		}
	}
}
