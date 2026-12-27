package resource

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The checks of a plugin run on another plugin's connection where the types they target are lent to it, by the one rule
// of what a plugin reads of another's connection ([access.Judge]). The checks read the objects as the host reads them for
// the owner's own checks, and asks the other plugin nothing. What they read of a lent object is masked as every other
// lent read is, they read no binding and only the facts that the host derives from the object itself, and nothing that
// was found is kept once the type is not lent.

const (
	// checkNotFollowed says that a lent check does not run because no check of the connection's own plugin, and none of
	// the person's, reads what it needs.
	checkNotFollowed access.LendingReason = "not-followed"
	// userChecks is the owner of the checks that a person wrote, which is no plugin.
	userChecks = "user"
	// lentMetadata is the member of a body that holds the labels, and lentLabelSteps the steps to one label beneath it.
	lentMetadata   = "metadata"
	lentLabelSteps = 3
)

// CheckNotRun is a check of another plugin than the connection's that judges no object of a type, since the type is not
// lent to it.
type CheckNotRun struct {
	Check, Plugin, Type string
	Reason              access.LendingReason
}

// checkOwner is the plugin that ships a check, by the id of the check.
func checkOwner(id string) string {
	owner, _, _ := strings.Cut(id, "/")
	return owner
}

type checkLoanKey struct{ plugin, typ string }

// checkLent is what the checks of other plugins read of one connection that the engine watches.
type checkLent struct {
	owner string
	// loans holds a loan for each type that a plugin's checks target and that is lent to it.
	loans map[checkLoanKey]*checks.Loan
}

// checkLending is what the feed tells the engine of who reads what. mu is held by nothing that calls anything.
type checkLending struct {
	mu sync.RWMutex
	of map[checks.Connection]*checkLent
}

var _ checks.Lender = (*checkFeed)(nil)

// Loan implements checks.Lender. A plugin reads nothing of a connection that is not its own but what a loan says.
func (f *checkFeed) Loan(connection checks.Connection, plugin, typ string) (*checks.Loan, bool) {
	f.lending.mu.RLock()
	defer f.lending.mu.RUnlock()
	lent := f.lending.of[connection]
	if lent == nil {
		return nil, false
	}
	if plugin == lent.owner || plugin == userChecks {
		return nil, true
	}
	loan := lent.loans[checkLoanKey{plugin: plugin, typ: typ}]
	return loan, loan != nil
}

// owned says whose a connection is, before the engine watches it.
func (f *checkFeed) owned(connection checks.Connection, owner string) {
	f.lending.mu.Lock()
	defer f.lending.mu.Unlock()
	f.lending.of[connection] = &checkLent{owner: owner, loans: nil}
}

func (f *checkFeed) disowned(connection checks.Connection) {
	f.lending.mu.Lock()
	defer f.lending.mu.Unlock()
	delete(f.lending.of, connection)
}

// setLoans makes loans the ones of a connection, and returns the types of which what a plugin may read is not what it was,
// ordered.
func (f *checkFeed) setLoans(connection checks.Connection, loans map[checkLoanKey]*checks.Loan) []checks.Relent {
	f.lending.mu.Lock()
	defer f.lending.mu.Unlock()
	lent := f.lending.of[connection]
	if lent == nil {
		return nil
	}
	var changed []checks.Relent
	for key, loan := range lent.loans {
		if now := loans[key]; now == nil || now.Facts.ContentKey() != loan.Facts.ContentKey() {
			changed = append(changed, checks.Relent{Type: key.typ, Plugin: key.plugin})
		}
	}
	for key := range loans {
		if lent.loans[key] == nil {
			changed = append(changed, checks.Relent{Type: key.typ, Plugin: key.plugin})
		}
	}
	lent.loans = loans
	slices.SortFunc(changed, func(a, b checks.Relent) int {
		return cmp.Or(strings.Compare(a.Type, b.Type), strings.Compare(a.Plugin, b.Plugin))
	})
	return changed
}

// held is the loan that is in force, where there is one.
func (f *checkFeed) held(connection checks.Connection, key checkLoanKey) *checks.Loan {
	f.lending.mu.RLock()
	defer f.lending.mu.RUnlock()
	if lent := f.lending.of[connection]; lent != nil {
		return lent.loans[key]
	}
	return nil
}

