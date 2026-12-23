package resource

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	// maxGraphAnswerBytes is the most that one answer, or one delta, of the hub weighs as JSON when it is told to a window. The delivery tells a window a batch of at most viewdata.BatchBytes,
	// and an event that is larger than that could never be told: an answer over this is read again with a smaller page where the read has one, and is no answer where it has not.
	maxGraphAnswerBytes = viewdata.BatchBytes / 2
	// maxGraphShrinks bounds how many times an answer is read again with a smaller page to come under maxGraphAnswerBytes.
	maxGraphShrinks = 8
	// graphInternalCode is the code of a failure that neither the hub nor the plugin gave a code for.
	graphInternalCode = "INTERNAL"
	// graphLimitCode is the code of an answer that is larger than a window is told.
	graphLimitCode = "RESOURCE_LIMIT"
)

// graphWatch is the watch of the hub that an upstream holds: its token, where it goes on, the connections beyond its read's own that it names for the links of what it read, and what stops
// the routing of its nudges to the upstream.
type graphWatch struct {
	token, cursor string
	extra         []graphquery.WatchConnection
	untap         func()
	// standby is set for the watch of a connection that stands for the watch of a resource the history does not hold. It tells of no resource: a nudge of it says to ask for the resource again.
	standby bool
	// end is why the hub let go of the watch, once it has said so: it may say it before the watch is the upstream's. The upstream's lock guards it.
	end *graphquery.EndCause
}

// follows says that the watch follows what the read asks for.
func (w graphWatch) follows() bool { return w.token != "" && !w.standby }

func noWatch() graphWatch {
	return graphWatch{token: "", cursor: "", extra: nil, untap: nil, standby: false, end: nil}
}

// noObservation is what the hub has said of nothing yet.
func noObservation() viewdata.GraphObservation {
	var observation viewdata.GraphObservation
	return observation
}

// graphMarks are what the hub says of how far to trust what an upstream has told: for an answer, the answer's; for a feed, the first page's and every delta's since, which add to it. A
// connection skipped, or a population not observed, in the page or in a delta since is so in what the reader holds; so is a bound that cut either.
type graphMarks struct {
	coverage   graphquery.Coverage
	truncation graphquery.Truncation
	settled    graphquery.Instant
}

// noMarks is the marks of what has not been read: no cut, no gap, no instant.
func noMarks() graphMarks {
	var marks graphMarks
	return marks
}

// merged is the marks of what is told when o is told after m: the cuts and the gaps of both, and the later instant.
func (m graphMarks) merged(o graphMarks) graphMarks {
	merged := m
	merged.coverage.Partial = m.coverage.Partial || o.coverage.Partial
	merged.coverage.BeforeHistoryStart = m.coverage.BeforeHistoryStart || o.coverage.BeforeHistoryStart
	merged.coverage.UnobservedTotal = max(m.coverage.UnobservedTotal, o.coverage.UnobservedTotal)
	merged.coverage.Skipped = slices.Clone(m.coverage.Skipped)
	for _, skipped := range o.coverage.Skipped {
		if !slices.Contains(merged.coverage.Skipped, skipped) {
			merged.coverage.Skipped = append(merged.coverage.Skipped, skipped)
		}
	}
	merged.truncation.Truncated = m.truncation.Truncated || o.truncation.Truncated
	merged.truncation.Causes = slices.Clone(m.truncation.Causes)
	for _, cause := range o.truncation.Causes {
		if !slices.Contains(merged.truncation.Causes, cause) {
			merged.truncation.Causes = append(merged.truncation.Causes, cause)
		}
	}
	if o.settled != "" {
		merged.settled = o.settled
	}
	return merged
}

// graphAdmission is immutable. Events from different views of the same picture share one decision at hand-off, even on a page retry.
type graphAdmission struct {
	up     *graphUpstream
	roots  []graphquery.Target
	far    graphDisclosures
	notice *graphStateNotice
	badges []graphBadgeGrant
}

// A state nudge names no connection. Pin the connections whose change the arm saw to the proposed count, and keep the last answer until hand-off confirms it.
type graphStateNotice struct {
	keys     []access.Key
	all      bool
	heard    uint64
	previous json.RawMessage
	identity [sha256.Size]byte
}

// graphPicture is what an upstream knows of its read, which every view tells its reader from: the answer, and for a feed the deltas since its first page; and the state. A view keeps
// what it has told of it, and tells what is new, so that it holds no queue of its own to fill, and a reader that joins late is told what the others are.
type graphPicture struct {
	admission *graphAdmission
	// answer is the canonical JSON of the last answer as a window is told it: for a feed, its first page. It is nil until the hub has answered, and again when the hub refuses the reader.
	answer json.RawMessage
	// identity is the digest of the answer as it is compared with the next (see graphAnswer.identity).
	identity [sha256.Size]byte
	// answerVersion counts the answers: it moves when the answer differs from the one before.
	answerVersion uint64
	// epoch counts the first pages of a feed, the answers that the hub withdrew, and those that stand while the walk beside them moved. A view that has told another epoch is built again, as
	// a new generation.
	epoch uint64
	// deltas are the deltas of a feed since its first page, in order, as a window is told them. They are only added to within an epoch, so a view reads the ones it has not told from a copy
	// of the slice.
	deltas []json.RawMessage
	state  viewdata.DataState
	// stateVersion counts the states: it moves when the state differs from the one before, the time it was confirmed apart.
	stateVersion uint64
	// walk is what the walk beside the answer said of the live index when the readers were last told, for a changes answer that crosses the weak links.
	walk *walkSignal
	// signalled is the epoch that began because that walk moved while the answer did not, and zero before one has.
	signalled uint64
}

// graphEncoded is an answer as it is told: its JSON, and the digest of what it is compared by.
type graphEncoded struct {
	answer   graphAnswer
	raw      json.RawMessage
	identity [sha256.Size]byte
}

