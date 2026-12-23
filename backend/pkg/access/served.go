package access

import (
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// LinkWalk extends a single read and shares the walk's catalog deadlines with the subsequent resource checks and stub lookups.
type LinkWalk struct {
	w walk
	// within, when set, holds what the walk adds by itself to what that principal may read too (see [LinkWalk.Within]).
	within *invocation.Principal
}

// Within holds the walk to what a second principal may read as well: a window that reads for a contributor adds no source of the host's that the contributor could not read.
func (l *LinkWalk) Within(principal invocation.Principal) { l.within = &principal }

// LinkWalk starts a walk for one call. It is used by one goroutine.
func (p *Policy) LinkWalk() *LinkWalk { return &LinkWalk{w: newWalk(p, 0), within: nil} }

// Extend widens the admitted reach to the indexed connections, then the host. A connection without recording can contribute only its explicitly live populations.
// Neither a refusal nor an unavailable connection spends a slot. The original reach and its first reader are unchanged.
// A non-nil keep checks every added reader before charging connection and population limits.
func (l *LinkWalk) Extend(ctx context.Context, request invocation.Request, base Reach, indexed []Key, recording func(string, string) bool, live func(Key) bool, keep func(Location) bool) (Reach, error) {
	w := &l.w
	permit, err := w.policy.ruleOf(request.Principal())
	if err != nil {
		return Reach{}, err
	}
	host := permit.host
	if l.within != nil {
		narrow, narrowErr := w.policy.ruleOf(*l.within)
		if narrowErr != nil {
			return Reach{}, narrowErr
		}
		host = host && narrow.host
	}
	*w = newWalk(w.policy, len(base.connections)+len(indexed)+1)
	w.keep = keep
	w.resume(base, live)
	for _, key := range indexed {
		if key == HostKey() || !permit.permits(key) || !request.PermitsConnection(ctx, key.Plugin, key.Connection) {
			continue
		}
		if err = ctx.Err(); err != nil {
			return Reach{}, err
		}
		w.list(key, true)
	}
	if host && w.policy.host != nil && base.asked(HostKey()) == nil {
		w.list(HostKey(), true)
	}
	for i := len(base.connections); i < len(w.connections); i++ {
		if err = l.read(ctx, &w.connections[i], recording, live); err != nil {
			return Reach{}, err
		}
	}
	return Reach{allow: w.allow, connections: w.connections, readers: w.readers, retryAt: w.retryAt, anchor: base.anchor, bound: base.bound}, ctx.Err()
}

// resume preserves the populations and budget consumed by the caller's original reach.
func (w *walk) resume(base Reach, live func(Key) bool) {
	w.connections = append(w.connections, base.connections...)
	w.readers, w.allow, w.retryAt = slices.Clone(base.readers), slices.Clone(base.allow), base.retryAt
	for _, reader := range base.readers {
		w.remember(reader.types)
		if reader.key != HostKey() {
			w.connected++
		}
	}
	for _, c := range base.connections {
		if c.Reason == Capped {
			w.capped = true
		}
		if c.Key != HostKey() && c.Reason == NeverRecorded && live(c.Key) {
			w.connected++
		}
	}
}

func (l *LinkWalk) read(ctx context.Context, c *Connection, recording func(string, string) bool, live func(Key) bool) error {
	w := &l.w
	if w.capped || c.Key == HostKey() {
		return w.read(ctx, c, "")
	}
	if !recording(c.Plugin, c.Connection) {
		c.Reason = NotObserved
		if live(c.Key) {
			c.Reason = NeverRecorded
		}
	} else if err := w.read(ctx, c, ""); err != nil {
		return err
	}
	if (c.Reason == NeverRecorded || c.Reason == NotPermitted) && live(c.Key) {
		c.Reason = NeverRecorded
		if w.connected >= MaxConnections {
			w.capped, c.Reason = true, Capped
		} else {
			w.connected++
		}
	}
	return nil
}

// Check runs a binding or admission check unless its connection stalled. False means that the check could not finish.
func (l *LinkWalk) Check(ctx context.Context, key Key, check func(context.Context)) bool {
	return l.w.probe(ctx, key, check)
}

// Stalled reports a timed-out catalog, including a connection still in backoff.
func (l *LinkWalk) Stalled(key Key) bool { return l.w.stalled[key] }

// ServedBy says which plugin serves a type in an environment, from every connection the host has open and not only from the ones a caller may read: it is how the hub names the plugin of the
// resource that a link reaches and that the caller may not read, so that the caller is told that something of that plugin and type is linked and nothing more (a stub).
//
// It answers a plugin and says nothing of a resource, a connection or a scope, and it is used for that and for nothing else: what a caller may read is [Policy.Reach]'s, and no rule of a caller,
// no switch of recording and no bound of a call narrows this answer, so a caller must never be given it for a type it asked about. The host's own source is no connection and is never one of the
// answers: what the host records of itself is not a plugin's, and a caller that may not read it is told nothing of it. It reports false for a type that no open connection observes in the
// environment, and for a call that ended.
func (l *LinkWalk) ServedBy(ctx context.Context, environment graphhistory.Environment, typ string) (string, bool) {
	keys := l.w.policy.sources.Connected()
	defer func(previous int) { l.w.expected = previous }(l.w.expected)
	l.w.expected = max(l.w.expected, len(keys))
	for _, key := range keys {
		observation, err := l.w.observe(ctx, key)
		if err != nil {
			if ctx.Err() != nil {
				return "", false
			}
			continue
		}
		for i := range observation.Types {
			if observation.Types[i].Type == typ && observation.Types[i].Environment == environment {
				return key.Plugin, true
			}
		}
	}
	return "", false
}