// lendingOf is what the manifests give the checks of plugin of the connections of owner: nothing where nothing lends.
func (h *CheckHost) lendingOf(plugin, owner string) PluginLending {
	if h.lending == nil {
		var none PluginLending
		return none
	}
	return h.lending(plugin, owner)
}

// lend works out what the checks of other plugins read of a connection by its catalog and by the manifests as they are
// now, and takes back what they may read no more before it returns. It does nothing while neither the catalog nor what is
// lent has changed (LendingChanged). Only the connection's goroutine calls it.
func (c *checkConnection) lend(asked context.Context, connection checks.Connection, catalog *resourcev2.Catalog) {
	h := c.host
	h.mu.Lock()
	seq, done := c.lendingSeq, c.lentBy == catalog && c.lentSeq == c.lendingSeq
	h.mu.Unlock()
	if done {
		return
	}
	lenders, loans, refused := c.judgeLoans(catalog)

	h.mu.Lock()
	if !c.stands(asked) {
		h.mu.Unlock()
		return
	}
	lendersChanged := !slices.Equal(c.lenders, lenders)
	covered := lendersChanged || !maps.Equal(c.refused, refused)
	c.lenders, c.refused, c.lentBy, c.lentSeq = lenders, refused, catalog, seq
	reread := h.changed
	h.mu.Unlock()

	if changed := h.feed.setLoans(connection, loans); len(changed) != 0 {
		h.engine.Relend(connection.ID, changed)
		covered = true
	}
	// Which checks run on the connection is another thing now: the engine reads the settings again.
	if lendersChanged && reread != nil {
		reread(connection.ID)
	}
	if covered {
		h.announceCoverage(c.key)
	}
}

// unsaid says that nothing is listed of a refused type: a target that names many types says nothing of those that its
// plugin did not ask for.
func unsaid(judged access.Lending, targets []checks.Target, typ string) bool {
	return judged.Reason == access.LendingNotAsked && !slices.ContainsFunc(targets, func(target checks.Target) bool { return target.Type == typ })
}

// judgeLoans is what the manifests give now: the other plugins that ask something of the connection's, and for each type
// that a check of one targets the loan it is read by, or why it is not lent.
func (c *checkConnection) judgeLoans(catalog *resourcev2.Catalog) ([]string, map[checkLoanKey]*checks.Loan, map[checkLoanKey]access.LendingReason) {
	h := c.host
	owner := access.Key{Plugin: c.key.pluginID, Connection: c.key.connection}
	var lenders []string
	refused := make(map[checkLoanKey]access.LendingReason)
	loans := make(map[checkLoanKey]*checks.Loan)
	for _, plugin := range h.engine.Plugins(catalog.Provider) {
		if plugin == owner.Plugin || plugin == userChecks {
			continue
		}
		lending := h.lendingOf(plugin, owner.Plugin)
		if lending.Requirement.Plugin != owner.Plugin {
			continue
		}
		lenders = append(lenders, plugin)
		targets := h.engine.Targets(plugin)
		for i := range catalog.Types {
			descriptor := &catalog.Types[i]
			if !slices.ContainsFunc(targets, func(target checks.Target) bool {
				return target.Provider == catalog.Provider && checkPatternMatches(target.Type, descriptor.Type)
			}) {
				continue
			}
			key := checkLoanKey{plugin: plugin, typ: descriptor.Type}
			terms := lending.terms(lentOperationEnumerate, descriptor.Type)
			terms.Listed, terms.NeverLent = true, NeverLent(*descriptor)
			judged := access.Judge(plugin, owner, terms)
			if judged.State == access.Lent {
				loans[key] = h.loanOf(c, descriptor)
				continue
			}
			if unsaid(judged, targets, descriptor.Type) {
				continue
			}
			refused[key] = judged.Reason
		}
	}
	return lenders, loans, refused
}

// loanOf is how the checks of another plugin read a type: the facts that the host derives from any object, and the object
// as it is lent.
func (h *CheckHost) loanOf(c *checkConnection, descriptor *resourcev2.ResourceType) *checks.Loan {
	//nolint:exhaustruct // Only what names the host's own facts: the plugin's facts are not lent.
	facts, err := eval.NewFacts(resourcev2.ResourceType{
		Type: descriptor.Type, IdentityDimensions: descriptor.IdentityDimensions, QueryDimensions: descriptor.QueryDimensions,
	})
	if err != nil {
		facts = nil
	}
	typ := descriptor.Type
	return &checks.Loan{Facts: facts, Subject: func(subject checks.Subject) checks.Subject { return h.lentSubject(c, typ, subject) }}
}