// graphUpstream is what the views of one window share for one key: the read, its watch, and the picture of its answer. It reads the hub as the window does, with the principal that the
// window's own calls have, in the window's own places and slots and its own share of the hub's watches, and tells the answer to the views of that window and no other: what the hub
// computes (the reach, the links that join resources, the stubs, the detail) is the caller's, so an upstream is never one that two windows share.
type graphUpstream struct {
	arm   *GraphViewArm
	owner string
	// document is the document of the window whose views read this, empty when it named none: its watch is of that load, so that the hub can tell a window's old load from the one that is open.
	document string
	key      viewdata.Key
	// binding is the binding the views read, read the request of it as the hub defines it, feed whether it is told as a feed, fixed whether it names the instant it reads as of, and detail how
	// much the window is told: the key says it.
	binding viewdata.GraphBinding
	verb    graphVerb
	read    graphRead
	targets []graphquery.Target
	feed    bool
	fixed   bool
	detail  graphquery.Detail
	// ctx is the window's own: the context of the call that opened the first view, which carries the principal and the transport's stamp of the window and ends with the upstream. Every read
	// of the hub is admitted from it as a call of the window is: the realm gives it the principal of the window as it is now.
	ctx    context.Context
	cancel context.CancelFunc

	mu     sync.Mutex
	views  map[string]*graphView
	closed bool
	// reading says that a read is in flight (a goroutine is running the loop), and owed that one more is due when it ends: however many nudges come meanwhile, it is one.
	reading, owed bool
	// needFirst says that a feed is to be read again from its first page.
	needFirst bool
	// resetOwed says that the hub told the feed to read again (a delta that says reset): the first page that is read for it is told as a view built again, though it says what the readers hold, since a
	// reset says that what they follow may be stale in ways the first page does not hold, and a reader that is not told would never read again.
	resetOwed bool
	// asked says that a reader asked for the read that is due, which compares the stubs too.
	asked bool
	// redeliver says that the next answer is told though it equals the last: a read failed since. A reader that saw the state leave ready has no other way to know that what it holds is current again. While nothing of
	// the kind happened (a refresh in steady state included) an equal answer is told to nobody.
	redeliver bool
	// An all-connections info carries the count of state changes told to this window, not the number of nudges issued before the last permission check.
	heard       uint64
	stateNudged bool
	states      map[access.Key]graphquery.StateDigest
	// unwatched says that no watch is to be taken until a reader asks again: the hub refused it, or let go of it to make room for another of the window's. The read is made all the same, and
	// says that it is not followed.
	unwatched bool
	// current is the read that is made: the binding's own, or the one with the smaller page that an answer too large for a window was cut to, until a reader asks again.
	current graphRead
	// refreshedAt is when a reader last asked for a read.
	refreshedAt time.Time
	watch       graphWatch
	// shed is the connections that the links of the answer reach, as text, when the hub refused a watch that names them: the watch stays as it was, and is not asked for again with them.
	shed string
	// answered says that the readers hold an answer, unavailable that the hub said the history cannot be served, readAt when the arm read the answer, first what the hub said of the first page
	// or the answer, since what it said in the deltas after it, and code the code of the error of the last read.
	answered, unavailable bool
	readAt                time.Time
	first, since          graphMarks
	code                  string
	reason                graphquery.ReadReason
	deltaBytes            int
	pic                   graphPicture
}

func newGraphUpstream(
	reader context.Context, arm *GraphViewArm, owner string, key viewdata.Key, b viewdata.GraphBinding, verb graphVerb, read graphRead, detail graphquery.Detail,
) *graphUpstream {
	ctx, cancel := context.WithCancel(context.WithoutCancel(reader))
	u := &graphUpstream{
		arm: arm, owner: owner, key: key, binding: b, verb: verb, read: read, targets: read.targets(), feed: read.feed(), fixed: read.fixed(), detail: detail, ctx: ctx, cancel: cancel,
		mu: sync.Mutex{}, views: make(map[string]*graphView), closed: false, reading: false, owed: false, needFirst: false, resetOwed: false, asked: false, redeliver: false, heard: 0, stateNudged: false, states: nil, unwatched: false, current: read,
		refreshedAt: time.Time{}, watch: noWatch(), shed: "", answered: false, unavailable: false, readAt: time.Time{}, first: noMarks(), since: noMarks(), code: "", reason: "",
		deltaBytes: 0, pic: emptyPicture(),
	}
	u.pic.admission = &graphAdmission{up: u, roots: nil, far: nil, notice: nil, badges: nil}
	u.pic.state = viewdata.StateOfGraph(key, u.observationLocked())
	if verb.operation == graphquery.OperationNeighbourhood {
		// Keep only the digest suffix for correlation. The key prefix identifies the audience.
		const suffix = 12
		text := u.pic.state.Source.Key
		u.ctx = context.WithValue(u.ctx, graphReadKey{}, text[len(text)-suffix:])
	}
	u.pic.stateVersion = 1
	return u
}

// emptyPicture is the picture of an upstream that has read nothing.
func emptyPicture() graphPicture {
	var picture graphPicture
	return picture
}

// attach adds a reader. The arm's lock is held.
func (u *graphUpstream) attach(v *graphView) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.views[v.id] = v
}

// detach takes a reader out, and says that the upstream has none left. The arm's lock is held.
func (u *graphUpstream) detach(v *graphView) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	delete(u.views, v.id)
	return len(u.views) == 0
}

// anyView is one of the readers, and nil when there is none: they are all the window's, which reads through one principal.
func (u *graphUpstream) anyView() *graphView {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, v := range u.views {
		return v
	}
	return nil
}

// AdmitDelivery checks the roots and every connection the queued picture disclosed, not those of a newer watch or answer.
func (g *graphAdmission) AdmitDelivery(owner string) bool {
	v := g.up.anyView()
	if owner != g.up.owner || v == nil {
		return false
	}
	if !g.admits(v) {
		g.up.refuseViews()
		return false
	}
	if len(g.badges) != 0 && !g.badgesCurrent() {
		return false
	}
	return g.notice == nil || g.admitNotice(v)
}

