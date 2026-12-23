package resource

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type wakeRig struct {
	*checkRig
	woken    atomic.Int32
	open     scriptedSourceOpen
	resource graphquery.Resource
	follower *checkFollower
	address  string
}

// newWakeRig lists two members that have a finding each, and drains the wake that follows a finding.
func newWakeRig(t *testing.T) *wakeRig {
	t.Helper()
	r := new(wakeRig)
	r.checkRig = newCheckRigWith(t, func(string, string) { r.woken.Add(1) })
	loadIngestCheck(t, r.host.Engine(), "p1", "p1", "pods")
	r.start(t, "p1", checkRigConnection)
	r.open = r.checkRig.open(t, "pods")
	ingestSnapshot(r.open, resourcev2.EnumerationExhausted,
		ingestObservation(r.open, "one", "uid-1", map[string]resourcev2.Value{}, nil),
		ingestObservation(r.open, "two", "uid-2", map[string]resourcev2.Value{}, nil))
	r.judge()
	r.change("two", "uid-2", "first")

	reference := sourceTestRecord(r.open.request.Target, "one", "uid-1").Reference
	address, err := resourcev2.AddressKey(reference.Address)
	require.NoError(t, err)
	r.address = address
	r.resource = graphquery.Resource{
		PluginID: "p1", AddressKey: address,
		Subject: resourcev2.Subject{Route: resourcev2.AccessRoute{Connection: checkRigConnection}, Reference: &reference},
	}
	r.follower, _ = r.host.follower(checkRigKey(), "pods")
	require.Equal(t, 1, r.host.badge(r.resource).Count)
	return r
}

// change moves the receipt of a member and nothing that is judged.
func (r *wakeRig) change(id, incarnation, body string) {
	ingestChanged(r.open, ingestObservation(r.open, id, incarnation, map[string]resourcev2.Value{"other": {Kind: "string", String: body}}, nil))
	r.judge()
}

// receipt replaces the published receipt of the member, and answers the one that was.
func (r *wakeRig) receipt(receipt string) string {
	r.follower.mu.Lock()
	defer r.follower.mu.Unlock()
	row := r.follower.rows[r.address]
	before := row.receipt
	row.receipt = receipt
	r.follower.rows[r.address] = row
	return before
}

func TestAChangeThatNobodyReadBetweenWakesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newWakeRig(t)
		before := r.woken.Load()

		r.change("one", "uid-1", "second")

		require.Equal(t, before, r.woken.Load())
	})
}

func TestAPublicationWakesForABadgeThatWasWithheld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newWakeRig(t)
		r.receipt("superseded")
		require.Zero(t, r.host.badge(r.resource).Count)
		before := r.woken.Load()

		// Any publication of the follower: the reader is told to read again.
		r.change("two", "uid-2", "second")

		require.Greater(t, r.woken.Load(), before)
		before = r.woken.Load()
		r.change("two", "uid-2", "third")
		require.Equal(t, before, r.woken.Load(), "it is told once")
	})
}

// whenAsked runs do the first time the context is asked whether it ended.
type whenAsked struct {
	context.Context
	do atomic.Pointer[func()]
}

func (c *whenAsked) Err() error {
	if do := c.do.Swap(nil); do != nil {
		(*do)()
	}
	return c.Context.Err()
}

// Publications that end during every read leave the badge withheld: the next one wakes for it.
func TestABadgeWithheldThroughEveryReadIsWokenForByTheNextPublication(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newWakeRig(t)
		current := r.receipt("superseded")
		follower := r.follower.ctx
		asked := &whenAsked{Context: follower}
		var published func()
		published = func() {
			r.follower.mu.Lock()
			r.follower.published++
			r.follower.mu.Unlock()
			asked.do.Store(&published)
		}
		asked.do.Store(&published)
		r.follower.ctx = asked
		require.Zero(t, r.host.badge(r.resource).Count)
		r.follower.ctx = follower
		r.receipt(current)
		before := r.woken.Load()

		r.change("two", "uid-2", "second")

		require.Greater(t, r.woken.Load(), before)
	})
}

// A publication that ended while the badge was read has woken nobody for it: the badge is read again.
func TestABadgeIsReadAgainAfterAPublicationThatEndedMeanwhile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newWakeRig(t)
		current := r.receipt("superseded")
		asked := &whenAsked{Context: r.follower.ctx}
		published := func() {
			r.receipt(current)
			r.follower.mu.Lock()
			defer r.follower.mu.Unlock()
			r.follower.published++
		}
		asked.do.Store(&published)
		before := r.follower.ctx
		r.follower.ctx = asked

		badge := r.host.badge(r.resource)

		r.follower.ctx = before
		require.Equal(t, 1, badge.Count)
	})
}
