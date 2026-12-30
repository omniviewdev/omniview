package resource

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// errCheckUnread says the connection holds no catalog to open a follower from.
var errCheckUnread = errors.New("the catalog of the connection is not held")

// errCheckGaveUp says the session of a follower gave up and reads nothing more: another one is to be opened.
var errCheckGaveUp = errors.New("the source session gave up")

// checkFollower reads one type of a connection for the checks and writes its one population. A follower that was ended,
// or that another replaced, holds nothing and publishes nothing.
type checkFollower struct {
	conn       *checkConnection
	connection checks.Connection
	typ        string
	spec       checkSpec
	// writer and decided are set before the follower runs.
	writer  *checkWriter
	decided checkDecision

	ctx    context.Context
	cancel context.CancelFunc
	// refused says the open was refused: a reconnect is pointless until the connection decides again.
	refused atomic.Bool

	// body says a check on the type reads bodies, and revision is the catalog's whose schema was last asked for, which
	// the connection's goroutine keeps.
	// reask says that the follower was refused and its type is to be asked again (guarded by host.mu), and reasked that
	// this follower does the asking.
	reask, reasked bool

	body     bool
	revision string
	// asks holds the schema that is to be read next: nil where none ever is. The follower's goroutine takes it, and
	// schemas brings the answer. stopRead ends the read before it, rereading says a schema that was taken is being
	// replaced, and adopted that one was taken and the type is not yet staged with it.
	asks      chan checkSchemaAsk
	schemas   chan checkSchema
	stopRead  context.CancelFunc
	schema    checkSchema
	rereading bool
	adopted   bool

	// mu guards what follows. Only the follower's goroutine writes it.
	mu sync.Mutex
	// rows holds what is published, by native address, and nil while nothing is. keys counts the rows of each subject.
	// part says rows are what the source could list of a type it cannot list whole.
	rows map[string]checkRow
	keys map[string]int
	part bool
	// left holds, by address, the objects that were held and were removed, with the incarnation each had: at most
	// maxLeftObjects of them, whose addresses leftRing holds from the oldest at leftNext.
	left     map[string]leftObject
	leftRing []string
	leftNext int
	attempt  string
	reason   CheckCoverageReason
	interest *sourceInterest
	// bodyReason says why the checks that read bodies have none, empty when they have.
	bodyReason CheckCoverageReason
	// published counts the publications that ended, and hidden says that a badge was withheld since the last one of a
	// subject that has an open finding.
	published uint64
	hidden    bool
	// admissions counts what became of the bodies the engine asked for under the schema.
	admissions *checkAdmissions
}

// maxLeftObjects is the most removed objects that a follower remembers. One that is forgotten is as one never held.
const maxLeftObjects = 1024

type leftObject struct {
	incarnation *string
	slot        int
}

// rememberLocked keeps that an object was held and was removed. f.mu is held.
func (f *checkFollower) rememberLocked(address string, incarnation *string) {
	if f.left == nil {
		f.left = make(map[string]leftObject)
	}
	slot := f.leftNext
	f.leftNext = (slot + 1) % maxLeftObjects
	if slot == len(f.leftRing) {
		f.leftRing = append(f.leftRing, address)
	} else {
		// The oldest is forgotten, unless it was removed again since.
		if old := f.leftRing[slot]; f.left[old].slot == slot {
			delete(f.left, old)
		}
		f.leftRing[slot] = address
	}
	f.left[address] = leftObject{incarnation: incarnation, slot: slot}
}

// stands says the follower may still have an effect.
func (f *checkFollower) stands() bool { return f.conn.stands(f.ctx) }

// newCheckFollower is a follower of the epoch the connection is in. host.mu is held.
func newCheckFollower(c *checkConnection, connection checks.Connection, typ string, spec checkSpec) *checkFollower {
	ctx, cancel := context.WithCancel(c.epoch)
	//nolint:exhaustruct // A follower starts with nothing read.
	return &checkFollower{conn: c, connection: connection, typ: typ, spec: spec, ctx: ctx, cancel: cancel, reason: CheckCoverageWaiting}
}

// readsBodies sets what the follower is to do about bodies, before it runs. A sensitive type has none.
func (f *checkFollower) readsBodies(w checkWant, revision string) {
	f.body, f.revision = w.body, revision
	switch {
	case !w.body:
	case f.spec.sensitive():
		f.bodyReason = CheckCoverageNoBody
	case f.spec.history != nil && len(f.spec.history.WithholdLabelValues) != 0:
		f.bodyReason = CheckCoverageWithheld
	default:
		f.bodyReason, f.asks, f.admissions = CheckCoverageWaiting, make(chan checkSchemaAsk, 1), f.newAdmissions()
		f.reread(revision, w.representation)
	}
}