// An all-connections view remains readable if one connection drops out. Withhold only its pending signal, including on a page retry.
func (g *graphAdmission) admitNotice(v *graphView) bool {
	u, notice := g.up, g.notice
	// Any visible change warrants one signal. An unattributed event requires every possible source to remain readable.
	allowed := notice.all
	for _, key := range notice.keys {
		if permitted := u.arm.permitsConnection(v.ctx, v.opener, u.verb.operation, key); permitted != notice.all {
			allowed = permitted
			break
		}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.pic.admission != g {
		// Another view or an earlier offer already settled this notice. A retry still needs permission.
		return allowed && notice.heard <= u.heard
	}
	u.pic.admission = &graphAdmission{up: u, roots: nil, far: nil, notice: nil, badges: nil}
	if allowed {
		u.heard = notice.heard
	} else {
		// No reader was told this answer. Restore the previous version even for a worker that has yet to offer its event.
		u.pic.answer, u.pic.identity = notice.previous, notice.identity
		u.pic.answerVersion--
		for _, view := range u.views {
			view.mu.Lock()
			if view.admission == g && view.seenAnswer > u.pic.answerVersion {
				view.seenAnswer = u.pic.answerVersion
				view.sequence--
				if view.sequence == 0 {
					// This view joined while the notice was pending. It still needs the initial answer.
					view.seenAnswer = 0
					view.signal()
				}
			}
			view.mu.Unlock()
		}
	}
	u.startLocked()
	return allowed
}

// refuseViews says that the host refused the window at hand-off: each of its readers is retired by its worker.
func (u *graphUpstream) refuseViews() {
	u.mu.Lock()
	views := u.viewListLocked()
	u.mu.Unlock()
	for _, v := range views {
		v.refuse()
	}
}

// start begins to tell the upstream's readers: the first read is due.
func (u *graphUpstream) start() { u.wake() }

// nudged is what the hub tells the upstream: that what the read depends on changed, which carries no data and says no more. The read is made again. A watch that the hub let go of is not
// taken again unless the reader asks: it was let go of to make room for another of the window's (and a window whose watches are all in use has no room to give), or its window was retired.
// What the host's own record says of a connection (record) is in the answer of an info that names the connection, and in no other read: it wakes an info and a coverage, and no other read. The
// answer of an info that names no connection holds neither what a connection records nor its record, and moves with the count of what the hub told of them (heard), so that its reader is told
// that either changed.
func (u *graphUpstream) nudged(n graphquery.Nudge) {
	if n.Ended != "" {
		u.mu.Lock()
		var untap func()
		if n.Token == u.watch.token {
			untap = u.watch.untap
			u.watch = noWatch()
			u.lostLocked(n.Ended)
		}
		u.mu.Unlock()
		if untap != nil {
			untap()
		}
		u.wake()
		return
	}
	if (n.Recording || n.Record) && u.countsState() {
		u.mu.Lock()
		u.stateNudged = true
		u.mu.Unlock()
	}
	if n.Data || n.Recording || (n.Record && u.followsRecord()) {
		u.wake()
	}
}

// endUnheard is the end of a watch whose notice nobody heard: why the hub let go of it is not known, so another is asked for.
const endUnheard graphquery.EndCause = "unheard"

// lostLocked is what the end of a watch of the read asks of the upstream: a feed is read again from its first page, and no other watch is taken unless it ended because its resource was replaced
// or nobody heard why.
func (u *graphUpstream) lostLocked(cause graphquery.EndCause) {
	u.needFirst = u.needFirst || u.feed
	u.unwatched = u.unwatched || cause != graphquery.EndReplaced && cause != endUnheard
}

// countsState says that the read is an info that names no connection, which holds neither what a connection records nor its record: what the hub tells of them is counted (heard).
func (u *graphUpstream) countsState() bool {
	_, info := u.read.(infoRead)
	return info && u.targets[0].Route.Connection == ""
}

// followsRecord says that the answer of the read depends on what the host's record says of the connection: an info says it, in its recording, and a coverage is read with it.
func (u *graphUpstream) followsRecord() bool {
	switch u.read.(type) {
	case infoRead, coverageRead:
		return true
	default:
		return false
	}
}

// stamped compares the window's own projection of the host's local samples. A nudge is only a reason to look: the registry checked access before it queued it.
func (u *graphUpstream) stamped(answer graphAnswer) graphAnswer {
	info, ok := answer.value.(GraphQueryInfo)
	if !ok || !u.countsState() {
		return answer
	}
	v := u.anyView()
	ingest := u.arm.queries.ingest
	if v == nil || ingest == nil || ingest.watchFeed() == nil {
		return answer
	}
	u.mu.Lock()
	nudged := u.stateNudged
	u.stateNudged = false
	info.Heard = u.heard
	previous, identity := u.pic.answer, u.pic.identity
	u.mu.Unlock()
	if u.states == nil || nudged {
		keys, all := u.stateChanges(v)
		if nudged && len(keys) != 0 && previous != nil {
			info.Heard++
			answer.notice = &graphStateNotice{keys: keys, all: all, heard: info.Heard, previous: previous, identity: identity}
		}
	}
	answer.value = info
	return answer
}

// The upstream's read loop alone advances this baseline. Remember a withheld name with a zero digest, so gaining permission establishes a baseline instead of revealing an earlier change.
func (u *graphUpstream) stateChanges(v *graphView) ([]access.Key, bool) {
	permits := func(key access.Key) bool { return u.arm.permitsConnection(v.ctx, v.opener, u.verb.operation, key) }
	sample := u.arm.queries.ingest.watchSnapshot(graphquery.StateInterest{All: true, Connections: nil}, nil)
	now := make(map[access.Key]graphquery.StateDigest, len(sample))
	var changed []access.Key
	var withheld graphquery.StateDigest
	complete := true
	for key, project := range sample {
		if !permits(key) {
			complete = false
			now[key] = withheld
			continue
		}
		state := project(true, permits)
		now[key] = state
		if last, known := u.states[key]; known && last == withheld {
			complete = false
		} else if u.states != nil && state != last {
			changed = append(changed, key)
		}
	}
	for key, last := range u.states {
		if sample[key] != nil {
			continue
		}
		if last == withheld || !permits(key) {
			complete = false
		} else {
			changed = append(changed, key)
		}
	}
	// A discrete event such as the first write need not move a digest. For those the whole set must be readable, now and at hand-off.
	unattributed := u.states != nil && complete && len(changed) == 0
	if unattributed {
		changed = slices.Collect(maps.Keys(now))
	}
	u.states = now
	return changed, unattributed
}

// wake makes one more read due, and starts the loop that makes it when none runs. Nothing runs while no read is due: no goroutine and no timer.
func (u *graphUpstream) wake() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed {
		return
	}
	u.owed = true
	u.startLocked()
}

// startLocked starts the loop when a read is due and none runs.
func (u *graphUpstream) startLocked() {
	if u.closed || !u.owed || u.reading || u.pic.admission.notice != nil {
		return
	}
	u.reading = true
	go u.loop()
}

// loop makes the reads that are due, one at a time, and ends when none is.
func (u *graphUpstream) loop() {
	for {
		u.mu.Lock()
		// One proposed count can be in flight. Its hand-off resumes any read owed in the meantime.
		if u.closed || !u.owed || u.pic.admission.notice != nil {
			u.reading = false
			u.mu.Unlock()
			return
		}
		u.owed = false
		u.mu.Unlock()
		u.step()
	}
}

