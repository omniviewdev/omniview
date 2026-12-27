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
//
// Which of them count for a type is worked out in one place ([checkConnection.count]): the loan of the type names them.
// The engine runs no other, and every reader of the coverage hears of no other, but the list of the checks that did not
// run. What a connection reads is said by the checks of its own plugin alone, since a lent check reads nothing more.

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

// CheckNotRun is a check of another plugin than the connection's that judges no object of a type: the type is not lent
// to it, or not all that it reads is. Only the Checks page lists them.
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

// Loan implements checks.Lender. A plugin reads nothing of a connection that is not its own but what a loan says, and
// only the checks that the loan names run on it.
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

// setLoans makes loans the ones of a connection, and returns the types of which what a plugin may read, or which of its
// checks run, is not what it was, ordered.
func (f *checkFeed) setLoans(connection checks.Connection, loans map[checkLoanKey]*checks.Loan) []checks.Relent {
	f.lending.mu.Lock()
	defer f.lending.mu.Unlock()
	lent := f.lending.of[connection]
	if lent == nil {
		return nil
	}
	var changed []checks.Relent
	for key, loan := range lent.loans {
		switch now := loans[key]; {
		case now == nil || now.Facts.ContentKey() != loan.Facts.ContentKey():
			changed = append(changed, checks.Relent{Type: key.typ, Plugin: key.plugin, Forget: true})
		case !slices.Equal(now.Checks, loan.Checks):
			changed = append(changed, checks.Relent{Type: key.typ, Plugin: key.plugin, Forget: false})
		}
	}
	for key := range loans {
		if lent.loans[key] == nil {
			changed = append(changed, checks.Relent{Type: key.typ, Plugin: key.plugin, Forget: false})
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

// runsSomewhere says whether a check of another plugin runs on any type of a connection.
func (f *checkFeed) runsSomewhere(connection checks.Connection, check string) bool {
	f.lending.mu.RLock()
	defer f.lending.mu.RUnlock()
	lent := f.lending.of[connection]
	if lent == nil {
		return false
	}
	for key, loan := range lent.loans {
		if key.plugin == checkOwner(check) && loan.Runs(check) {
			return true
		}
	}
	return false
}

// lendingOf is what the manifests give the checks of plugin of the connections of owner: nothing where nothing lends.
func (h *CheckHost) lendingOf(plugin, owner string) PluginLending {
	if h.lending == nil {
		var none PluginLending
		return none
	}
	return h.lending(plugin, owner)
}

// lend works out what the checks of other plugins read of a connection, and which of them run, by its catalog, by the
// manifests and by what the connection's own checks read now, and takes back what they may read or run no more before it
// returns. The manifests are asked again only once the catalog or what is lent changed (LendingChanged). Only the
// connection's goroutine calls it.
func (c *checkConnection) lend(asked context.Context, connection checks.Connection, catalog *resourcev2.Catalog) {
	h := c.host
	h.mu.Lock()
	seq, done := c.lendingSeq, c.lentBy == catalog && c.lentSeq == c.lendingSeq
	h.mu.Unlock()
	covered, lendersChanged := false, false
	if !done {
		lenders, lent, refused := c.judgeLoans(catalog)
		h.mu.Lock()
		if !c.stands(asked) {
			h.mu.Unlock()
			return
		}
		lendersChanged = !slices.Equal(c.lenders, lenders)
		covered = lendersChanged || !maps.Equal(c.refused, refused)
		c.lenders, c.refused, c.lent, c.lentBy, c.lentSeq = lenders, refused, lent, catalog, seq
		h.mu.Unlock()
	}

	loans, notRun := c.count(connection)
	if changed := h.feed.setLoans(connection, loans); len(changed) != 0 {
		h.engine.Relend(connection.ID, changed)
		covered = true
	}
	h.mu.Lock()
	covered = covered || !slices.Equal(c.unrun, notRun)
	c.unrun = notRun
	reread := h.changed
	h.mu.Unlock()
	// Which checks run on the connection is another thing now: the engine reads the settings again.
	if lendersChanged && reread != nil {
		reread(connection.ID)
	}
	if covered {
		h.announceCoverage(c.key)
	}
}

// count is the one place that says which checks of other plugins run on each type that is lent to theirs: those that read
// nothing but what is lent and what the connection's own checks read of the type already. A lent check so opens no source
// and causes no read of a schema or a body. It returns the loans, which name them, and the others, ordered by type and
// check.
func (c *checkConnection) count(connection checks.Connection) (map[checkLoanKey]*checks.Loan, []CheckNotRun) {
	h := c.host
	own, _ := h.targets(c.key, &connection)
	loans := make(map[checkLoanKey]*checks.Loan, len(c.lent))
	targets := make(map[string][]checks.Target)
	var notRun []CheckNotRun
	for key, lent := range c.lent {
		theirs, known := targets[key.plugin]
		if !known {
			theirs = h.engine.Targets(key.plugin)
			targets[key.plugin] = theirs
		}
		read, body := checkTargetsMatch(own, key.typ)
		loan := *lent
		// The engine lists the checks by id, which keeps these ordered.
		for i := range theirs {
			if theirs[i].Provider != connection.Provider || !checkPatternMatches(theirs[i].Type, key.typ) {
				continue
			}
			id := theirs[i].Check.ID
			reason := access.LendingReason(h.engine.Unlent(id, lent.Facts))
			if reason == "" && (!read || theirs[i].Body && !body) {
				reason = checkNotFollowed
			}
			if reason == "" {
				loan.Checks = append(loan.Checks, id)
				continue
			}
			notRun = append(notRun, CheckNotRun{Check: id, Plugin: key.plugin, Type: key.typ, Reason: reason})
		}
		loans[key] = &loan
	}
	slices.SortFunc(notRun, compareNotRun)
	return loans, notRun
}

func compareNotRun(a, b CheckNotRun) int {
	return cmp.Or(strings.Compare(a.Type, b.Type), strings.Compare(a.Check, b.Check))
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
	return &checks.Loan{Facts: facts, Checks: nil, Subject: func(subject checks.Subject) checks.Subject { return h.lentSubject(c, typ, subject) }}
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

// restrict holds what a connection reads to what the checks of its own plugin read: another plugin's check opens no
// source, and asks for no schema and no body. A type that only other plugins' checks target says why none looks at it,
// unless the checks of its own are turned off for it, which is what is said of it then.
func (c *checkConnection) restrict(connection checks.Connection, want map[string]checkWant) {
	own, off := c.host.targets(c.key, &connection)
	others := c.host.lentTargets(c.key, &connection)
	if len(others) == 0 {
		return
	}
	for typ, w := range want {
		lent, unlent := c.borrowedBy(others, typ)
		// What nothing of another plugin wants stands as it did.
		if !lent && !unlent {
			continue
		}
		owned, body := checkTargetsMatch(own, typ)
		switch {
		case owned && w.spec.sensitive() && !slices.ContainsFunc(own, func(target checks.Target) bool { return target.Type == typ }):
			// A sensitive type is read for a check that names it, and another plugin's names it for nothing.
			w.reason = CheckCoverageUnsupported
		case owned:
		case w.spec.target.Type == "":
			// A type that another plugin names and the connection does not have is absent, which is said apart.
			continue
		case slices.ContainsFunc(off, func(target checks.Target) bool { return checkPatternMatches(target.Type, typ) }),
			!lent && !c.askedBy(others, typ):
			// Its own checks are turned off, or nobody asked for it: it stands as with no check of another plugin.
			delete(want, typ)
			continue
		case lent:
			w.reason = CheckCoverageNotFollowed
		default:
			w.reason = CheckCoverageNotLent
		}
		w.body = body
		want[typ] = w
	}
}

// borrowedBy says whether a check of another plugin targets a type that is lent to its plugin, and whether one targets it
// that it is not lent to.
func (c *checkConnection) borrowedBy(others []checks.Target, typ string) (bool, bool) {
	lent, unlent := false, false
	for i := range others {
		switch {
		case !checkPatternMatches(others[i].Type, typ):
		case c.lent[checkLoanKey{plugin: checkOwner(others[i].Check.ID), typ: typ}] != nil:
			lent = true
		default:
			unlent = true
		}
	}
	return lent, unlent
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

// notRunLocked lists the checks of other plugins that are on and do not run on a type, ordered by type and check.
// h.mu is held.
func (c *checkConnection) notRunLocked(on []checks.Target) []CheckNotRun {
	var out []CheckNotRun
	for _, one := range c.unrun {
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
	slices.SortFunc(out, compareNotRun)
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

// runsLocked is which checks count for which type of the connection: those of its own plugin and the person's, and
// those of another plugin that the loan of the type names. h.mu is held.
func (c *checkConnection) runsLocked(observed *checks.Connection) func(check, typ string) bool {
	own, feed := c.key.pluginID, c.host.feed
	return func(check, typ string) bool {
		plugin := checkOwner(check)
		if plugin == own || plugin == userChecks {
			return true
		}
		if observed == nil {
			return false
		}
		loan := feed.held(*observed, checkLoanKey{plugin: plugin, typ: typ})
		return loan != nil && loan.Runs(check)
	}
}