// lentSubject is an object as the checks of another plugin read it.
func (h *CheckHost) lentSubject(c *checkConnection, typ string, subject checks.Subject) checks.Subject {
	if facts, ok := subject.Facts.(derived.CheckFacts); ok {
		facts.Facts, facts.Labels = nil, lentLabels(facts.Labels)
		subject.Facts = facts
	} else {
		subject.Facts = nil
	}
	if read := subject.Body; read != nil {
		subject.Body = func(ctx context.Context) (resourcev2.Value, error) {
			body, err := read(ctx)
			if err != nil {
				return body, err
			}
			h.mu.Lock()
			schema, known := c.schemas[typ]
			h.mu.Unlock()
			// A schema that is not held any more says nothing of what it marked.
			return maskLentBody(body, !known || schema.places.Everything || len(schema.places.Paths) != 0)
		}
	}
	return subject
}

// maskLentBody takes out of a body, which is the caller's to change and from which the values that its schema marks are out,
// what a window that is lent the object is not told: the copies kept as text where the schema marks a place, and what a
// page of the owner covers by the host's rule of what may be secret.
func maskLentBody(body resourcev2.Value, marked bool) (resourcev2.Value, error) {
	if marked {
		body = withoutTextCopies(body)
	}
	var unmarked resourcecatalog.WriteOnly
	found, err := coveredOf(body, unmarked)
	if err != nil {
		var none resourcev2.Value
		return none, errCheckBody
	}
	for _, path := range found {
		setNull(&body, path)
	}
	return body, nil
}

// lentLabels is the labels of an object with what a page would cover read as withheld. The map given is not changed.
func lentLabels(labels map[string]string) map[string]string {
	if len(labels) == 0 {
		return labels
	}
	members := make(map[string]any, len(labels))
	for key, value := range labels {
		members[key] = value
	}
	body, err := resourcev2.ValueFromNative(map[string]any{lentMetadata: map[string]any{"labels": members}})
	if err != nil {
		return nil
	}
	var unmarked resourcecatalog.WriteOnly
	found, err := coveredOf(body, unmarked)
	if err != nil {
		return nil
	}
	out := labels
	for i, path := range found {
		if i == 0 {
			out = maps.Clone(labels)
		}
		if len(path) == lentLabelSteps {
			out[path[2]] = resourcecatalog.Withheld
		}
	}
	return out
}

// checkTargetsMatch says whether a target matches a type, and whether one that does reads bodies.
func checkTargetsMatch(targets []checks.Target, typ string) (bool, bool) {
	matched, body := false, false
	for i := range targets {
		if checkPatternMatches(targets[i].Type, typ) {
			matched, body = true, body || targets[i].Body
		}
	}
	return matched, body
}

// restrict holds what the checks of other plugins read to what the checks of the connection's own plugin, and the
// person's, read already: another plugin's check opens no source, and asks for no schema and no body. It returns the
// checks that therefore do not run, type by type.
func (c *checkConnection) restrict(connection checks.Connection, want map[string]checkWant) []CheckNotRun {
	on, _ := c.host.targets(c.key, &connection)
	var own, others []checks.Target
	for _, target := range on {
		if owner := checkOwner(target.Check.ID); owner == c.key.pluginID || owner == userChecks {
			own = append(own, target)
		} else {
			others = append(others, target)
		}
	}
	if len(others) == 0 {
		return nil
	}
	var missed []CheckNotRun
	for typ, w := range want {
		borrowed, unlent := c.borrowedBy(connection, others, typ)
		// What nothing of another plugin wants stands as it did.
		if borrowed == nil && !unlent {
			continue
		}
		owned, body := checkTargetsMatch(own, typ)
		for i := range borrowed {
			if !owned || borrowed[i].Body && !body {
				id := borrowed[i].Check.ID
				missed = append(missed, CheckNotRun{Check: id, Plugin: checkOwner(id), Type: typ, Reason: checkNotFollowed})
			}
		}
		switch {
		case owned && w.spec.sensitive() && !slices.ContainsFunc(own, func(target checks.Target) bool { return target.Type == typ }):
			// A sensitive type is read for a check that names it, and another plugin's names it for nothing.
			w.reason = CheckCoverageUnsupported
		case owned:
		case w.spec.target.Type == "":
			// A type that another plugin names and the connection does not have is absent, which is said apart.
			continue
		case borrowed != nil:
			w.reason = CheckCoverageNotFollowed
		case c.askedBy(others, typ):
			w.reason = CheckCoverageNotLent
		default:
			// Nobody asked for it: the type stands as with no check of another plugin.
			delete(want, typ)
			continue
		}
		w.body = body
		want[typ] = w
	}
	return missed
}