// refresh makes a read due for a reader that asks for one. A read that began within graphRefreshInterval serves the reader, unless the upstream failed: its reader asks to retry. A reader
// that asks again is given the page the binding asks for, and the watch that the hub did not give.
func (u *graphUpstream) refresh() {
	u.mu.Lock()
	defer u.mu.Unlock()
	now := u.arm.now()
	if u.closed || (u.code == "" && !u.refreshedAt.IsZero() && now.Sub(u.refreshedAt) < graphRefreshInterval) {
		return
	}
	u.refreshedAt = now
	u.unwatched = false
	u.current = u.read
	u.needFirst = u.needFirst || u.feed
	u.asked, u.owed = true, true
	u.startLocked()
}

// step makes one read: the first page or the answer, or the deltas that came.
func (u *graphUpstream) step() {
	u.ensureWatch()
	if !u.feed {
		u.readAnswer(false)
		return
	}
	u.mu.Lock()
	first, followed := u.pic.answer == nil || u.needFirst, u.watch.follows()
	u.mu.Unlock()
	switch {
	case first:
		u.readAnswer(true)
	case followed:
		u.readDeltas()
	}
}

// readAnswer reads the answer, or the first page of a feed, and tells the readers what is new.
func (u *graphUpstream) readAnswer(first bool) {
	// The requests are taken here, so that one made while the read is out is kept for the next.
	u.mu.Lock()
	asked, began := u.asked, u.watch.token
	u.asked, u.needFirst = false, false
	u.mu.Unlock()
	encoded, err := u.readHub()
	changes, isChanges := u.read.(changesRead)
	// A changes answer that crosses the weak links holds no link of the live index, so the walk is read before the answer is compared.
	var walk *walkSignal
	var linked []graphquery.WatchConnection
	var walkErr error
	if err == nil && isChanges && !changes.feed() {
		// What the reader may read of the last walk is taken before this one: a connection that it loses from here on holds the delivery, though this walk says nothing of it.
		held := u.heldBefore()
		walk, linked, walkErr = u.signalWalk(changes)
		if walk != nil {
			pin(&encoded.answer, walk, held)
		}
	}
	// An answer whose walk could not be read is told when it is another. One that says what the readers hold is left as it is: they are told of the failure and no more.
	if (walkErr == nil || u.unlike(encoded)) && !u.record(encoded, err, began, first, walk, asked) {
		return
	}
	switch {
	case err != nil:
	case walkErr != nil:
		u.fail(walkErr)
	case !isChanges:
		u.followLinks(encoded.answer.linked)
	case changes.feed():
		u.followChanges(changes)
	default:
		u.followLinks(linked)
	}
}

// unlike says that an answer is not the one the readers hold.
func (u *graphUpstream) unlike(encoded graphEncoded) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.pic.answer == nil || encoded.identity != u.pic.identity
}

// heldBefore are the connections that the walk the readers were told was read from and that the reader may read now.
func (u *graphUpstream) heldBefore() graphDisclosures {
	u.mu.Lock()
	var told graphDisclosures
	if u.pic.walk != nil {
		told = u.pic.walk.far
	}
	u.mu.Unlock()
	v := u.anyView()
	if v == nil || len(told) == 0 {
		return nil
	}
	held := make(graphDisclosures, len(told))
	for key := range told {
		if u.arm.permitsConnection(v.ctx, v.opener, u.verb.operation, key) {
			held[key] = struct{}{}
		}
	}
	return held
}

// pin adds to what the delivery of an answer is held to the connections that the walk beside it was read from, and those of the walk before it (heldBefore). A signal is that the two
// differ, so a reader that loses one of them before it is handed the answer is told nothing; one that had lost it before this read is told what is left.
func pin(answer *graphAnswer, walk *walkSignal, held graphDisclosures) {
	far := make(graphDisclosures, len(answer.far)+len(walk.far)+len(held))
	maps.Copy(far, answer.far)
	maps.Copy(far, walk.far)
	maps.Copy(far, held)
	answer.far = far
}

// ensureWatch holds a watch of the hub when the read is one that a watch follows and the hub gives one. The watch is taken before the read, so that a change that comes after the read began
// is told and read again, and one that came before is in the read. A watch that the hub refuses (for a limit of the window's, or for an incarnation that is no longer the current one) is no
// reason not to read: the read is made, and says that it is not followed.
//
// A page asks of a resource by the incarnation it was drawn with, which the history may not hold: not yet, or no longer. The connection's records of the resource's type are then followed in its
// place, by one watch that stands until the resource's own is given. Every step that watch wakes asks for both again, unless the history shows that the incarnation was replaced.
func (u *graphUpstream) ensureWatch() {
	u.mu.Lock()
	held := u.watch
	// Of a plugin page's bindings only those that depend on what the host records are followed. The others are snapshots, read again when a reader asks (`refresh`).
	skip := u.closed || u.fixed || u.unwatched || u.binding.Plugin != "" && !graphPageFollows(u.read) || held.token != "" && !held.standby
	// What stands by says nothing of the resource, so a step it woke reads the feed from its first page.
	u.needFirst = u.needFirst || u.feed && held.standby
	extra := slices.Clone(held.extra)
	u.mu.Unlock()
	if skip {
		return
	}
	watch, err := u.takeWatch(u.read.follow(extra), extra)
	if target, one := u.resource(); one && u.binding.Plugin != "" && graphErrorCode(err) == errorCodeNotFound {
		if u.replaced(target) {
			u.mu.Lock()
			stood := u.watch
			u.watch, u.unwatched = noWatch(), true
			u.mu.Unlock()
			u.release(stood)
			return
		}
		if held.standby {
			return
		}
		watch, err = u.takeWatch(watchConnections(target.PluginID, target.Route.Connection, []string{target.Reference.Address.Type}, nil, false), nil)
		watch.standby = err == nil
	}
	u.mu.Lock()
	if u.closed || u.ctx.Err() != nil {
		u.mu.Unlock()
		if err == nil {
			u.release(watch)
		}
		return
	}
	if err != nil {
		u.unwatched = u.unwatched || !u.watch.standby
		u.mu.Unlock()
		return
	}
	if *watch.end != "" {
		// The hub let go of it before it was the upstream's. A standby watch goes with it where no other watch is to be taken.
		u.lostLocked(*watch.end)
		u.owed = true
		stood := noWatch()
		if u.unwatched {
			stood, u.watch = u.watch, stood
		}
		u.mu.Unlock()
		watch.untap()
		u.release(stood)
		return
	}
	stood := u.watch
	u.watch = watch
	u.mu.Unlock()
	u.release(stood)
}

