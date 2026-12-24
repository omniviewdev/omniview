package viewdata

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

func personAudience() access.Audience {
	return access.AudienceOf(invocation.NewScope(invocation.KindWindow).Principal())
}

func graphKey(t *testing.T) Key {
	t.Helper()
	key, err := KeyOf(personAudience(), GraphBinding{Read: "find", Request: []byte(`{"target":{"pluginID":"acme","route":{"connection":"c1"}},"type":"widgets"}`)}, graphquery.DetailTrimmed)
	require.NoError(t, err)
	return key
}

// Each row of the table of the graph hub's words, with what a reader is told.
func TestStateOfGraphMapsWhatTheHubSaysOntoTheOneState(t *testing.T) {
	key := graphKey(t)
	readAt := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	settled := graphquery.Instant("1700000000000008")
	settledAt := time.UnixMicro(1700000000000008).UTC()
	skip := func(reason graphquery.SkipReason) graphquery.Coverage {
		return graphquery.Coverage{Skipped: []graphquery.Skipped{{Plugin: "acme", Connection: "c1", Reason: reason}}}
	}
	cases := []struct {
		name string
		in   GraphObservation
		want DataState
	}{
		{
			name: "nothing yet",
			in:   GraphObservation{},
			want: DataState{Phase: PhaseLoading, Freshness: FreshnessStale, Coverage: CoverageUnknown},
		},
		{
			name: "an answer that is complete and followed",
			in:   GraphObservation{Answered: true, Followed: true, Settled: settled, ReadAt: readAt},
			want: DataState{Phase: PhaseReady, Freshness: FreshnessLive, Coverage: CoverageComplete, AsOf: settledAt},
		},
		{
			name: "an answer that says no instant is dated by the read",
			in:   GraphObservation{Answered: true, Followed: true, ReadAt: readAt},
			want: DataState{Phase: PhaseReady, Freshness: FreshnessLive, Coverage: CoverageComplete, AsOf: readAt},
		},
		{
			name: "an answer that nothing follows is stale",
			in:   GraphObservation{Answered: true, Followed: false, ReadAt: readAt},
			want: DataState{Phase: PhaseReady, Freshness: FreshnessStale, Coverage: CoverageComplete, AsOf: readAt},
		},
		{
			name: "a window over its budget is told what is stale",
			in:   GraphObservation{Answered: true, Followed: true, Degraded: true, ReadAt: readAt},
			want: DataState{Phase: PhaseReady, Freshness: FreshnessStale, Coverage: CoverageComplete, AsOf: readAt},
		},
		{
			name: "the hub says the answer is partial",
			in:   GraphObservation{Answered: true, Followed: true, Coverage: graphquery.Coverage{Partial: true}, ReadAt: readAt},
			want: DataState{Phase: PhaseReady, Freshness: FreshnessLive, Coverage: CoveragePartial, AsOf: readAt},
		},
		{
			name: "a population that was not observed is a partial answer",
			in:   GraphObservation{Answered: true, Followed: true, Coverage: graphquery.Coverage{UnobservedTotal: 2}, ReadAt: readAt},
			want: DataState{Phase: PhaseReady, Freshness: FreshnessLive, Coverage: CoveragePartial, AsOf: readAt},
		},
		{
			name: "a connection that was not connected is a partial answer, still followed",
			in:   GraphObservation{Answered: true, Followed: true, Coverage: skip(graphquery.SkipNotConnected), ReadAt: readAt},
			want: DataState{Phase: PhaseReady, Freshness: FreshnessLive, Coverage: CoveragePartial, AsOf: readAt},
		},
		{
			name: "a connection that was never recorded wakes no watch: stale, and partial",
			in:   GraphObservation{Answered: true, Followed: true, Coverage: skip(graphquery.SkipNeverRecorded), ReadAt: readAt},
			want: DataState{Phase: PhaseReady, Freshness: FreshnessStale, Coverage: CoveragePartial, AsOf: readAt},
		},
		{
			name: "a connection the reader may not read cuts the answer by reach",
			in:   GraphObservation{Answered: true, Followed: true, Coverage: skip(graphquery.SkipNotPermitted), ReadAt: readAt},
			want: DataState{Phase: PhaseReady, Freshness: FreshnessLive, Coverage: CoveragePartial, Truncated: TruncationReach, AsOf: readAt},
		},
		{
			name: "a read that reaches before the history starts is cut by time",
			in:   GraphObservation{Answered: true, Followed: true, Coverage: graphquery.Coverage{BeforeHistoryStart: true}, ReadAt: readAt},
			want: DataState{Phase: PhaseReady, Freshness: FreshnessLive, Coverage: CoverageComplete, Truncated: TruncationTime, AsOf: readAt},
		},
		{
			name: "a cap on the answer is a limit",
			in:   GraphObservation{Answered: true, Followed: true, Truncation: graphquery.Truncation{Truncated: true, Causes: []graphquery.Cause{graphquery.CauseNodes}}, ReadAt: readAt},
			want: DataState{Phase: PhaseReady, Freshness: FreshnessLive, Coverage: CoverageComplete, Truncated: TruncationLimit, AsOf: readAt},
		},
		{
			name: "a bound on the work of the read is a budget, and outranks a limit",
			in: GraphObservation{
				Answered: true, Followed: true, Truncation: graphquery.Truncation{Truncated: true, Causes: []graphquery.Cause{graphquery.CauseRows, graphquery.CauseScan}}, ReadAt: readAt,
			},
			want: DataState{Phase: PhaseReady, Freshness: FreshnessLive, Coverage: CoverageComplete, Truncated: TruncationBudget, AsOf: readAt},
		},
		{
			name: "a history that cannot be served is an answer that says nothing of coverage and is never live",
			in:   GraphObservation{Answered: true, Followed: true, Unavailable: true, ReadAt: readAt},
			want: DataState{Phase: PhaseReady, Freshness: FreshnessStale, Coverage: CoverageUnknown, AsOf: readAt},
		},
		{
			name: "a subject that is gone is no failure",
			in:   GraphObservation{Answered: true, Followed: true, Code: "NOT_FOUND", ReadAt: readAt},
			want: DataState{Phase: PhaseNotFound, Freshness: FreshnessStale, Coverage: CoverageUnknown},
		},
		{
			name: "a refusal tells nothing of what it withholds, not even when it was read",
			in:   GraphObservation{Answered: true, Followed: true, Code: "FORBIDDEN", Reason: graphquery.ReadCatalog, ReadAt: readAt},
			want: DataState{
				Phase: PhaseDenied, Freshness: FreshnessStale, Coverage: CoverageUnknown, Error: &StateError{Code: "FORBIDDEN", Class: apperror.ClassDenied, Message: "Access to this data was refused."},
			},
		},
		{
			name: "an unknown reason never becomes window text, and the owner keeps its answer and time",
			in:   GraphObservation{Answered: true, Followed: true, Code: "UNAVAILABLE", Settled: settled, Reason: "untrusted provider detail"},
			want: DataState{
				Phase: PhaseUnavailable, Freshness: FreshnessStale, Coverage: CoverageUnknown, AsOf: settledAt,
				Error: &StateError{Code: "UNAVAILABLE", Class: apperror.ClassOffline, Message: "This data cannot be reached right now."},
			},
		},
		{
			name: "a busy read pool is distinct from a limit on the size of a result",
			in:   GraphObservation{Code: "RESOURCE_LIMIT", Reason: graphquery.ReadBusy},
			want: DataState{
				Phase: PhaseFailed, Freshness: FreshnessStale, Coverage: CoverageUnknown,
				Error: &StateError{Code: "RESOURCE_LIMIT", Class: apperror.ClassBusy, Message: "Too many graph requests are running. Retry in a moment.", Reason: "read_busy"},
			},
		},
		{
			name: "a kind outside the graph says so, though the read did not end as unavailable",
			in:   GraphObservation{Code: "UNSUPPORTED", Reason: graphquery.ReadOutsideGraph},
			want: DataState{
				Phase: PhaseFailed, Freshness: FreshnessStale, Coverage: CoverageUnknown,
				Error: &StateError{Code: "UNSUPPORTED", Class: apperror.ClassInvalid, Message: "Omniview has no live relationships for this kind.", Reason: "outside_graph"},
			},
		},
		{
			name: "any other code is a failure in the host's own words",
			in:   GraphObservation{Code: "RESOURCE_LIMIT"},
			want: DataState{
				Phase: PhaseFailed, Freshness: FreshnessStale, Coverage: CoverageUnknown, Error: &StateError{Code: "RESOURCE_LIMIT", Class: apperror.ClassInvalid, Message: "This data could not be read."},
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.want.Source = StateSource{Owner: OwnerGraph, Key: key.String()}
			assert.Equal(t, c.want, StateOfGraph(key, c.in))
		})
	}
}

