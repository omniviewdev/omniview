package resource

import (
	"context"
	"maps"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A row is what was published of one member, by its native address. The receipt identifies the exact row in a session. A
// new receipt can leave the checks' inputs unchanged (a body-only update): the verdict then keeps its version.
type checkRow struct {
	receipt string
	subject checks.Subject
}

// checkPass is what one read of the interest stages. It is published outside the read, so that no session is held over
// the engine.
type checkPass struct {
	// waiting says the source has not listed the type yet: nothing changes.
	waiting bool
	// complete says rows is the whole population of the type.
	complete bool
	attempt  string
	rows     map[string]checkRow
}

// stage reads the whole membership of the interest. A member whose receipt is the one published keeps its subject,
// without projecting its facts again.
func (f *checkFollower) stage(ctx context.Context, snapshot *sourceReadSnapshot) (checkPass, error) {
	var pass checkPass
	if err := snapshot.err(); err != nil {
		return pass, err
	}
	switch snapshot.state {
	case sourceStateOpening, sourceStateSnapshotting:
		pass.waiting = true
		return pass, nil
	}
	coverage := snapshot.coverage()
	if coverage.state != readCoverageComplete || !snapshot.fresh.synchronized {
		return pass, nil
	}
	keys, size, err := snapshot.rangeKeys()
	if err != nil {
		return pass, err
	}
	defer snapshot.interest.reads().scratch.release(size)
	f.mu.Lock()
	held := f.rows
	f.mu.Unlock()
	rows := make(map[string]checkRow, len(keys))
	for _, key := range keys {
		if ctx.Err() != nil {
			return pass, ctx.Err()
		}
		member, readErr := snapshot.getMember(key)
		if readErr != nil {
			return pass, readErr
		}
		row, present, whole := f.row(member, coverage.attempt, held)
		member.member.release()
		if !whole {
			return pass, nil
		}
		if present {
			rows[key] = row
		}
	}
	pass.complete, pass.attempt, pass.rows = true, coverage.attempt, rows
	return pass, nil
}

// row is the published form of a member. It answers the row, whether the member is there (one that was removed is not),
// and whether it can be told: when it cannot, the population is not whole.
func (f *checkFollower) row(read sourceReadMember, attempt string, held map[string]checkRow) (checkRow, bool, bool) {
	var row checkRow
	m := read.member
	h := m.header
	if h == nil && !read.stale {
		return row, false, true
	}
	if read.stale || m.admission == nil || m.admission.generation != attempt || h.memberRevision == "" ||
		h.reference.Address.Provider != f.connection.Provider || h.reference.Address.Type != f.typ {
		return row, false, false
	}
	before, known := held[h.key]
	if known && before.receipt == h.memberRevision {
		return before, true, true
	}
	facts := checkFacts(derived.CheckFacts(observedOf(h.key, m)), f.history)
	if known {
		if prior, ok := before.subject.Facts.(derived.CheckFacts); ok && sameCheckFacts(prior, facts) {
			before.receipt = h.memberRevision
			return before, true, true
		}
	}
	key, durable, err := checkKey(f.conn.key.pluginID, f.identities, h)
	if err != nil {
		return row, false, false
	}
	return checkRow{receipt: h.memberRevision, subject: checks.Subject{
		Connection: f.connection.ID, Provider: f.connection.Provider, Type: f.typ, Key: key, Durable: durable,
		Reference: h.reference, Version: f.conn.host.versions.Add(1), Facts: facts, Sensitive: f.sensitive, Body: nil, BodyRevision: "",
	}}, true, true
}

// checkFacts reads a label whose value its type withholds as withheld, so that no check can match or quote it.
func checkFacts(facts derived.CheckFacts, history *resourcev2.HistoryPolicy) derived.CheckFacts {
	var labels map[string]string
	for key, value := range facts.Labels {
		if history.LabelDisposition(key, value) == resourcev2.LabelRecord {
			continue
		}
		if labels == nil {
			labels = maps.Clone(facts.Labels)
		}
		labels[key] = resourcecatalog.Withheld
	}
	if labels != nil {
		facts.Labels = labels
	}
	return facts
}

// The native address includes authority, unlike the durable finding key. It is
// also the only identity the session reports when it removes a member.
func checkKey(plugin string, environment []resourcev2.EnvironmentIdentity, h *sourceMemberHeader) (string, bool, error) {
	a := h.reference.Address
	key, durable, err := check.DurableSubjectKey(plugin, environment, resourcev2.DurableAddress{
		Provider: a.Provider, Type: a.Type, Scope: a.Scope, ID: a.ID,
	})
	if !durable && err == nil {
		key = h.key
	}
	return key, durable, err
}

// memberFacts reuses the retained set when a provider repeats the same facts.
// Compare the host fields too: a display name, label or incarnation can change
// without replacing that set. The canonical address includes all dimensions.
func sameCheckFacts(before, after derived.CheckFacts) bool {
	return before.Key == after.Key && sameIncarnation(before.Reference.Incarnation, after.Reference.Incarnation) &&
		before.Facts == after.Facts && before.Name == after.Name && before.HasLabels == after.HasLabels && maps.Equal(before.Labels, after.Labels)
}

// publish gives the feed what a read staged: the whole population when the feed holds none, and otherwise what changed
// of it. A source that does not tell the whole type leaves its findings stale.
func (f *checkFollower) publish(pass checkPass) {
	if pass.waiting {
		return
	}
	if !pass.complete {
		f.lost()
		f.setReason(CheckCoverageIncomplete)
		return
	}
	h := f.conn.host
	f.mu.Lock()
	held, population := f.rows, f.population
	f.mu.Unlock()
	whole := population == nil || h.feed.population(f.connection, f.typ, false) != population
	var changed []checks.Subject
	var removed []string
	if whole {
		changed = make([]checks.Subject, 0, len(pass.rows))
		for _, row := range pass.rows {
			changed = append(changed, row.subject)
		}
		h.feed.snapshot(f.connection, f.typ, changed)
	} else {
		keys := make(map[string]bool, len(pass.rows))
		for address, row := range pass.rows {
			keys[row.subject.Key] = true
			if before, ok := held[address]; !ok || before.subject.Version != row.subject.Version {
				changed = append(changed, row.subject)
			}
		}
		for _, row := range held {
			if !keys[row.subject.Key] {
				removed = append(removed, row.subject.Key)
			}
		}
		h.feed.remove(f.connection, f.typ, removed)
		h.feed.upsert(f.connection, f.typ, changed)
	}
	f.mu.Lock()
	f.rows, f.attempt, f.reason = pass.rows, pass.attempt, ""
	f.population = h.feed.population(f.connection, f.typ, false)
	f.mu.Unlock()
	if f.conn.settled(f.typ) || f.hadBadge(held, changed, removed) {
		h.findingsChanged(f.conn.key)
	}
}

// settled takes the transitions that reached the sink while the type was being published, when its badge was hidden.
func (c *checkConnection) settled(typ string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, pending := c.pending[typ]
	delete(c.pending, typ)
	return pending
}

// hadBadge says a member that changed or left had a badge, which is not its badge any more.
func (f *checkFollower) hadBadge(held map[string]checkRow, changed []checks.Subject, removed []string) bool {
	if len(changed) == 0 && len(removed) == 0 {
		return false
	}
	touched := make(map[string]bool, len(changed)+len(removed))
	for i := range changed {
		touched[changed[i].Key] = true
	}
	for _, key := range removed {
		touched[key] = true
	}
	for _, row := range held {
		if touched[row.subject.Key] &&
			f.conn.host.engine.OpenBadge(f.connection.ID, row.subject.Key, row.subject.Reference, row.subject.Version).Count > 0 {
			return true
		}
	}
	return false
}
