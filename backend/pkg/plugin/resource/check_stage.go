package resource

import (
	"context"
	"errors"
	"hash/maphash"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// errCheckNotWhole says a member cannot be told, so that the population cannot.
var errCheckNotWhole = errors.New("a member cannot be told")

// A row is what was published of one member, by its native address. The receipt identifies the exact row in a session. A
// new receipt can leave the checks' inputs unchanged (a body-only update): the verdict then keeps its version.
type checkRow struct {
	receipt string
	subject checks.Subject
	// held is the member whose body the subject reads, retained while the row stands. It is zero for a row without one.
	held sourceMember
	// since is the publication that brought the object in. The engine judges it while that publication is under way.
	since uint64
}

// checkPass is what one read of the interest stages. It is published outside the read, so that no session is held over
// the engine.
type checkPass struct {
	// waiting says the source has not listed the type yet: nothing published changes.
	waiting bool
	// complete says that the type was told whole. Otherwise reason says why not.
	complete bool
	// part says that the source could list only part of the type, which rows holds.
	part    bool
	reason  CheckCoverageReason
	attempt string
	// watermark is where the next read starts, empty for one that reads the whole type.
	watermark sourceReadWatermark
	// whole says rows holds every member. Otherwise it holds the members that changed, and removed the ones that left.
	whole   bool
	rows    map[string]checkRow
	removed []string
}

// stage reads what changed since the last read of the interest, and the whole membership when that cannot be told. A
// member whose receipt is the one published keeps its subject, without projecting its facts again.
func (f *checkFollower) stage(ctx context.Context, snapshot *sourceReadSnapshot, since sourceReadWatermark) (checkPass, error) {
	var pass checkPass
	if err := checkReadFailure(snapshot); err != nil {
		return pass, err
	}
	switch snapshot.state {
	case sourceStateOpening, sourceStateSnapshotting:
		pass.waiting = true
		return pass, nil
	}
	coverage := snapshot.coverage()
	switch {
	case coverage.state == readCoveragePartial && snapshot.fresh.synchronized:
		pass.part, pass.reason = true, CheckCoverageIncomplete
	case coverage.state == readCoveragePartial:
		pass.reason = CheckCoverageIncomplete
		return pass, nil
	case coverage.state != readCoverageComplete || !snapshot.fresh.synchronized:
		pass.reason = CheckCoverageUnavailable
		return pass, nil
	}
	f.mu.Lock()
	held, heldPart := f.rows, f.part
	f.mu.Unlock()
	pass.rows = make(map[string]checkRow)
	var err error
	// What changed is read, except where the type went from a part to the whole or back: that is a new list.
	delta := held != nil && since.epoch != "" && heldPart == pass.part
	if delta {
		err = f.stageChanges(ctx, snapshot, since, coverage.attempt, held, &pass)
	}
	if !delta || errors.Is(err, errSourceReadResetRequired) {
		pass.whole, pass.removed = true, nil
		f.discard(pass)
		clear(pass.rows)
		err = snapshot.rangeMembers(ctx, func(member sourceReadMember) error {
			if member.member.header == nil && !member.stale {
				return nil
			}
			row, present, told := f.row(member, coverage.attempt, held)
			if !told {
				// Of a part, a member that cannot be told is one that the part does not name: an earlier list left it.
				if pass.part {
					return nil
				}
				return errCheckNotWhole
			}
			if present {
				pass.rows[member.member.header.key] = row
			}
			return nil
		})
	}
	switch {
	case errors.Is(err, errCheckNotWhole):
		pass.reason = CheckCoverageUnavailable
		return pass, nil
	case err != nil:
		return pass, err
	}
	pass.attempt, pass.watermark, pass.complete = coverage.attempt, snapshot.revision(), !pass.part
	return pass, nil
}

// checkReadFailure is why a snapshot cannot be read. A session that failed is not one whose reset is under way, though
// both ask for a new baseline.
func checkReadFailure(snapshot *sourceReadSnapshot) error {
	err := snapshot.err()
	if snapshot.state == sourceStateFailed && errors.Is(err, errSourceReadResetRequired) {
		return errCheckGaveUp
	}
	return err
}

func (f *checkFollower) stageChanges(ctx context.Context, snapshot *sourceReadSnapshot, since sourceReadWatermark, attempt string, held map[string]checkRow, pass *checkPass) error {
	var upserted []string
	err := snapshot.changed(since, func(change sourceReadChange) error {
		switch change.cause {
		case sourceReadUpsert:
			upserted = append(upserted, change.addressKey)
		case sourceReadRemoved, sourceReadRetired:
			pass.removed = append(pass.removed, change.addressKey)
		case sourceReadStaled:
			return pass.untold()
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, address := range upserted {
		if err = ctx.Err(); err != nil {
			return err
		}
		member, readErr := snapshot.getMember(address)
		if readErr != nil {
			return readErr
		}
		row, present, told := f.row(member, attempt, held)
		member.member.release()
		switch {
		case !told:
			return pass.untold()
		case present:
			pass.rows[address] = row
		default:
			pass.removed = append(pass.removed, address)
		}
	}
	return nil
}

// untold is what a member that changes cannot tell makes of a read of changes. A part no longer names it, so the part is
// read again whole; a whole list cannot be told.
func (p *checkPass) untold() error {
	if p.part {
		return errSourceReadResetRequired
	}
	return errCheckNotWhole
}

// row is the published form of a member. It answers the row, whether the member is there (one that was removed is not),
// and whether it can be told.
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
	var body func(context.Context) (resourcev2.Value, error)
	// While the schema of a newer catalog is read, no member is read by the one before it.
	if !f.rereading {
		body = f.schema.reader(m, f.admissions)
	}
	// A row stands as it is while the member does, and has a body where one can be read now.
	if known && before.receipt == h.memberRevision && (f.rereading || (before.subject.Body != nil) == (body != nil)) {
		return before, true, true
	}
	facts := checkFacts(derived.CheckFacts(observedOf(h.key, m, !f.spec.sensitive())), f.spec.history)
	made := madeAt(m.metadata)
	version := uint64(0)
	if known {
		if prior, ok := before.subject.Facts.(derived.CheckFacts); ok && sameCheckFacts(prior, facts) && before.subject.Created.Equal(made) {
			if body == nil && before.subject.Body == nil {
				before.receipt = h.memberRevision
				return before, true, true
			}
			// The body changed, or came or went, and the facts did not.
			version = before.subject.Version
		}
	}
	key, durable, err := checkKey(f.conn.key.pluginID, f.spec.environment, h)
	if err != nil {
		return row, false, false
	}
	if version == 0 {
		version = f.conn.host.versions.Add(1)
	}
	row.receipt = h.memberRevision
	row.subject = checks.Subject{
		Connection: f.connection.ID, Provider: f.connection.Provider, Type: f.typ, Key: key, Durable: durable,
		Reference: h.reference, Version: version, Facts: facts, Sensitive: f.spec.sensitive(), Body: body, BodyRevision: "",
		Created: made, Read: f.conn.host.clock.Now(),
	}
	if h.sourceRevision != nil {
		row.subject.Revision = *h.sourceRevision
	} else {
		row.subject.Revision = factsMark(facts, made)
	}
	// The same version taken in again was not read again. After a reset the rows are gone, and Read is then the reset's
	// time: a version that was read before a gap and never judged would count as new.
	if known && before.subject.Revision == row.subject.Revision {
		row.subject.Read = before.subject.Read
	}
	if body != nil {
		m.retain()
		row.held, row.subject.BodyRevision = m, h.memberRevision
	}
	return row, true, true
}

//nolint:gochecknoglobals // The seed of the marks of one process.
var factsSeed = maphash.MakeSeed()

// factsMark stands for the version of an object whose provider gives none: the same for the same facts, as
// [sameCheckFacts] compares them.
func factsMark(facts derived.CheckFacts, made time.Time) string {
	var h maphash.Hash
	h.SetSeed(factsSeed)
	var incarnation string
	if facts.Reference != nil && facts.Reference.Incarnation != nil {
		incarnation = *facts.Reference.Incarnation
	}
	facts.Facts.Hash(&h)
	for _, text := range []string{facts.Key, incarnation, facts.Name, strconv.FormatBool(facts.HasLabels), made.UTC().String()} {
		maphash.WriteComparable(&h, text)
	}
	for _, name := range slices.Sorted(maps.Keys(facts.Labels)) {
		maphash.WriteComparable(&h, [2]string{name, facts.Labels[name]})
	}
	return "facts:" + strconv.FormatUint(h.Sum64(), 36)
}

// madeAt is when an object was made, and zero where its source does not say.
func madeAt(metadata *resourcev2.ResourceMetadata) time.Time {
	if metadata == nil || metadata.CreatedAt == nil {
		return time.Time{}
	}
	return *metadata.CreatedAt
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

// publish gives the feed what a read staged: the whole population when nothing is published, and otherwise what changed
// of it. A source that does not tell the whole type leaves its findings stale.
func (f *checkFollower) publish(pass checkPass) {
	switch {
	case pass.waiting:
		f.discard(pass)
		f.setReason(CheckCoverageWaiting)
		return
	case !pass.complete && !pass.part:
		f.discard(pass)
		f.lost(pass.reason)
		return
	}
	// What was found under keys of another authority is withdrawn before this listing could read it as gone.
	rebound := f.rebound()
	if rebound && !f.conn.host.engine.WithdrawType(f.connection.ID, f.typ, f.stands) {
		f.discard(pass)
		return
	}
	f.keepAuthority(pass, rebound)
	// A whole list after a part is a new whole: what it does not name is gone, whether a row of the part held it or not.
	first := f.rows == nil || f.part && !pass.part
	newPart := pass.part && (f.rows == nil || !f.part)
	changed, replaced, gone := f.difference(pass)
	// A part that is read again whole without a member it named says so only by being told whole. What the source says
	// was removed is told as removed, under a part too.
	newPart = newPart || pass.part && pass.whole && len(gone) != 0
	// Asked before the publication, which judges the new versions: afterwards nothing says what had a badge.
	badged := f.badged(replaced)
	removed, dropped := f.record(pass, gone)
	switch {
	case newPart:
		f.writer.partial(subjectsOf(pass.rows))
	case first && !pass.part:
		f.writer.snapshot(subjectsOf(pass.rows))
	default:
		f.writer.remove(removed)
		f.writer.upsert(changed)
	}
	// Only now: the engine is done with what it was lent.
	for _, member := range dropped {
		member.release()
	}
	withheld := false
	f.say(func() {
		f.published++
		withheld, f.hidden = f.hidden, false
		f.bodiesStaged()
		f.attempt, f.reason = pass.attempt, pass.reason
	})
	switch {
	case f.conn.settled(f.typ) || badged || withheld:
		f.conn.host.findingsChanged(f.conn.key)
	case f.entered(pass.rows):
		// An object that the checks found nothing on is told of too: until now it was not judged.
		f.conn.host.notify(f.conn.key)
	}
}

func subjectsOf(rows map[string]checkRow) []checks.Subject {
	out := make([]checks.Subject, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.subject)
	}
	return out
}

// bodiesStaged takes it that the type has been staged with the schema that was adopted: its bodies are then covered,
// unless a newer one waits to be read. f.mu is held.
func (f *checkFollower) bodiesStaged() {
	if f.adopted && len(f.asks) == 0 {
		f.adopted, f.bodyReason = false, ""
	}
}

// rebound says the type was published under keys of another authority than the one the follower reads from.
func (f *checkFollower) rebound() bool {
	authority := f.interest.target.Authority
	h := f.conn.host
	h.mu.Lock()
	defer h.mu.Unlock()
	if !f.stands() {
		return false
	}
	before, held := f.conn.authorities[f.typ]
	return held && before != authority
}

// keepAuthority keeps the authority of the keys that hold it, once nothing found under another is left.
func (f *checkFollower) keepAuthority(pass checkPass, rebound bool) {
	h := f.conn.host
	h.mu.Lock()
	defer h.mu.Unlock()
	if !f.stands() {
		return
	}
	if rebound {
		delete(f.conn.authorities, f.typ)
	}
	for _, row := range pass.rows {
		if !row.subject.Durable {
			f.conn.authorities[f.typ] = f.interest.target.Authority
			break
		}
	}
}

// difference is what a pass changes of what is published: the subjects to publish, the rows that no longer stand, and
// the addresses that left.
func (f *checkFollower) difference(pass checkPass) ([]checks.Subject, []checkRow, []string) {
	var changed []checks.Subject
	var replaced []checkRow
	for address, row := range pass.rows {
		before, known := f.rows[address]
		if known && before.subject.Version == row.subject.Version && before.subject.BodyRevision == row.subject.BodyRevision {
			continue
		}
		// A badge is held on the facts version: a change of the body alone moves none.
		if known && before.subject.Version != row.subject.Version {
			replaced = append(replaced, before)
		}
		changed = append(changed, row.subject)
	}
	gone := pass.removed
	if pass.whole {
		for address := range f.rows {
			if _, there := pass.rows[address]; !there {
				gone = append(gone, address)
			}
		}
	}
	for _, address := range gone {
		if before, known := f.rows[address]; known {
			replaced = append(replaced, before)
		}
	}
	return changed, replaced, gone
}

// record makes the rows those of a pass, and answers the subject keys that no address holds any more and the members
// that no row holds any more. Only the follower's goroutine writes rows and keys: it reads them without mu, and a
// badge reads rows under it.
func (f *checkFollower) record(pass checkPass, gone []string) ([]string, []sourceMember) {
	var dropped []sourceMember
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rows == nil {
		f.rows, f.keys = make(map[string]checkRow, len(pass.rows)), make(map[string]int, len(pass.rows))
	}
	f.part = pass.part
	var released []string
	release := func(key string) {
		if f.keys[key]--; f.keys[key] == 0 {
			released = append(released, key)
		}
	}
	for _, address := range gone {
		if before, known := f.rows[address]; known {
			delete(f.rows, address)
			// A part that is read again whole leaves out also what it could not list, which is not removed.
			if !pass.part || !pass.whole {
				f.rememberLocked(address, before.subject.Reference.Incarnation)
			}
			release(before.subject.Key)
			dropped = append(dropped, before.held)
		}
	}
	for address, row := range pass.rows {
		before, known := f.rows[address]
		f.enterLocked(address, before, known, &row)
		if !known || before.subject.Key != row.subject.Key {
			if known {
				release(before.subject.Key)
			}
			f.keys[row.subject.Key]++
		}
		if known && before.held.ref != row.held.ref {
			dropped = append(dropped, before.held)
		}
		f.rows[address] = row
	}
	// A key that another address took is not gone.
	removed := released[:0]
	for _, key := range released {
		if f.keys[key] == 0 {
			delete(f.keys, key)
			removed = append(removed, key)
		}
	}
	return removed, dropped
}

// enterLocked marks a row that comes to an address with the publication that brought its object in. f.mu is held.
func (f *checkFollower) enterLocked(address string, before checkRow, known bool, row *checkRow) {
	if known && sameObject(before.subject.Reference.Incarnation, row.subject.Reference.Incarnation) {
		row.since = before.since
		return
	}
	// Another object under the name: the one that was held is gone.
	if known {
		f.rememberLocked(address, before.subject.Reference.Incarnation)
	}
	row.since = f.published + 1
}

// entered says whether the publication that just ended brought an object in. Only the follower's goroutine calls it,
// which alone writes rows.
func (f *checkFollower) entered(rows map[string]checkRow) bool {
	for address := range rows {
		if f.rows[address].since == f.published {
			return true
		}
	}
	return false
}

// settled takes the transitions that reached the sink while the type was being published, when its badge was hidden.
func (c *checkConnection) settled(typ string) bool {
	c.host.mu.Lock()
	defer c.host.mu.Unlock()
	_, pending := c.pending[typ]
	delete(c.pending, typ)
	return pending
}

// badged says one of the rows has a badge.
func (f *checkFollower) badged(rows []checkRow) bool {
	for i := range rows {
		s := &rows[i].subject
		if f.conn.host.engine.OpenBadge(f.connection.ID, s.Key, s.Reference, s.Version).Count > 0 {
			return true
		}
	}
	return false
}