// Whatever the hub says, a state that says complete is ready, has no error, and rests on an answer that said nothing of being partial; a state that says live rests on a watch that is
// held, a window within its budget and a history that is served and recorded; and only a failure carries an error. A coverage that is unknown is never one of the healthy words.
func TestStateOfGraphNeverReadsHealthyFromWhatTheHubDidNotSay(t *testing.T) {
	key := graphKey(t)
	for _, o := range graphObservations() {
		s := StateOfGraph(key, o)
		requireCompleteWasAnswered(t, s, o)
		requireLiveWasHeld(t, s, o)
		requireErrorOnlyOnFailure(t, s, o)
		require.Equal(t, key.String(), s.Source.Key)
		require.Equal(t, OwnerGraph, s.Source.Owner)
	}
}

// graphObservations is every combination of what the hub can say that the table reads: seven flags, three truncations, six skips and six codes.
func graphObservations() []GraphObservation {
	readAt := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	causes := [][]graphquery.Cause{nil, {graphquery.CauseNodes}, {graphquery.CauseScan}}
	skips := []graphquery.SkipReason{"", graphquery.SkipNotConnected, graphquery.SkipNeverRecorded, graphquery.SkipNotPermitted, graphquery.SkipNotObserved, graphquery.SkipCapped}
	codes := []string{"", "NOT_FOUND", "FORBIDDEN", "UNAVAILABLE", "INTERNAL", "SOMETHING_ELSE"}
	const flags = 1 << 6
	observations := make([]GraphObservation, 0, flags*len(causes)*len(skips)*len(codes))
	for n := range flags * len(causes) * len(skips) * len(codes) {
		bits, rest := n%flags, n/flags
		cause := causes[rest%len(causes)]
		rest /= len(causes)
		skip := skips[rest%len(skips)]
		code := codes[rest/len(skips)]
		o := GraphObservation{
			Answered: bits&1 != 0, Followed: bits&2 != 0, Degraded: bits&4 != 0, Unavailable: bits&8 != 0, Code: code, Settled: "", ReadAt: readAt,
			Coverage:   graphquery.Coverage{Partial: bits&16 != 0, BeforeHistoryStart: bits&32 != 0},
			Truncation: graphquery.Truncation{Truncated: cause != nil, Causes: cause},
		}
		if skip != "" {
			o.Coverage.Skipped = []graphquery.Skipped{{Plugin: "acme", Connection: "c1", Reason: skip}}
		}
		observations = append(observations, o)
	}
	return observations
}