// borrowedBy lists the checks of other plugins that read a type, which is lent to theirs, and says whether one targets it
// that it is not lent to.
func (c *checkConnection) borrowedBy(connection checks.Connection, others []checks.Target, typ string) ([]checks.Target, bool) {
	var borrowed []checks.Target
	unlent := false
	for i := range others {
		switch {
		case !checkPatternMatches(others[i].Type, typ):
		case c.host.feed.held(connection, checkLoanKey{plugin: checkOwner(others[i].Check.ID), typ: typ}) != nil:
			borrowed = append(borrowed, others[i])
		default:
			unlent = true
		}
	}
	return borrowed, unlent
}

// Lenders lists the plugins, other than the connection's own, whose checks run on a connected connection where its types
// are lent to them.
func (h *CheckHost) Lenders(pluginID, connection string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := h.liveLocked(ingestConnectionKey{pluginID: pluginID, connection: connection}); c != nil {
		return slices.Clone(c.lenders)
	}
	return nil
}

// LendingChanged says that what some plugins lend each other may have changed: a plugin stopped, or was replaced, or its
// checks were loaded or unloaded. It does not wait.
func (h *CheckHost) LendingChanged() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.connections {
		c.lendingSeq++
		c.wake()
	}
}

// notRunLocked lists the checks of other plugins that are on and judge no object of a type, ordered by type and check.
// h.mu is held.
func (c *checkConnection) notRunLocked(on []checks.Target) []CheckNotRun {
	var out []CheckNotRun
	for _, one := range c.unfollowed {
		if slices.ContainsFunc(on, func(target checks.Target) bool { return target.Check.ID == one.Check }) {
			out = append(out, one)
		}
	}
	for key, reason := range c.refused {
		for i := range on {
			if checkOwner(on[i].Check.ID) == key.plugin && checkPatternMatches(on[i].Type, key.typ) {
				out = append(out, CheckNotRun{Check: on[i].Check.ID, Plugin: key.plugin, Type: key.typ, Reason: reason})
			}
		}
	}
	slices.SortFunc(out, func(a, b CheckNotRun) int {
		return cmp.Or(strings.Compare(a.Type, b.Type), strings.Compare(a.Check, b.Check))
	})
	return out
}

// relend works out again, by the catalog that the loans were last made from, what is lent of a connection whose catalog
// is not held. Only the connection's goroutine calls it.
func (c *checkConnection) relend(asked context.Context) {
	h := c.host
	h.mu.Lock()
	observed, catalog := c.observed, c.lentBy
	h.mu.Unlock()
	if observed != nil && catalog != nil {
		c.lend(asked, *observed, catalog)
	}
}

// askedBy says whether a type that a check of another plugin targets is one that its plugin was refused: what it never
// asked for is not listed as refused.
func (c *checkConnection) askedBy(others []checks.Target, typ string) bool {
	c.host.mu.Lock()
	defer c.host.mu.Unlock()
	return slices.ContainsFunc(others, func(target checks.Target) bool {
		_, refused := c.refused[checkLoanKey{plugin: checkOwner(target.Check.ID), typ: typ}]
		return refused && checkPatternMatches(target.Type, typ)
	})
}

// runsLocked is which checks run on which type of the connection: those of its own plugin and the person's, and another
// plugin's where the type is lent to it and it is not left out. h.mu is held.
func (c *checkConnection) runsLocked(observed *checks.Connection) func(check, typ string) bool {
	left := make(map[[2]string]bool, len(c.unfollowed))
	for _, one := range c.unfollowed {
		left[[2]string{one.Check, one.Type}] = true
	}
	own, feed := c.key.pluginID, c.host.feed
	return func(check, typ string) bool {
		plugin := checkOwner(check)
		if plugin == own || plugin == userChecks {
			return true
		}
		return observed != nil && !left[[2]string{check, typ}] && feed.held(*observed, checkLoanKey{plugin: plugin, typ: typ}) != nil
	}
}