// open opens the follower's interest in the session of its type, from the catalog the connection holds now.
func (f *checkFollower) open() (*sourceInterest, error) {
	h := f.conn.host
	h.mu.Lock()
	catalog := f.conn.state.catalog
	h.mu.Unlock()
	if catalog == nil {
		return nil, errCheckUnread
	}
	interest, _, err := h.ctrl.followSource(f.ctx, sourceFollow{
		pluginID: f.conn.key.pluginID, connection: f.conn.key.connection, typ: f.typ, target: f.spec.target,
		revision: catalog.Revision, updates: ingestUpdatesRequired, judge: judgeCheckCatalog,
	})
	return interest, err
}

// parked says the follower was refused: it is replaced once the connection decides from something else.
func (f *checkFollower) parked() bool { return f.refused.Load() }

// checkCoverageOf is the one place that words why a type or a catalog is not read.
func checkCoverageOf(err error) CheckCoverageReason {
	code := resourcev2.ErrorCode(err)
	switch {
	case errors.Is(err, errIngestCatalogChanged), errors.Is(err, errCheckUnread):
		return CheckCoverageWaiting
	case code == scopeCodeResourceLimit:
		return CheckCoverageOverLimit
	case code == scopeCodeUnsupported:
		return CheckCoverageUnsupported
	case errors.Is(err, errSourceReadDenied), sourceReadFailureCode(err) == errorCodeForbidden,
		code == errorCodeForbidden, code == errorCodeDenied, code == unauthorizedCode, code == sourceGrantCode:
		return CheckCoverageDenied
	}
	return CheckCoverageUnavailable
}

// checkCatalogTries is how often a follower asks again, after a growing delay, for a catalog that could not be read at
// the moment, before that costs every type of the connection.
const checkCatalogTries = 2

// checkBusyReads is how often in a row a read may be refused for want of room, each time after a longer wait, before the
// type is no longer told as current.
const checkBusyReads = 3

// askAgain says the read is to be made again, and counts it: only one that failed for the moment is.
func (e *checkCatalogError) askAgain(made *int) bool {
	if e.reason != CheckCoverageUnavailable || e.denied || *made == checkCatalogTries {
		return false
	}
	*made++
	return true
}

// checkEndOfOpen says an open was refused for good, so that another try is pointless until the connection decides again.
func checkEndOfOpen(err error) bool {
	reason := checkCoverageOf(err)
	return reason == CheckCoverageDenied || reason == CheckCoverageOverLimit || reason == CheckCoverageUnsupported
}

// checkEndOfRead says the session ended for good. A read that the host has no room for at the moment has not.
func checkEndOfRead(err error) bool {
	return errors.Is(err, errSourceReadDenied) || errors.Is(err, errSourceReadUnsupported) || sourceReadFailureCode(err) == errorCodeForbidden
}

// run opens the follower's interest and reads it until the follower is ended, opening it again when it is lost or could
// not be opened. A session or an open that is refused for good ends it, and a catalog that the open cannot use narrows
// the whole connection.
func (f *checkFollower) run() {
	h := f.conn.host
	defer f.letGoRows()
	select {
	case ask := <-f.asks:
		f.readSchema(ask)
	default:
	}
	// One that asks again after a refusal waits for its turn.
	if f.reasked && !h.ctrl.sources.waitTurn(f.ctx, 0, askedTurns(f.conn.key.pluginID, f.conn.key.connection)) {
		return
	}
	backoff := graphIngestBackoffFloor
	unread := 0
	for {
		interest, err := f.open()
		ended := checkEndOfOpen
		if err == nil {
			ended, unread = checkEndOfRead, 0
			if !h.hold(f) {
				h.ctrl.sources.releaseInterest(interest)
				return
			}
			err = f.read(interest, &backoff)
			f.setInterest(nil)
			h.ctrl.sources.releaseInterest(interest)
			h.holds.Done()
		}
		if !f.stands() {
			return
		}
		var unusable *checkCatalogError
		if errors.As(err, &unusable) {
			if !unusable.askAgain(&unread) {
				h.narrowedBy(f, unusable)
				return
			}
		}
		if ended(err) {
			f.lost(checkCoverageOf(err))
			f.refused.Store(true)
			return
		}
		if errors.Is(err, errIngestCatalogChanged) {
			h.mu.Lock()
			f.conn.stale = true
			h.mu.Unlock()
			f.conn.wake()
		}
		f.lost(checkCoverageOf(err))
		h.log.Warnw(f.ctx, "checks lost the source of a type", "pluginID", f.conn.key.pluginID, "connection_id", f.conn.key.connection, "type", f.typ, "errorClass", telemetryutil.ErrorClass(err))
		select {
		case <-f.ctx.Done():
			return
		case <-h.clock.After(backoff):
		}
		backoff = min(backoff+backoff, graphIngestBackoffCeiling)
	}
}