// skipReasonOf is the reason of the one skip that graphObservations gives an observation, and nothing when it has none.
func skipReasonOf(o GraphObservation) graphquery.SkipReason {
	if len(o.Coverage.Skipped) == 0 {
		return ""
	}
	return o.Coverage.Skipped[0].Reason
}

// A state that says complete is ready, and a state that is ready rests on an answer without a code; a state that is not ready knows nothing of the coverage or of a cut.
func requireCompleteWasAnswered(t *testing.T, s DataState, o GraphObservation) {
	t.Helper()
	if s.Coverage == CoverageComplete {
		require.True(t, o.Answered && o.Code == "" && !o.Unavailable && !o.Coverage.Partial && skipReasonOf(o) == "", "%+v", o)
		require.Equal(t, PhaseReady, s.Phase, "%+v", o)
	}
	if s.Phase == PhaseReady {
		require.True(t, o.Answered && o.Code == "", "%+v", o)
		require.Nil(t, s.Error, "%+v", o)
		return
	}
	require.Equal(t, CoverageUnknown, s.Coverage, "no answer, no coverage: %+v", o)
	require.Equal(t, TruncationNone, s.Truncated, "%+v", o)
}

// A state that says live rests on a watch that is held, a window within its budget and a history that is served and recorded. The hub's answers are never paused: a panel that stays hidden
// has its view closed, so there is no reader left to say it to.
func requireLiveWasHeld(t *testing.T, s DataState, o GraphObservation) {
	t.Helper()
	held := o.Answered && o.Followed && !o.Degraded && !o.Unavailable && o.Code == "" && skipReasonOf(o) != graphquery.SkipNeverRecorded
	if s.Freshness == FreshnessLive {
		require.True(t, held, "%+v", o)
	}
	require.NotEqual(t, FreshnessPaused, s.Freshness, "%+v", o)
}

