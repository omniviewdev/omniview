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

// checkFollower reads one type of a connection for the checks and writes its one population: it alone does, and its
// successor starts after it has ended.
type checkFollower struct {
	conn       *checkConnection
	connection checks.Connection
	revision   string
	typ        string
	target     resourcev2.ReadTarget
	identities []resourcev2.EnvironmentIdentity
	history    *resourcev2.HistoryPolicy
	sensitive  bool

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	// refused says a reconnect is pointless until the connection decides again.
	refused atomic.Bool

	// mu guards what follows. Only the follower's goroutine writes it.
	mu       sync.Mutex
	rows     map[string]checkRow
	attempt  string
	reason   CheckCoverageReason
	interest *sourceInterest
	// population is the feed's slot that holds what was published, nil when nothing is.
	population *checkPopulation
}

func newCheckFollower(c *checkConnection, connection checks.Connection, revision string, descriptor resourcev2.ResourceType, target resourcev2.ReadTarget) *checkFollower {
	ctx, cancel := context.WithCancel(c.ctx)
	return &checkFollower{
		conn: c, connection: connection, revision: revision, typ: descriptor.Type, target: target,
		identities: descriptor.Environment, history: ingestPolicyOf(descriptor.History),
		sensitive: descriptor.History != nil && descriptor.History.Sensitive,
		ctx:       ctx, cancel: cancel, done: make(chan struct{}), refused: atomic.Bool{},
		mu: sync.Mutex{}, rows: nil, attempt: "", reason: CheckCoverageWaiting, interest: nil, population: nil,
	}
}

// open opens the follower's interest in the session of its type.
func (f *checkFollower) open() (*sourceInterest, error) {
	interest, _, err := f.conn.host.ctrl.followSource(f.ctx, sourceFollow{
		pluginID: f.conn.key.pluginID, connection: f.conn.key.connection, typ: f.typ, target: f.target,
		revision: f.revision, updates: ingestUpdatesRequired,
	})
	return interest, err
}

// stop ends the follower and waits until it has.
func (f *checkFollower) stop() {
	f.cancel()
	<-f.done
}

// parked says the follower ended on a refusal and is to be replaced when the connection next decides.
func (f *checkFollower) parked() bool { return f.refused.Load() }

// checkCoverageOf is why a type could not be followed, or empty for a plan that the catalog outran.
func checkCoverageOf(err error) CheckCoverageReason {
	switch {
	case errors.Is(err, errIngestCatalogChanged):
		return ""
	case resourcev2.ErrorCode(err) == scopeCodeResourceLimit:
		return CheckCoverageOverLimit
	case errors.Is(err, errSourceReadDenied), sourceReadFailureCode(err) == errorCodeForbidden, checkRefused(err):
		return CheckCoverageDenied
	}
	return CheckCoverageUnavailable
}

// run follows the interest, and opens another when it is lost, until the follower is stopped or refused.
func (f *checkFollower) run(interest *sourceInterest) {
	h := f.conn.host
	defer close(f.done)
	backoff := graphIngestBackoffFloor
	for {
		var err error
		if interest == nil {
			interest, err = f.open()
		}
		if err == nil {
			err = f.read(interest, &backoff)
			f.setInterest(nil)
			h.ctrl.sources.releaseInterest(interest)
			interest = nil
		}
		if f.ctx.Err() != nil {
			return
		}
		f.lost()
		reason := checkCoverageOf(err)
		f.setReason(reason)
		if reason == "" || reason == CheckCoverageDenied || reason == CheckCoverageOverLimit {
			f.refused.Store(true)
			if reason == "" {
				f.conn.wake()
			}
			return
		}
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

// lost marks what was published stale: the source that told it is gone.
func (f *checkFollower) lost() {
	f.mu.Lock()
	published := f.population != nil
	f.rows, f.population = nil, nil
	f.mu.Unlock()
	if published {
		f.conn.host.feed.reset(f.connection, f.typ)
	}
}

// read reads the interest whenever it says something changed, and returns the error that ended it.
func (f *checkFollower) read(interest *sourceInterest, backoff *time.Duration) error {
	f.setInterest(interest)
	changed := interest.changes()
	ctx := invocation.HostContext(f.ctx)
	for {
		var pass checkPass
		err := interest.view(ctx, func(snapshot *sourceReadSnapshot) error {
			var passErr error
			pass, passErr = f.stage(ctx, snapshot)
			return passErr
		})
		switch {
		case errors.Is(err, errSourceReadResetRequired):
			f.lost()
			f.setReason(CheckCoverageIncomplete)
		case err != nil:
			return err
		default:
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