// resource is the one resource the read names, and false for a read that names none.
func (u *graphUpstream) resource() (graphquery.Target, bool) {
	if len(u.targets) != 1 || u.targets[0].Reference == nil {
		var none graphquery.Target
		return none, false
	}
	return u.targets[0], true
}

// replaced says that the history holds the incarnation the target names and has recorded another at its address since: what was named is gone for good. The newest versions of the address are
// asked, and a history that cannot be read shows nothing of it.
func (u *graphUpstream) replaced(target graphquery.Target) bool {
	reference := *target.Reference
	if reference.Incarnation == nil || *reference.Incarnation == "" {
		return false
	}
	named := *reference.Incarnation
	reference.Incarnation = nil
	target.Reference = &reference
	q := u.arm.queries
	var history graphquery.HistoryResult
	err := q.serveWith(u.ctx, q.realm, graphquery.OperationHistory, target, nil, q.readTimeout, true, requireWindow, func(ctx context.Context, _ *graphHistoryCall) error {
		var request graphquery.HistoryRequest
		request.Target, request.Limit = target, graphhistory.MaxHistoryVersions
		var err error
		history, err = q.hub.History(ctx, principalOf(ctx), request)
		return err
	})
	return err == nil && len(history.Versions) > 0 && history.Versions[0].Incarnation != named &&
		slices.ContainsFunc(history.Versions, func(version graphquery.Version) bool { return version.Incarnation == named })
}

// takeWatch asks the hub for the watch of the read, admitted as a window's own watch is: the connections and the resource it names, then a place and a slot of the window. Its nudges are told
// to the upstream and to no window.
func (u *graphUpstream) takeWatch(request graphquery.WatchRequest, extra []graphquery.WatchConnection) (graphWatch, error) {
	q := u.arm.queries
	if u.binding.Plugin != "" && request.Changes != nil {
		request.Changes.Recorded = true
	}
	var watched graphquery.Watch
	var holder invocation.Principal
	var empty graphquery.Target
	err := q.serveWith(u.ctx, q.realm, graphquery.OperationWatch, empty, nil, q.readTimeout, false, requireWindow, func(ctx context.Context, call *graphHistoryCall) error {
		asked := GraphWatchRequest{Changes: request.Changes, State: request.State, Load: "", Replaces: "", Cursor: ""}
		feed := q.ingest.watchFeed()
		if request.State != nil && feed == nil {
			return noGraphHistoryError()
		}
		if err := q.admitWatch(ctx, call.operation, &asked); err != nil {
			return err
		}
		if request.Changes != nil {
			release, err := q.takeSlot(ctx, principalOf(ctx), q.readTimeout)
			if err != nil {
				return err
			}
			defer release()
		}
		var err error
		request.Load = u.document
		request.Findings = u.followsFindings(ctx)
		holder = principalOf(ctx)
		watched, err = q.hub.Watch(ctx, holder, request, graphquery.DetailTrimmed)
		if err == nil && request.State != nil {
			feed.state.touch()
		}
		return err
	})
	if err != nil {
		return noWatch(), err
	}
	end := new(graphquery.EndCause)
	untap := u.arm.tap(u.owner, watched.Token, func(n graphquery.Nudge) {
		if n.Ended != "" {
			u.mu.Lock()
			*end = n.Ended
			u.mu.Unlock()
		}
		u.nudged(n)
	})
	u.checkHeard(holder, watched.Token, end)
	return graphWatch{token: watched.Token, cursor: watched.Cursor, extra: slices.Clone(extra), untap: untap, standby: false, end: end}, nil
}

