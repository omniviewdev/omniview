package resource

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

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

	// mu guards what follows. Only the follower's goroutine writes it.
	mu sync.Mutex
	// rows holds what is published, by native address, and nil while nothing is. keys counts the rows of each subject.
	rows     map[string]checkRow
	keys     map[string]int
	attempt  string
	reason   CheckCoverageReason
	interest *sourceInterest
}

// stands says the follower may still have an effect.
func (f *checkFollower) stands() bool { return f.conn.stands(f.ctx) }

// newCheckFollower is a follower of the epoch the connection is in. host.mu is held.
func newCheckFollower(c *checkConnection, connection checks.Connection, typ string, spec checkSpec) *checkFollower {
	ctx, cancel := context.WithCancel(c.epoch)
	//nolint:exhaustruct // A follower starts with nothing read.
	return &checkFollower{conn: c, connection: connection, typ: typ, spec: spec, ctx: ctx, cancel: cancel, reason: CheckCoverageWaiting}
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
	backoff := graphIngestBackoffFloor
	for {
		interest, err := f.open()
		ended := checkEndOfOpen
		if err == nil {
			ended = checkEndOfRead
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
			h.narrowedBy(f, unusable)
			return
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
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reason = reason
}

func (f *checkFollower) setInterest(interest *sourceInterest) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.interest = interest
}

// lost marks what was published stale: the source that told it does not tell it any more.
func (f *checkFollower) lost(reason CheckCoverageReason) {
	f.mu.Lock()
	published := f.rows != nil
	f.rows, f.keys, f.reason = nil, nil, reason
	f.mu.Unlock()
	if published {
		f.writer.reset()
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
	for {
		var pass checkPass
		err := interest.view(ctx, func(snapshot *sourceReadSnapshot) error {
			var passErr error
			pass, passErr = f.stage(ctx, snapshot, since)
			return passErr
		})
		switch {
		case errors.Is(err, errSourceReadResetRequired):
			since = sourceReadWatermark{epoch: "", revision: 0}
			f.lost(CheckCoverageUnavailable)
		case err != nil:
			return err
		default:
			since = pass.watermark
			f.publish(pass)
			if pass.complete {
				*backoff = graphIngestBackoffFloor
			}
		}
		select {
		case <-f.ctx.Done():
			return f.ctx.Err()
		case _, open := <-changed:
			if !open {
				return ingestReadEnd(interest)
			}
		}
	}
}
