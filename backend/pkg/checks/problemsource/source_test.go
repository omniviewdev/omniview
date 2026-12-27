package problemsource_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/omniview/backend/pkg/checks/problemsource"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

const (
	plugin     = "demo"
	connection = "c1"
	engineID   = "engine-c1"
	checkID    = plugin + "/widget.failed"
)

type host struct {
	engine *checks.Engine

	mu         sync.Mutex
	gone       bool
	damaged    bool
	coverage   resource.CheckConnectionCoverage
	background bool
	// named counts the records made of findings, each of which asks for the names of its type.
	named int
	// resolved counts the reads of the resolved findings.
	resolved int
	// during runs while a connection is rebuilt.
	during func()
	// loading has the next read of the loaded checks find none: they are being loaded.
	loading bool
}

func (h *host) set(change func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	change()
}

func (h *host) Connected(p, c string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.gone && p == plugin && c == connection
}

func (h *host) resolvedReads() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.resolved
}

func (h *host) Findings(_, _ string, query checks.Query) checks.Snapshot {
	if query.State == checks.StateResolved {
		h.set(func() { h.resolved++ })
	}
	query.Connection = engineID
	return h.engine.Findings(query)
}

func (h *host) Coverage(string, string) resource.CheckConnectionCoverage {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.coverage
}

func (h *host) TypeNamed(string, string, string) string { return "" }

func (h *host) Suggestible(string, string, string, string) []string { return nil }

func (h *host) TypeNames(_, _, typ string) [3]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.named++
	if typ != "widget" {
		return [3]string{}
	}
	return [3]string{"Widget"}
}

// counted counts the publications of each connection.
type counted struct {
	*problems.Registry
	mu        sync.Mutex
	published int
	proofs    int
	// knows is what was last said of the connection to be known of what it does not hold.
	knows func(typ, check string) bool
}

func (c *counted) Publish(source problems.Source, records []problems.Record, gone []string) {
	c.mu.Lock()
	c.published++
	c.mu.Unlock()
	c.Registry.Publish(source, records, gone)
}

func (c *counted) Proofs(source problems.Source, proofs map[string]problems.Proof) {
	c.mu.Lock()
	c.proofs++
	c.mu.Unlock()
	c.Registry.Proofs(source, proofs)
}

func (c *counted) Answered(source problems.Source, gone func(typ, check string) bool) {
	if source.Connection == connection {
		c.mu.Lock()
		c.knows = gone
		c.mu.Unlock()
	}
	c.Registry.Answered(source, gone)
}

func (c *counted) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.published
}

type rig struct {
	engine   *checks.Engine
	inputs   *memports.Inputs
	host     *host
	registry *counted
	source   *problemsource.Source
}

func failed(key, status string) memports.Object {
	return memports.Object{Key: key, Durable: true, Authority: "authority-1", Facts: map[string]resourcev2.FactValue{"status": resourcev2.StringFact(status)}}
}

// redactor keeps no value of a sensitive subject, as the host's does.
type redactor struct{}

func (redactor) Redact(_ context.Context, subject *checks.Subject, _ string, value json.RawMessage) (json.RawMessage, error) {
	if subject.Sensitive {
		return nil, checks.ErrWithheld
	}
	return value, nil
}

func observed() checks.Connection { return checks.Connection{ID: engineID, Provider: plugin} }