// checkHeard marks a watch that the hub let go of before its notices were routed: what it said of it until then reached nobody, so the watch is dead though nothing will say so.
func (u *graphUpstream) checkHeard(holder invocation.Principal, token string, end *graphquery.EndCause) {
	if u.arm.queries.hub.Watching(holder, token) {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if *end == "" {
		*end = endUnheard
	}
}

// release lets the hub go of a watch, and stops the routing of its nudges. It is told on a context of the window that has not ended, since the upstream's own may have.
func (u *graphUpstream) release(w graphWatch) {
	if w.untap != nil {
		w.untap()
	}
	if w.token == "" {
		return
	}
	q := u.arm.queries
	ctx := context.WithoutCancel(u.ctx)
	var empty graphquery.Target
	err := q.serveWith(ctx, q.realm, operationUnwatch, empty, nil, q.readTimeout, false, requireWindow, func(ctx context.Context, _ *graphHistoryCall) error {
		return q.hub.Unwatch(ctx, principalOf(ctx), w.token)
	})
	if err != nil {
		q.log.Warnw(ctx, "graph view could not let go of a watch", "errorClass", telemetryutil.ErrorClass(err))
	}
}

// A changes page says nothing of a link that predates its window. Ask for the current walk as the same window, in its own read slot, only when there is a watch to extend, and hand it to use
// before the slot and the deadline are let go of. It is no read a person makes, so it asks for no type to be listed again; with stubs, the host's own window is told the links to what it
// may not read, as the neighbourhood it draws is.
func (u *graphUpstream) walk(read changesRead, stubs bool, use func(*graphquery.Neighbourhood) error) error {
	if !followsLinks(read.request.Links) || read.request.Up == 0 && read.request.Down == 0 {
		return nil
	}
	u.mu.Lock()
	followed := !u.closed && u.watch.follows()
	u.mu.Unlock()
	if !followed {
		return nil
	}
	q := u.arm.queries
	return q.serve(u.ctx, graphquery.OperationNeighbourhood, read.request.Target, nil, q.readTimeout, func(ctx context.Context, _ *graphHistoryCall) error {
		var options []graphquery.Option
		if stubs && u.detail == graphquery.DetailFull && q.ownWindow(ctx) {
			options = append(options, graphquery.WithStubs())
		}
		walk, err := read.currentWalk(ctx, q, options...)
		if err != nil {
			return err
		}
		return use(&walk)
	})
}

// signalWalk reads what the walk beside an answer says of the live index, and the connections that its links reach. Both are nil when there is no walk to read.
func (u *graphUpstream) signalWalk(read changesRead) (*walkSignal, []graphquery.WatchConnection, error) {
	var signal *walkSignal
	var linked []graphquery.WatchConnection
	err := u.walk(read, true, func(walk *graphquery.Neighbourhood) error {
		held, err := signalOf(read.request.Target, walk)
		if err != nil {
			return err
		}
		signal, linked = &held, linkedConnections(*walk, read.request.Target)
		return nil
	})
	return signal, linked, err
}

func (u *graphUpstream) followChanges(read changesRead) {
	var linked []graphquery.WatchConnection
	err := u.walk(read, false, func(walk *graphquery.Neighbourhood) error {
		linked = linkedConnections(*walk, read.request.Target)
		return nil
	})
	if err != nil {
		u.fail(err)
		return
	}
	u.followLinks(linked)
}

// followLinks names, in the watch, the connections that the links of the last answer reach: a link opens or closes when keys change at either end, and the hub tells a watch only of the
// connections it names. A set that is another takes the watch again, new before old, so that nothing is missed meanwhile; what changed in a connection that is gained is not known, so a
// read is due once the watch is taken (a feed is read again from its first page, which tells what it holds again only if it differs). A watch that the hub refuses stays as it was, and is
// not asked for again with the same connections.
func (u *graphUpstream) followLinks(linked []graphquery.WatchConnection) {
	if linked == nil {
		return
	}
	u.mu.Lock()
	same := slices.EqualFunc(u.watch.extra, linked, func(a, b graphquery.WatchConnection) bool {
		return a.PluginID == b.PluginID && a.Connection == b.Connection
	})
	text := graphConnectionsText(linked)
	if u.closed || !u.watch.follows() || same || u.shed == text {
		u.mu.Unlock()
		return
	}
	old := u.watch
	u.mu.Unlock()
	watch, err := u.takeWatch(u.read.follow(linked), linked)
	if err != nil {
		u.mu.Lock()
		u.shed = text
		u.mu.Unlock()
		return
	}
	u.mu.Lock()
	if u.closed || u.watch.token != old.token {
		u.mu.Unlock()
		u.release(watch)
		return
	}
	if *watch.end != "" {
		if *watch.end == endUnheard {
			u.owed = true
		} else {
			u.shed = text
		}
		u.mu.Unlock()
		watch.untap()
		return
	}
	u.watch, u.shed = watch, ""
	u.needFirst = u.needFirst || u.feed
	u.owed = true
	u.mu.Unlock()
	u.release(old)
}

func graphConnectionsText(connections []graphquery.WatchConnection) string {
	text, _ := json.Marshal(connections)
	return string(text)
}

// readHub makes the read of the binding as the window, with the detail of the key, and says it as it is told: its JSON, and what it is compared by. An answer too large for a window is read
// again with a smaller page, as many times as the read can give one, and the hub says in its own truncation that it was cut; one that has no smaller page is no answer, and the readers are told
// that it is over the limit. The page that fitted is the one that is read until a reader asks again.
func (u *graphUpstream) readHub() (graphEncoded, error) {
	u.mu.Lock()
	read, unwatched := u.current, !u.watch.follows()
	u.mu.Unlock()
	// Bind freshness to this read, not to the request or to the window's right to see stubs.
	// An unfollowed answer must omit badges before sizing and comparing pages.
	if n, ok := read.(neighbourhoodRead); ok && n.unwatched != unwatched {
		n.unwatched = unwatched
		read = n
	}
	for shrinks := 0; ; shrinks++ {
		answer, err := u.readOnce(read)
		if err != nil {
			return graphEncoded{}, err
		}
		encoded, err := encodeGraphAnswer(answer)
		if err != nil {
			return graphEncoded{}, err
		}
		if len(encoded.raw) <= maxGraphAnswerBytes {
			u.mu.Lock()
			// A reader that asked while the read was out has been given the binding's own page again, which this one does not take back.
			if !u.closed && !u.asked {
				u.current = read
			}
			u.mu.Unlock()
			return encoded, nil
		}
		smaller, ok := read.smaller()
		if !ok || shrinks >= maxGraphShrinks {
			return graphEncoded{}, resourcev2.NewError(graphLimitCode, "The answer is larger than a window is told.")
		}
		read = smaller
	}
}

// readOnce makes one read of the hub for the window, admitted as the window's own read is: the targets, then a place and a slot of the window. How much it is told is the key's, and no more
// than the hub tells the window now.
func (u *graphUpstream) readOnce(read graphRead) (graphAnswer, error) {
	q := u.arm.queries
	targets := u.targets
	// The second target of a read about two resources is admitted as the first is. The service takes a list of further ends, and owns the slice it is given: a copy of the one.
	var ends []graphquery.Target
	linked, rooted := read.(linkedRead)
	switch {
	case rooted:
		ends = linked.ends()
	case len(targets) > 1:
		ends = []graphquery.Target{targets[1]}
	}
	var answer graphAnswer
	err := q.serveWith(u.ctx, q.realm, u.verb.operation, targets[0], ends, q.readTimeout, true, requireWindow, func(ctx context.Context, _ *graphHistoryCall) error {
		detail := graphquery.DetailTrimmed
		if u.detail == graphquery.DetailFull && q.ownWindow(ctx) {
			detail = graphquery.DetailFull
		}
		asked := read
		if rooted {
			asked = linked.without(ends)
		}
		var err error
		answer, err = asked.read(ctx, q, principalOf(ctx), detail)
		if rooted {
			answer.roots = slices.DeleteFunc(slices.Clone(ends), func(end graphquery.Target) bool { return end.Reference == nil })
		}
		return err
	})
	if err != nil {
		return answer, err
	}
	return u.stamped(answer), nil
}

// encodeGraphAnswer writes an answer as it is told, and the digest of what it is compared by.
func encodeGraphAnswer(answer graphAnswer) (graphEncoded, error) {
	encoded := graphEncoded{answer: answer, raw: nil, identity: [sha256.Size]byte{}}
	raw, err := json.Marshal(answer.value)
	if err != nil {
		return graphEncoded{}, resourcev2.NewError(graphInternalCode, "The answer of the hub could not be written.")
	}
	encoded.raw = raw
	identity := raw
	if answer.identity != nil {
		if identity, err = json.Marshal(answer.identity); err != nil {
			return graphEncoded{}, resourcev2.NewError(graphInternalCode, "The answer of the hub could not be written.")
		}
	}
	encoded.identity = sha256.Sum256(identity)
	return encoded, nil
}

// readDeltas reads what the watch of a feed says since its cursor, a page of it at a time, and keeps each delta that tells something, in order. A delta that says reset, a watch that the
// hub no longer knows, a delta that is too large for a window and a feed that holds more than an upstream keeps for a late reader make the first page due again.
func (u *graphUpstream) readDeltas() {
	q := u.arm.queries
	topologyChanged := false
	for {
		u.mu.Lock()
		token, cursor := u.watch.token, u.watch.cursor
		u.mu.Unlock()
		var empty graphquery.Target
		var delta graphquery.Delta
		err := q.serveWith(u.ctx, q.realm, operationWatchNext, empty, nil, q.readTimeout, true, requireWindow, func(ctx context.Context, _ *graphHistoryCall) error {
			var err error
			delta, err = q.hub.Next(ctx, principalOf(ctx), token, cursor, 0, graphquery.DetailTrimmed)
			return err
		})
		if err != nil {
			if graphErrorCode(err) == errorCodeNotFound {
				// The hub does not know the watch: it was let go of. Another is taken, and the feed is read again from its first page.
				u.mu.Lock()
				var untap func()
				if u.watch.token == token {
					untap = u.watch.untap
					u.watch, u.needFirst, u.owed = noWatch(), true, true
				}
				u.mu.Unlock()
				if untap != nil {
					untap()
				}
				return
			}
			u.fail(err)
			return
		}
		// The cursor is the hub's, sealed for the holder that reads: it stays here, and a window is told the delta without it.
		told := delta
		told.Cursor = ""
		// A page is told that a run touched what its feed is of, by the delta, and nothing of the run or of the keys.
		if u.binding.Plugin != "" {
			told.Runs, told.Keys = []graphquery.RunChange{}, []graphquery.KeyChange{}
		}
		raw, marshalErr := json.Marshal(told)
		if marshalErr != nil {
			u.fail(resourcev2.NewError(graphInternalCode, "The delta of the hub could not be written."))
			return
		}
		more, views := u.keep(token, delta, raw)
		for _, v := range views {
			v.signal()
		}
		topologyChanged = topologyChanged || len(delta.Keys) != 0 || len(delta.Edges) != 0
		if !more {
			if changes, ok := u.read.(changesRead); ok && topologyChanged && delta.Reset == nil {
				u.followChanges(changes)
			}
			return
		}
	}
}

// keep puts a delta of the watch of token in the picture, with what it says of how far to trust the feed, and says whether the watch has another page of its window. A watch that is no longer the
// upstream's says nothing.
func (u *graphUpstream) keep(token string, delta graphquery.Delta, raw json.RawMessage) (bool, []*graphView) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed || u.watch.token != token {
		return false, nil
	}
	if delta.Cursor != "" {
		u.watch.cursor = delta.Cursor
	}
	u.code, u.reason = "", ""
	if delta.Reset != nil {
		u.needFirst, u.resetOwed, u.owed = true, true, true
		return false, nil
	}
	u.since = u.since.merged(graphMarks{coverage: delta.Coverage, truncation: delta.Truncation, settled: delta.Settled})
	switch {
	case len(raw) > maxGraphAnswerBytes:
		// The delta could not be told: what it says is in the first page, read again.
		u.needFirst, u.owed = true, true
		u.setStateLocked(false)
		return false, u.viewListLocked()
	case len(delta.Nodes)+len(delta.Edges)+len(delta.Keys)+len(delta.Runs) == 0:
		u.setStateLocked(false)
		return delta.More, u.viewListLocked()
	}
	u.discloseDeltaLocked(&delta)
	u.pic.deltas = append(u.pic.deltas, raw)
	u.deltaBytes += len(raw)
	if len(u.pic.deltas) > maxGraphDeltas || u.deltaBytes > maxGraphDeltaBytes {
		// A reader that joins late is told the first page and then every delta since: past a bound that is read again, and no reader is told less than it was.
		u.needFirst, u.owed = true, true
	}
	u.setStateLocked(false)
	return delta.More, u.viewListLocked()
}

