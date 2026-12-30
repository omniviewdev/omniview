package resource

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// The proof of signals in checks is of the resource_test package, which may hold the window service of checks: it
// stands on this package and is stood on by none of its tests. This is what it drives: the check host over a fixture
// plugin, with a fake source of signals behind the signals hub.

// SignalProof is that host and its source.
type SignalProof struct {
	rig   *signalRig
	heard *proofSink
}

// proofSink keeps the transitions of findings.
type proofSink struct {
	mu    sync.Mutex
	kinds []checks.TransitionKind
}

func (h *proofSink) Transition(_ context.Context, transition checks.Transition) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.kinds = append(h.kinds, transition.Kind)
}

func (*proofSink) Quarantined(context.Context, checks.Quarantine) {}
func (*proofSink) Released(context.Context, checks.Release)       {}

// NewSignalProof is a host whose plugin p1 has the checks, and reads signals of its own.
func NewSignalProof(t *testing.T, running []check.Check) SignalProof {
	t.Helper()
	sink := new(proofSink)
	rig := newSignalRig(t, func(o *signalRigOptions) { o.sinks = []checks.FindingSink{sink} })
	require.Empty(t, rig.host.Engine().LoadPacks("p1", []check.Pack{{Schema: check.PackSchema, Checks: running}}))
	return SignalProof{rig: rig, heard: sink}
}

// Host is the check host.
func (p SignalProof) Host() *CheckHost { return p.rig.host }

// Run connects the plugin's connection and lists one pod, whose CPU is high.
func (p SignalProof) Run(t *testing.T) { p.rig.run(t) }

// Pass lets time go by.
func (p SignalProof) Pass(d time.Duration) { p.rig.pass(d) }

// Restarted has the source say that the pod restarted five times, for the reason, and that it is up to date.
func (p SignalProof) Restarted(t *testing.T, reason string) { p.rig.restarted(t, reason) }

// Fails makes the source of signals answer nothing: its reads fail, its session ends and no other opens.
func (p SignalProof) Fails(t *testing.T) {
	t.Helper()
	down := func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
		return signals.QueryResponse{}, errors.New("the source is down")
	}
	p.rig.answer.Store(&down)
	p.rig.source.OnOpen(func(context.Context, *hubtest.Session) error { return errors.New("the source is down") })
	session := p.rig.session(t)
	var ended signals.SessionEvent
	ended.Kind, ended.Cause = signals.SessionEnded, signals.EndFailed
	require.NoError(t, session.Sink.Report(session.Context, ended))
}

// Returns has the source answer again: a low CPU, and no event since it returned.
func (p SignalProof) Returns(t *testing.T) {
	t.Helper()
	low := seriesValued(0.1)
	p.rig.answer.Store(&low)
	p.rig.source.OnOpen(nil)
	opened := len(p.rig.source.Sessions())
	p.rig.pass(2 * time.Minute)
	sessions := p.rig.source.Sessions()
	require.Greater(t, len(sessions), opened, "no session once the source is back")
	session := sessions[len(sessions)-1]
	var ready signals.SessionEvent
	ready.Kind = signals.SessionReady
	require.NoError(t, session.Sink.Report(session.Context, ready))
	p.rig.pass(2 * time.Minute)
}

// Crashes stops the plugin as a crash does: its connections go with it.
func (p SignalProof) Crashes(t *testing.T) {
	t.Helper()
	require.NoError(t, p.rig.ctrl.OnPluginStop("p1", config.PluginMeta{}))
	p.rig.judge()
}

// Heard are the kinds of the transitions of findings so far.
func (p SignalProof) Heard() []checks.TransitionKind {
	p.heard.mu.Lock()
	defer p.heard.mu.Unlock()
	return append([]checks.TransitionKind(nil), p.heard.kinds...)
}
