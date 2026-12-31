package actions

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/runs"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A refusal says that the object was not made. What was seen before it was seen.
func TestARefusalKeepsWhatWasSeen(t *testing.T) {
	refusal := resourcev2.RunAnswer{Refused: &resourcev2.Refusal{Reason: resourcev2.Reason{Code: "INVALID_INPUT"}}}
	for known, want := range map[resourcev2.Effect]resourcev2.Effect{
		resourcev2.EffectSome: resourcev2.EffectSome, resourcev2.EffectAll: resourcev2.EffectAll,
		resourcev2.EffectUnknown: resourcev2.EffectNone, resourcev2.EffectNone: resourcev2.EffectNone,
	} {
		f := runs.File{Lane: runs.LaneWrite, Open: true, Effect: string(known), Objects: []resourcev2.RunObject{{Label: "Snapshot", Change: "created"}}}
		lay(&f, refusal, time.UnixMilli(1000))
		require.Equal(t, "refused", f.Outcome)
		require.Equal(t, string(want), f.Effect)
		require.Len(t, f.Objects, 1)
	}
}

func TestTheNextQuestionWarnsOfARefusedOneThatWasSeen(t *testing.T) {
	for effect, warns := range map[resourcev2.Effect]bool{resourcev2.EffectSome: true, resourcev2.EffectAll: true, resourcev2.EffectNone: false, resourcev2.EffectUnknown: false} {
		require.Equal(t, warns, canStillExist(runs.File{Outcome: string(resourcev2.Refused), Effect: string(effect)}), effect)
	}
	seen := runs.File{Outcome: string(resourcev2.Refused), Effect: string(resourcev2.EffectNone), Objects: []resourcev2.RunObject{{Label: "Snapshot", Change: "created"}}}
	require.True(t, canStillExist(seen), "its line says that part of it was seen")
}

// Four looks that cannot tell, in at least two minutes: neither of the two ends a run alone.
func TestLooksThatCannotTellEndARun(t *testing.T) {
	cannot := resourcev2.RunAnswer{Report: new(resourcev2.CannotTell())}
	began := time.UnixMilli(1000)
	looked := func(at ...time.Duration) runs.File {
		f := runs.File{Lane: runs.LaneWrite, Open: true, Effect: string(resourcev2.EffectUnknown)}
		for _, after := range at {
			lay(&f, cannot, began.Add(after))
		}
		return f
	}
	require.True(t, looked(0, time.Second, 2*time.Second, 3*time.Second, 4*time.Second).Open)
	require.True(t, looked(0, time.Minute, time.Hour).Open)
	require.True(t, looked(0, time.Second, 2*time.Second, 119*time.Second).Open)
	ended := looked(0, time.Second, 2*time.Second, 2*time.Minute)
	require.False(t, ended.Open)
	require.Equal(t, "unknown", ended.Outcome)
	require.Equal(t, runs.EndedByHost, ended.EndedBy)
}