// discloseDeltaLocked extends the first page's disclosure set without changing the one pinned to any queued event.
func (u *graphUpstream) discloseDeltaLocked(delta *graphquery.Delta) {
	if changes, ok := u.read.(changesRead); ok && changes.request.Target.Reference == nil {
		// Population feeds cross no links. Every connection of the feed is already checked, even if this delta names only one.
		return
	}
	root := u.targets[0]
	var far graphDisclosures
	far.changes(root, delta.Nodes, delta.Edges)
	for i := range delta.Keys {
		far.resource(root, delta.Keys[i].Resource)
	}
	for i := range delta.Runs {
		far.run(root, delta.Runs[i].Links)
	}
	far.coverage(root, delta.Coverage)
	for key := range far {
		if _, held := u.pic.admission.far[key]; !held {
			maps.Copy(far, u.pic.admission.far)
			u.pic.admission = &graphAdmission{up: u, roots: u.pic.admission.roots, far: far, notice: nil, badges: nil}
			return
		}
	}
}

func (u *graphUpstream) viewListLocked() []*graphView { return slices.Collect(maps.Values(u.views)) }

// outdatedLocked says that a read that began with the watch of the token began is not to be taken: the upstream is closed, or holds another watch or none. The requests the read took are then kept
// for the next one.
func (u *graphUpstream) outdatedLocked(began string, first, asked bool) bool {
	if u.closed || u.watch.token == began {
		return u.closed
	}
	u.asked, u.needFirst, u.owed = u.asked || asked, u.needFirst || first, true
	return true
}