func newRig(t testing.TB) *rig {
	t.Helper()
	r := &rig{engine: nil, inputs: memports.NewInputs(), host: nil, registry: nil, source: nil}
	r.engine = checks.New(context.Background(), checks.Ports{
		Inputs: r.inputs, Settings: memports.NewSettings(), Clock: checks.SystemClock(), Sink: new(memports.Sink),
		Redactor: redactor{}, Bindings: nil,
	}, checks.Options{Workers: 1, Turn: 0, PluginFindings: 0, MinClockStep: 0})
	t.Cleanup(func() { require.NoError(t, r.engine.Close()) })
	require.Empty(t, r.engine.LoadPacks(plugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{{
		ID: checkID, Version: "1.0.0", Title: "Widget has failed", Category: check.CategoryReliability,
		Severity: severity.Error, Maturity: check.MaturityStable, Target: check.Target{Provider: plugin, Type: "widget"},
		When: `self.facts.status == "failed"`, Message: "the widget has failed",
		Evidence: map[string]string{
			"status": "self.facts.status", "token": `has(self.facts.token) ? self.facts.token : ""`,
			"ownerKind": `has(self.facts.owner) ? "Set" : ""`, "ownerName": `has(self.facts.owner) ? self.facts.owner : ""`,
		},
	}}}}))
	require.NoError(t, r.engine.Observe(observed()))
	r.host = &host{engine: r.engine, mu: sync.Mutex{}, gone: false, damaged: false, coverage: resource.CheckConnectionCoverage{}, background: true}
	r.registry = &counted{Registry: problems.New(nil), mu: sync.Mutex{}, published: 0, proofs: 0, knows: nil}
	t.Cleanup(r.registry.Close)
	r.source = problemsource.New(problemsource.Config{
		Host: r.host, Registry: r.registry,
		Checks: func() []checks.LoadedCheck {
			r.host.mu.Lock()
			defer r.host.mu.Unlock()
			if r.host.loading {
				r.host.loading = false
				return nil
			}
			return r.engine.Checks()
		},
		Damaged: func(string, string) bool {
			r.host.mu.Lock()
			defer r.host.mu.Unlock()
			if r.host.during != nil {
				r.host.during()
			}
			return r.host.damaged
		},
		Background: func() bool {
			r.host.mu.Lock()
			defer r.host.mu.Unlock()
			return r.host.background
		},
	})
	t.Cleanup(r.source.Close)
	return r
}

func (r *rig) put(objects ...memports.Object) {
	r.inputs.Replace(observed(), "widget", objects...)
	r.engine.Flush()
}

// changed tells the source and lets it rebuild.
func (r *rig) changed() {
	synctest.Wait()
	r.engine.Flush()
	r.source.Changed(plugin, connection)
	time.Sleep(time.Second)
	synctest.Wait()
}

func (r *rig) rows() map[string]*problems.Record {
	out := map[string]*problems.Record{}
	for _, record := range r.registry.Snapshot().Records {
		key := record.Key
		if strings.HasPrefix(key, problemsource.FindingKey) {
			key = "finding " + record.Subject.Reference.Address.ID
		}
		out[key] = record
	}
	return out
}

func TestAFindingIsARecordThatStaysWhileItSaysTheSame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.put(failed("one", "failed"))
		r.changed()

		row := r.rows()["finding one"]
		require.NotNil(t, row)
		require.Equal(t, "Widget has failed", row.Label)
		require.Equal(t, "the widget has failed", row.Title)
		require.Equal(t, severity.Error, row.Severity)
		require.Equal(t, [3]string{"Widget"}, row.TypeNames)
		require.Equal(t, checkID, row.Labels["check"])
		require.Equal(t, problems.SubjectResource, row.Subject.Kind)

		r.changed()

		require.Same(t, row, r.rows()["finding one"])
		require.Equal(t, 1, r.host.named, "an unchanged finding is not made into a record again")
	})
}

func TestAClearedFindingCoolsAndAGoneOneLeaves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.put(failed("cleared", "failed"), failed("removed", "failed"))
		r.changed()

		r.put(failed("cleared", "fine"))
		r.changed()

		rows := r.rows()
		require.Equal(t, problems.StateResolving, rows["finding cleared"].State)
		require.NotContains(t, rows, "finding removed", "its subject is gone: nothing was seen of it")
	})
}

func TestNothingOfAConnectionThatIsNotCheckedStays(t *testing.T) {
	for name, stop := range map[string]func(r *rig){
		"stopped": func(r *rig) { r.host.set(func() { r.host.gone = true }) },
		"off":     func(r *rig) { r.host.set(func() { r.host.coverage = resource.CheckConnectionCoverage{Off: true} }) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t)
				r.put(failed("cooling", "failed"), failed("live", "failed"))
				r.changed()
				r.put(failed("cooling", "fine"), failed("live", "failed"))
				r.changed()
				require.Len(t, r.rows(), 2)

				stop(r)
				r.changed()

				require.Empty(t, r.rows(), "what cools down among them")
			})
		})
	}
}

func TestAFindingsRecordSaysWhatTheFindingSays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		scoped := failed("one", "failed")
		scoped.Scope = []resourcev2.ScopeEntry{{Dimension: "area", Value: "north"}}
		r.put(scoped)
		r.changed()
		row := r.rows()["finding one"]
		require.Equal(t, "north", row.Labels["scope.area"])
		require.Equal(t, "widget", row.Labels["type"])
		require.NotEmpty(t, row.Subject.AddressKey)
		require.NotEmpty(t, row.EvidenceDigest)
		require.False(t, row.Stale)

		r.engine.Reenable(checkID, engineID)
		r.host.engine.Findings(checks.Query{})
	})
}

