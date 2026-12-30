package graphquery

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
)

// liveDependents is a live graph that answers an exact zero, and counts how often it was asked.
type liveDependents struct {
	Live
	asked atomic.Int32
}

func (l *liveDependents) Dependents(context.Context, LiveRequest, []string, []string) (Dependents, error) {
	l.asked.Add(1)
	return Dependents{Total: &Count{N: 0}, ByType: []TypeCount{}}, nil
}

// A read that takes the recorded history alone never reads a connection live. Where the history holds nothing of the connection, whatever the reason, the answer is the one for a connection with
// no history, whole; and a read that does not ask for it is answered by the live graph, which here says none.
func TestRecordedOnlyDependentsNeverFallBackToTheLiveGraph(t *testing.T) {
	var answers = map[string]error{}
	for name, off := range recordingOff() {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, false)
			live := &liveDependents{}
			f.withLive(live, nil)
			off(f)

			_, err := f.hub.Dependents(f.ctx, f.principal, DependentsRequest{Target: f.node()}, WithRecordedOnly())

			require.Error(t, err)
			assert.Zero(t, live.asked.Load(), "the live graph is not asked")
			answers[name] = err

			fallback, err := f.hub.Dependents(f.ctx, f.principal, DependentsRequest{Target: f.node()})
			require.NoError(t, err, "without the option the same call is answered live, and says none")
			assert.Equal(t, &Count{N: 0}, fallback.Total)
			assert.Equal(t, int32(1), live.asked.Load())
		})
	}
	var first error
	for name, err := range answers {
		if first == nil {
			first = err
			continue
		}
		assert.Equal(t, first.Error(), err.Error(), "%s: no reason is told apart from another", name)
	}
}

// A connection that the caller may not read is answered as one that was never recorded, with and without the option, whole.
func TestRecordedOnlyDependentsOfAConnectionOutsideTheReachAreAnsweredAsOneWithNoHistory(t *testing.T) {
	outside, none := newFixture(t, false), newFixture(t, false)
	outside.withLive(&liveDependents{}, nil)
	none.withLive(&liveDependents{}, nil)
	outside.allow = nil
	outside.unobserved = nil
	none.gate.set(func(g *scriptedGate) { g.disabled = true })

	_, hidden := outside.hub.Dependents(outside.ctx, outside.principal, DependentsRequest{Target: outside.node()}, WithRecordedOnly())
	_, absent := none.hub.Dependents(none.ctx, none.principal, DependentsRequest{Target: none.node()}, WithRecordedOnly())

	require.Error(t, hidden)
	require.Error(t, absent)
	assert.Equal(t, absent.Error(), hidden.Error())
	assert.Equal(t, codeOf(absent), codeOf(hidden))
}

// A count of the record names the types that can hold a dependent and that the connection is not reading: it is not a whole count, so the answer is partial and says which.
func TestDependentsNameTheHolderTypesTheConnectionDoesNotRead(t *testing.T) {
	f := newFixture(t, false)
	f.unobserved = []access.Unobserved{{Type: "secrets", Reason: access.Refused}, {Type: "events", Reason: access.Pending}, {Type: "configmaps", Reason: access.Pending}}
	holders := &scriptedHolders{holders: map[string][]string{"nodes": {"events", "pods", "secrets"}}}
	f.withLive(nil, holders)

	got, err := f.hub.Dependents(f.ctx, f.principal, DependentsRequest{Target: f.node()})

	require.NoError(t, err)
	assert.Equal(t, &Count{N: 2}, got.Total, "what was read is counted")
	assert.True(t, got.Coverage.Partial, "and the count is not a whole one")
	assert.Equal(t, []Unread{{Connection: "c1", Type: "events", Reason: UnreadPending}, {Connection: "c1", Type: "secrets", Reason: UnreadRefused}}, got.Coverage.Unread,
		"pods are read, and configmaps cannot hold a dependent of a node")
	require.NotEmpty(t, holders.asked)
	assert.Equal(t, "kubernetes/c1/nodes/uses,runs_on,backed_by,authenticates_with,manages,owns", holders.asked[0], "the first hop asks what can hold a dependent of the node")
}

func TestDependentsSayNothingOfTypesWhenAllAreRead(t *testing.T) {
	f := newFixture(t, false)
	f.withLive(nil, &scriptedHolders{holders: map[string][]string{"nodes": {"pods"}}})

	got, err := f.hub.Dependents(f.ctx, f.principal, DependentsRequest{Target: f.node()})

	require.NoError(t, err)
	assert.Empty(t, got.Coverage.Unread)
	assert.False(t, got.Coverage.Partial)
}

// The walk of a count reaches more than the types that hold a relationship into the target: it follows the dependents of dependents, to the depth that was asked. A type that holds a
// relationship into a holder, and that the connection does not read, is missing from the count as a direct holder is.
func TestDependentsNameAHolderTypeOfTheSecondHopThatTheConnectionDoesNotRead(t *testing.T) {
	f := newFixture(t, false)
	f.unobserved = []access.Unobserved{{Type: "events", Reason: access.Pending}}
	holders := &scriptedHolders{holders: map[string][]string{"nodes": {"pods"}, "pods": {"events"}}}
	f.withLive(nil, holders)

	got, err := f.hub.Dependents(f.ctx, f.principal, DependentsRequest{Target: f.node()})

	require.NoError(t, err)
	assert.True(t, got.Coverage.Partial, "events can hold a dependent of a pod, which depends on the node")
	assert.Equal(t, []Unread{{Connection: "c1", Type: "events", Reason: UnreadPending}}, got.Coverage.Unread)

	shallow, err := f.hub.Dependents(f.ctx, f.principal, DependentsRequest{Target: f.node(), Depth: 1})
	require.NoError(t, err)
	assert.False(t, shallow.Coverage.Partial, "a walk of one hop does not reach what the second hop holds")
	assert.Empty(t, shallow.Coverage.Unread)
}