// record puts what a read gave in the picture, and tells the readers what is new. It takes nothing of a read whose watch is no longer the upstream's, the one of the token began: what was answered may be of
// what the watch ended for, so it is read again, and record answers false. An answer that is the last is told to nobody; a different one is told to every reader, whatever the state
// says; an error keeps the answer the readers hold and changes the state, except that of a reader the host refuses and of a subject that is gone: what they held is no longer theirs to hold.
func (u *graphUpstream) record(encoded graphEncoded, err error, began string, first bool, walk *walkSignal, asked bool) bool {
	u.mu.Lock()
	if u.outdatedLocked(began, first, asked) {
		u.mu.Unlock()
		return false
	}
	changed := false
	// The walk beside the answer says other links than the one the readers were told with.
	moved := u.pic.walk.moved(walk, asked)
	if err != nil {
		u.code, u.reason = graphReadFailure(err)
		u.redeliver = true
		u.needFirst = u.needFirst || first
	} else {
		u.code, u.reason = "", ""
		u.answered, u.unavailable, u.readAt = true, encoded.answer.observed.Unavailable, u.arm.now()
		marks := graphMarks{coverage: encoded.answer.observed.Coverage, truncation: encoded.answer.observed.Truncation, settled: encoded.answer.observed.Settled}
		switch {
		case first && u.pic.answer != nil && len(u.pic.deltas) == 0 && encoded.identity == u.pic.identity && !u.resetOwed && !u.redeliver:
			// The first page is read again and says what the readers hold, they hold no delta that it would take back, and the hub did not say reset: there is nothing to build again. A reset says that
			// what the readers follow may be stale in ways the first page does not hold, so it is told as a view built again, whatever the first page says.
			u.first, u.since = marks, noMarks()
		case first:
			u.pic.answer, u.pic.identity, u.pic.deltas, u.deltaBytes = encoded.raw, encoded.identity, nil, 0
			u.first, u.since = marks, noMarks()
			u.pic.answerVersion++
			u.pic.epoch++
			u.resetOwed, changed = false, true
		case u.pic.answer == nil || encoded.identity != u.pic.identity || u.redeliver || moved:
			if moved && encoded.identity == u.pic.identity {
				// The answer says what it said, and a reader that is given it again keeps what it holds: it is told as a view built again.
				u.pic.epoch++
				u.pic.signalled = u.pic.epoch
			}
			u.pic.answer, u.pic.identity = encoded.raw, encoded.identity
			u.first = marks
			u.pic.answerVersion++
			changed = true
		default:
			u.first = marks
		}
		u.redeliver = false
		if walk != nil && (changed || u.pic.walk == nil) {
			u.pic.walk = walk
		}
	}
	if changed {
		u.holdDeliveryLocked(encoded.answer)
	}
	u.setStateLocked(changed)
	if err != nil && asked {
		// The reader that asked waits for what came of it, though it is what it was told before.
		u.pic.stateVersion++
	}
	views := u.viewListLocked()
	u.mu.Unlock()
	for _, v := range views {
		v.signal()
	}
	return true
}

// holdDeliveryLocked holds the delivery of an answer that the readers are told to what it discloses.
func (u *graphUpstream) holdDeliveryLocked(answer graphAnswer) {
	held := u.pic.admission
	if held.notice != answer.notice || len(held.badges) != 0 || len(answer.badges) != 0 || !maps.Equal(held.far, answer.far) || !slices.Equal(held.roots, answer.roots) {
		u.pic.admission = &graphAdmission{up: u, roots: answer.roots, far: answer.far, notice: answer.notice, badges: answer.badges}
	}
}

// fail records the error of a read that could not be made, and tells the readers.
func (u *graphUpstream) fail(err error) {
	u.mu.Lock()
	if u.closed || u.ctx.Err() != nil && errors.Is(err, context.Canceled) {
		u.mu.Unlock()
		return
	}
	u.code, u.reason = graphReadFailure(err)
	u.redeliver = true
	u.setStateLocked(false)
	views := u.viewListLocked()
	u.mu.Unlock()
	for _, v := range views {
		v.signal()
	}
}

// observationLocked is what the hub has said, in the words of [viewdata.StateOfGraph].
func (u *graphUpstream) observationLocked() viewdata.GraphObservation {
	marks := u.first.merged(u.since)
	var o viewdata.GraphObservation
	o.Answered, o.Followed, o.Unavailable = u.answered, u.watch.follows(), u.unavailable
	o.Coverage, o.Truncation, o.Settled, o.ReadAt = marks.coverage, marks.truncation, marks.settled, u.readAt
	o.Code, o.Reason = u.code, u.reason
	return o
}

// setStateLocked makes the state of the picture the one the hub's words say now. A state that only differs in when it was confirmed is kept as it was unless the answer changed with it: an
// answer that is read again and is the same tells the readers nothing, the time included. A reader that the host refuses, or a subject that is gone, leaves the picture with nothing to tell
// but that: what the readers hold is withdrawn first, so that no view tells it, queued or to come, and none that opens later is given it.
func (u *graphUpstream) setStateLocked(answerChanged bool) {
	state := viewdata.StateOfGraph(u.key, u.observationLocked())
	if state.Phase == viewdata.PhaseDenied || state.Phase == viewdata.PhaseNotFound {
		u.withdrawLocked()
	} else if state.Freshness == viewdata.FreshnessStale && len(u.pic.admission.badges) != 0 {
		// Keep the graph after a failed refresh or a lost watch, but not last-known findings.
		u.clearBadgesLocked()
		u.revokeLocked()
		answerChanged = true
	}
	moved := !sameGraphState(state, u.pic.state)
	if !moved && !answerChanged {
		return
	}
	u.pic.state = state
	if moved {
		u.pic.stateVersion++
	}
}

// withdrawLocked takes back what the upstream told: the answer, the deltas and what the hub said of them. The views that hold them are built again, and what they queued and the window was not
// told is let go of with the revision it was queued under.
func (u *graphUpstream) withdrawLocked() {
	if u.pic.answer == nil && len(u.pic.deltas) == 0 {
		return
	}
	u.pic.answer, u.pic.identity, u.pic.deltas, u.deltaBytes = nil, [sha256.Size]byte{}, nil, 0
	if len(u.pic.admission.roots) != 0 || len(u.pic.admission.far) != 0 || u.pic.admission.notice != nil || len(u.pic.admission.badges) != 0 {
		u.pic.admission = &graphAdmission{up: u, roots: nil, far: nil, notice: nil, badges: nil}
	}
	u.pic.answerVersion++
	u.answered, u.unavailable = false, false
	u.first, u.since = noMarks(), noMarks()
	u.revokeLocked()
}

// Revoke queued bytes before a worker can stamp the replacement picture with its revision.
func (u *graphUpstream) revokeLocked() {
	u.pic.epoch++
	for _, v := range u.views {
		v.revoke()
	}
}

// sameGraphState says that two states differ in nothing but the time the data was confirmed.
func sameGraphState(a, b viewdata.DataState) bool {
	a.AsOf = b.AsOf
	return reflect.DeepEqual(a, b)
}

// close ends the upstream: its watch is let go of, its nudges are no longer routed to it, and what it has in flight ends. The arm has taken it out, so no reader is left.
func (u *graphUpstream) close() {
	u.mu.Lock()
	if u.closed {
		u.mu.Unlock()
		return
	}
	u.closed = true
	watch := u.watch
	u.watch = noWatch()
	u.mu.Unlock()
	u.cancel()
	u.release(watch)
}

// graphErrorCode is the code of an error of the hub, as the host says it: INTERNAL for one that has none.
func graphErrorCode(err error) string {
	var app *apperror.AppError
	if errors.As(err, &app) && app.Code != "" {
		return app.Code
	}
	if code := resourcev2.ErrorCode(err); code != "" {
		return code
	}
	return graphInternalCode
}