// What owns a thing is what the check's evidence says of it: the host follows nothing to find it.
func TestAFindingsRecordNamesTheOwnerItsEvidenceSays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		owned := failed("one", "failed")
		owned.Facts["owner"] = resourcev2.StringFact("web")
		r.put(owned, failed("two", "failed"))
		r.changed()

		rows := r.rows()
		require.Equal(t, "web", rows["finding one"].Labels["owner"])
		require.Equal(t, "Set", rows["finding one"].Labels["ownerKind"])
		require.NotEmpty(t, rows["finding one"].Group)
		require.NotContains(t, rows["finding two"].Labels, "owner")
		require.NotContains(t, rows["finding two"].Labels, "ownerKind")
		require.Empty(t, rows["finding two"].Group)
	})
}

func TestAResourcesFindingsAreFoundByItsAddressKey(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		// The subject key of an object with a durable identity is not the key of its address.
		object := failed("durable:one", "failed")
		object.Scope = []resourcev2.ScopeEntry{{Dimension: "area", Value: "north"}}
		r.put(object)
		r.changed()
		address := r.rows()["finding durable:one"].Subject.Reference.Address
		key, err := resourcev2.AddressKey(address)
		require.NoError(t, err)

		of := r.registry.ForSubject(plugin, connection, key)

		require.Len(t, of, 1)
		require.Equal(t, "the widget has failed", of[0].Title)
	})
}

func TestNothingOfASensitiveValueReachesARecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		secret := failed("one", "failed")
		secret.Sensitive = true
		secret.Facts["token"] = resourcev2.StringFact("canary-s3cret")
		r.put(secret)
		r.changed()

		row := r.rows()["finding one"]
		require.NotNil(t, row)
		// The reference holds the address alone, and these inputs name no authority, so it is written by itself.
		kept := *row
		reference := kept.Subject.Reference
		kept.Subject.Reference = nil
		written, err := json.Marshal([]any{kept, reference.Address.ID, reference.Address.Type, len(reference.Address.Scope)})
		require.NoError(t, err)
		require.NotContains(t, string(written), "canary-s3cret")
	})
}

func TestWhatWasNotCheckedIsSaidAndNeverReadsAsHealthy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.host.set(func() {
			r.host.coverage = resource.CheckConnectionCoverage{
				Unread: resource.CheckCoverageWaiting,
				Types: []resource.CheckTypeCoverage{
					{Type: "a", Reason: resource.CheckCoverageDenied}, {Type: "b", Reason: resource.CheckCoverageDenied},
				},
				Engine: checks.Coverage{
					Quarantines: []checks.Quarantine{{Check: checkID}},
					Rows: []checks.CoverageRow{
						{Check: checkID, Unknown: map[check.Reason]uint64{check.ReasonMissing: 1}}, //nolint:exhaustive // One reason.
						{Check: "demo/other", Refused: []string{"fact"}},
					},
				},
			}
		})
		r.changed()

		rows := r.rows()
		require.ElementsMatch(t, []string{"unread", "types:denied", "quarantine:" + checkID, "unknown:demo/other"}, keys(rows))
		require.Contains(t, rows["types:denied"].Title, "2 types")
		require.Equal(t, "Widget has failed", rows["quarantine:"+checkID].Label)
		for key, row := range rows {
			require.True(t, row.Unknown, key)
			require.Equal(t, problems.SubjectConnection, row.Subject.Kind, key)
		}

		// A connection with nothing read and no type named is still said not to be checked.
		r.host.set(func() {
			r.host.coverage = resource.CheckConnectionCoverage{Unread: resource.CheckCoverageUnavailable}
		})
		r.changed()
		require.Equal(t, []string{"unread"}, keys(r.rows()), "what is read again leaves at once")

		r.host.set(func() {
			r.host.coverage = resource.CheckConnectionCoverage{
				Types: []resource.CheckTypeCoverage{{Type: "a", Reason: resource.CheckCoverageDenied}},
			}
		})
		r.changed()
		require.Contains(t, r.rows()["types:denied"].Title, "1 type (")

		// A type that was listed in part was checked for what it listed.
		r.host.set(func() {
			r.host.coverage = resource.CheckConnectionCoverage{
				Types: []resource.CheckTypeCoverage{{Type: "a", Reason: resource.CheckCoverageIncomplete}},
			}
		})
		r.changed()
		require.Equal(t, "Only partly checked: 1 type: a.", r.rows()["types:incomplete"].Title)

		r.host.set(func() { r.host.damaged, r.host.coverage = true, resource.CheckConnectionCoverage{Off: true} })
		r.changed()
		require.Equal(t, []string{"settings"}, keys(r.rows()))

		r.host.set(func() { r.host.damaged, r.host.background = false, false })
		r.changed()
		require.Equal(t, []string{"background"}, keys(r.rows()))
	})
}