// Only a failure carries an error.
func requireErrorOnlyOnFailure(t *testing.T, s DataState, o GraphObservation) {
	t.Helper()
	carriesError := s.Phase == PhaseDenied || s.Phase == PhaseUnavailable || s.Phase == PhaseFailed
	require.Equal(t, carriesError, s.Error != nil, "%+v", o)
}

// The detail that a reader is told is part of the key: two readers of one audience that are told different amounts never share an upstream. The detail changes the key of a graph binding only,
// so no key of another source changes.
func TestTheDetailOfAGraphReadIsPartOfItsKey(t *testing.T) {
	audience := personAudience()
	binding := GraphBinding{Read: "find", Request: []byte(`{"target":{"pluginID":"acme","route":{"connection":"c1"}},"type":"widgets"}`)}
	trimmed, err := KeyOf(audience, binding, graphquery.DetailTrimmed)
	require.NoError(t, err)
	full, err := KeyOf(audience, binding, graphquery.DetailFull)
	require.NoError(t, err)

	assert.NotEqual(t, trimmed, full, "the host's own window and every other window of the person are two keys")
	assert.Equal(t, audience, full.Audience())
	assert.Contains(t, full.String(), "/full/", "the text of the key names the detail when it is not the least")
	assert.NotContains(t, trimmed.String(), "/full/")
	seen := map[Key]struct{}{}
	for _, key := range []Key{trimmed, full} {
		seen[key] = struct{}{}
	}
	assert.Len(t, seen, 2, "a key is comparable, and the same detail is the same key")

	other, err := KeyOf(access.AudienceOf(invocation.ForPlugin("acme").Principal()), binding, graphquery.DetailFull)
	require.NoError(t, err)
	assert.NotEqual(t, other, full, "an audience that is another never shares, whatever it is told")
}

// The request is read once: with the strictness and the integers of the key. A member that the hub's request lacks is refused, and an integer written as an exact exponent is read.
func TestTheRequestOfAGraphBindingIsReadAsTheKeyReadsIt(t *testing.T) {
	var request graphquery.NeighbourhoodRequest
	binding := GraphBinding{Read: "neighbourhood", Request: []byte(`{"target":{"pluginID":"acme","route":{"connection":"c1"}},"up":1e0,"down":2}`)}
	require.NoError(t, binding.DecodeRequest(&request))
	assert.Equal(t, 1, request.Up)
	assert.Equal(t, 2, request.Down)
	binding.Request = []byte(`{"target":{"pluginID":"acme","route":{"connection":"c1"}},"bogus":1}`)
	require.Error(t, binding.DecodeRequest(&request))
	binding.Request = []byte(`{"target":{"pluginID":"acme","route":{"connection":"c1"}},"up":1.5}`)
	require.Error(t, binding.DecodeRequest(&request), "an integer is exact")
}