func (f *checkFollower) setReason(reason CheckCoverageReason) {
	f.say(func() { f.reason = reason })
}

func (f *checkFollower) setInterest(interest *sourceInterest) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.interest = interest
}

// lost marks what was published stale: the source that told it does not tell it any more.
func (f *checkFollower) lost(reason CheckCoverageReason) {
	var rows map[string]checkRow
	f.say(func() {
		rows = f.rows
		f.rows, f.keys, f.reason = nil, nil, reason
	})
	if rows != nil {
		f.writer.reset()
	}
	// Only now: the engine is done with what it was lent.
	releaseRows(rows)
}

// letGoRows releases the members that the rows of an ended follower hold.
func (f *checkFollower) letGoRows() {
	f.mu.Lock()
	rows := f.rows
	f.rows, f.keys = nil, nil
	f.mu.Unlock()
	releaseRows(rows)
}

func releaseRows(rows map[string]checkRow) {
	for _, row := range rows {
		row.held.release()
	}
}

// discard releases the members of the rows of a pass that the follower did not take.
func (f *checkFollower) discard(pass checkPass) {
	for address, row := range pass.rows {
		if f.rows[address].held.ref != row.held.ref {
			row.held.release()
		}
	}
}

// narrowedBy narrows a connection whose catalog a follower that opened could not use.
func (h *CheckHost) narrowedBy(f *checkFollower, unusable *checkCatalogError) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !f.stands() {
		return
	}
	f.conn.failedLocked(unusable.reason, unusable.denied)
	f.conn.wake()
}

// read reads the interest whenever it says something changed, and returns the error that ended it: the whole type the
// first time, and what changed after.
func (f *checkFollower) read(interest *sourceInterest, backoff *time.Duration) error {
	f.setInterest(interest)
	changed := interest.changes()
	ctx := invocation.HostContext(f.ctx)
	var since sourceReadWatermark
	// room is set while a read that was refused for want of room waits to be made again, and busy counts the refusals in
	// a row, one for each wait.
	var room <-chan time.Time
	busy := 0
	for {
		// A schema of a newer catalog is asked for before anything more is staged.
		select {
		case ask := <-f.asks:
			f.replaceSchema(ask)
		default:
		}
		var pass checkPass
		err := interest.view(ctx, func(snapshot *sourceReadSnapshot) error {
			var passErr error
			pass, passErr = f.stage(ctx, snapshot, since)
			return passErr
		})
		switch {
		case errors.Is(err, errSourceReadResetRequired):
			f.discard(pass)
			since = sourceReadWatermark{epoch: "", revision: 0}
			f.lost(CheckCoverageUnavailable)
		case apperror.IsBusy(err):
			// The host has no room for a read at the moment. The session is kept, and it is read again after a while. A
			// read that a change asks for meanwhile is made, and its refusal neither counts nor makes the wait longer.
			f.discard(pass)
			if room == nil {
				room = f.conn.host.clock.After(*backoff)
				*backoff = min(*backoff+*backoff, graphIngestBackoffCeiling)
				// A short refusal leaves what was read as it is. After a few, it is not current any more.
				if busy++; busy == checkBusyReads {
					f.lost(CheckCoverageOverLimit)
				}
			}
		case err != nil:
			f.discard(pass)
			return err
		default:
			room, busy = nil, 0
			since = pass.watermark
			f.publish(pass)
			if pass.complete || pass.part {
				*backoff = graphIngestBackoffFloor
			}
		}
		select {
		case <-f.ctx.Done():
			return f.ctx.Err()
		case <-room:
			room = nil
		case ask := <-f.asks:
			f.replaceSchema(ask)
		case schema := <-f.schemas:
			f.adopt(schema)
			since = sourceReadWatermark{epoch: "", revision: 0}
		case _, open := <-changed:
			if !open {
				return ingestReadEnd(interest)
			}
		}
	}
}