func keys(rows map[string]*problems.Record) []string {
	out := make([]string, 0, len(rows))
	for key := range rows {
		out = append(out, key)
	}
	return out
}

// When a finding of a type and a check that is not listed is known not to be there.
func TestWhatIsNotListedIsKnownGoneOnlyWhereItWasRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.put(failed("a", "failed"))
		row := checks.CoverageRow{Type: "widget", Check: checkID}
		full := resource.CheckConnectionCoverage{
			Reads:  []checks.Target{{Check: checks.CheckInfo{ID: checkID}, Type: "widget"}},
			Engine: checks.Coverage{Rows: []checks.CoverageRow{row}},
		}
		// gone says whether a widget's finding of a check is known not to be there, once the connection is as change has it.
		gone := func(check string, change func(coverage *resource.CheckConnectionCoverage)) bool {
			r.host.set(func() {
				r.host.gone, r.host.coverage = false, full
				r.host.coverage.Engine.Rows = []checks.CoverageRow{row}
				change(&r.host.coverage)
			})
			r.changed()
			r.registry.mu.Lock()
			defer r.registry.mu.Unlock()
			return r.registry.knows != nil && r.registry.knows("widget", check)
		}
		asIs := func(*resource.CheckConnectionCoverage) {}
		assert.True(t, gone(checkID, asIs))
		assert.False(t, gone("demo/unloaded", asIs), "a plugin that stopped or crashed took its checks")
		refused := func(typ string, reason resource.CheckCoverageReason) func(*resource.CheckConnectionCoverage) {
			return func(c *resource.CheckConnectionCoverage) {
				c.Types = []resource.CheckTypeCoverage{{Type: typ, Reason: reason}}
			}
		}
		for _, reason := range []resource.CheckCoverageReason{
			resource.CheckCoverageWaiting, resource.CheckCoverageDenied, resource.CheckCoverageUnavailable,
			resource.CheckCoverageOverLimit, resource.CheckCoverageIncomplete, resource.CheckCoverageNotLent,
			resource.CheckCoverageNotFollowed,
		} {
			assert.False(t, gone(checkID, refused("widget", reason)), reason)
			assert.True(t, gone(checkID, refused("gadget", reason)), "another type: %s", reason)
		}
		assert.True(t, gone(checkID, refused("widget", resource.CheckCoverageUnsupported)), "the connection does not have it")
		assert.False(t, gone(checkID, func(c *resource.CheckConnectionCoverage) { c.Engine.Rows[0].First = true }), "not judged yet")
		assert.False(t, gone(checkID, func(c *resource.CheckConnectionCoverage) {
			c.Engine.Rows = []checks.CoverageRow{{Type: "gadget", Check: checkID}}
		}), "on, and not begun on the type")
		assert.True(t, gone(checkID, func(c *resource.CheckConnectionCoverage) {
			c.Reads, c.Engine.Rows = nil, nil
		}), "turned off")
		assert.True(t, gone(checkID, func(c *resource.CheckConnectionCoverage) { *c = resource.CheckConnectionCoverage{Off: true} }), "off for the connection")
		assert.False(t, gone(checkID, func(c *resource.CheckConnectionCoverage) { c.Unread = resource.CheckCoverageWaiting }))
		// The engine stays stale for as long as a refused type waits for a pass that it never gets.
		assert.True(t, gone(checkID, func(c *resource.CheckConnectionCoverage) {
			refused("gadget", resource.CheckCoverageDenied)(c)
			c.Engine.Stale = true
		}), "another type was taken away and never judged again")
		assert.False(t, gone(checkID, func(*resource.CheckConnectionCoverage) { r.host.gone = true }), "a connection that stopped")
		assert.False(t, gone(checkID, func(*resource.CheckConnectionCoverage) {
			r.host.during = func() { r.host.loading, r.host.during = true, nil }
		}), "a check that loaded while the connection was read")
		r.host.set(func() { r.host.during, r.host.loading = nil, false })
		assert.False(t, gone(checkID, func(*resource.CheckConnectionCoverage) {
			r.host.during = func() { r.host.gone = true }
		}), "one that stopped while it was read")
	})
}

// A check of a plugin that the connection lends to says nothing of its findings once it counts no more: its grant was
// taken, or it is not there.
func TestALentChecksCauseIsKnownGoneOnlyWhileItsCheckCounts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		require.Empty(t, r.engine.LoadPacks("lent", []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{{
			ID: "lent/widget.old", Version: "1.0.0", Title: "Widget is old", Category: check.CategoryReliability,
			Severity: severity.Error, Maturity: check.MaturityStable, Target: check.Target{Provider: plugin, Type: "widget"},
			When: `self.facts.status == "old"`, Message: "the widget is old",
		}}}}))
		lent := "lent/widget.old"
		full := resource.CheckConnectionCoverage{
			Reads:  []checks.Target{{Check: checks.CheckInfo{ID: lent}, Type: "widget"}},
			Engine: checks.Coverage{Rows: []checks.CoverageRow{{Type: "widget", Check: lent}}},
		}
		var taken bool
		full.CountingWhere(func(id, typ string) bool { return !taken && id == lent && typ == "widget" })
		gone := func() bool {
			r.host.set(func() { r.host.coverage = full })
			r.put(failed("a", "failed"))
			r.changed()
			r.registry.mu.Lock()
			defer r.registry.mu.Unlock()
			return r.registry.knows != nil && r.registry.knows("widget", lent)
		}

		assert.True(t, gone())
		taken = true
		assert.False(t, gone(), "the grant was taken")
		taken = false
		assert.True(t, gone(), "given back and judged")
		full.Engine.Rows[0].First = true
		assert.False(t, gone(), "given back and not judged yet")
		full.Engine.Rows[0].First = false
		full.Types = []resource.CheckTypeCoverage{{Type: "widget", Reason: resource.CheckCoverageNotLent}}
		gone()
		assert.Equal(t, "lent", r.rows()["types:not-lent"].Quotes, "the row names the lender's check")
		full.Types = nil
		require.Empty(t, r.engine.LoadPacks("lent", nil))
		assert.False(t, gone(), "the plugin that lends the check stopped")
	})
}

func TestManyChangesAreOneRebuildInAWhileAndAnIdleSourceDoesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.put(failed("one", "failed"))
		synctest.Wait()

		for range 1000 {
			r.source.Changed(plugin, connection)
		}
		time.Sleep(time.Second)
		synctest.Wait()

		require.Equal(t, 1, r.registry.count())
		time.Sleep(time.Hour)
		synctest.Wait()
		require.Equal(t, 1, r.registry.count())

		// Changes that do not stop are a rebuild in each while, not one for each change.
		for range 100 {
			r.source.Changed(plugin, connection)
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		require.InDelta(t, 11, r.registry.count(), 2)
	})
}

// Whether the list lags is of one connection: what waits for a rebuild of another says nothing of this one.
func TestTheListIsBehindTheConnectionsThatWaitForARebuild(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.source.Changed(plugin, connection)

		require.True(t, r.source.Behind(plugin, connection))
		require.False(t, r.source.Behind(plugin, "another"))
		require.False(t, r.source.Behind("another", connection))
		require.True(t, r.source.Behind("", ""), "of any")

		var rebuilding, other bool
		r.host.set(func() {
			r.host.during = func() {
				rebuilding, other = rebuilding || r.source.Behind(plugin, connection), other || r.source.Behind(plugin, "another")
			}
		})
		time.Sleep(time.Second)
		synctest.Wait()

		require.True(t, rebuilding, "while the rebuild runs")
		require.False(t, other)

		require.False(t, r.source.Behind(plugin, connection))
		require.False(t, r.source.Behind("", ""))
	})
}

func TestAConnectionThatStopsLeavesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.put(failed("one", "failed"))
		for range 100 {
			r.host.set(func() { r.host.gone = false })
			r.changed()
			require.Len(t, r.rows(), 1)
			r.host.set(func() { r.host.gone = true })
			r.changed()
			require.Empty(t, r.rows())
		}
	})
}
