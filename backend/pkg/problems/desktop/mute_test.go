package desktop_test

import (
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/problems/desktop"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// asked is a time as a question says it to a person.
func asked(at time.Time) string { return at.Local().Format("2 Jan 2006, 15:04 MST") }

// lostNode publishes a node with pods on it, and answers its row.
func (r *rig) lostNode(t *testing.T, pods int) desktop.Row {
	t.Helper()
	records, links := []problems.Record{failed("head", "node-7")}, []problems.Link{}
	for i := range pods {
		key := strconv.Itoa(i)
		records = append(records, failed(key, "web-"+key))
		links = append(links, problems.Link{To: problems.Ref{Source: demo(), Key: "f:" + key}, From: problems.Ref{Source: demo(), Key: "f:head"}, Kind: problems.LinkCauses})
	}
	r.registry.Publish(demo(), records, nil)
	r.registry.Link(demo(), links, nil)
	found, err := r.service.Search(t.Context(), `{"query":"node-7"}`)
	require.NoError(t, err)
	require.Len(t, found.Rows, 1)
	return found.Rows[0]
}

func (r *rig) snooze(t *testing.T, id, extra string) actions.HubCall {
	t.Helper()
	call, err := desktop.SnoozeEntry(r.service).Run.Prepare(t.Context(), []byte(`{"id":"`+id+`"`+extra+`}`))
	require.NoError(t, err)
	return call
}

func TestTheQuestionOfAGroupSaysHowManyAreHiddenWithItAndUntilWhen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		head := r.lostNode(t, 100)
		ends := time.Now().Add(time.Hour).Truncate(time.Second)
		until := ends.UTC().Format(time.RFC3339)
		call := r.snooze(t, head.ID, `,"until":"`+until+`"`)
		assert.Contains(t, call.Message, "this problem and the 100 problems under it are hidden until "+asked(ends)+", or until it gets worse")
		assert.Contains(t, string(call.Arguments), `"under":100`)
		require.NoError(t, call.Commit(t.Context()))

		open, err := r.service.Search(t.Context(), `{"fold":true,"causes":true,"query":"-is:snoozed"}`)
		require.NoError(t, err)
		assert.Empty(t, open.Rows)
		assert.Zero(t, open.Open)

		cause, err := r.service.Get(t.Context(), `{"id":"`+head.ID+`"}`)
		require.NoError(t, err)
		assert.Equal(t, 100, cause.Under, "its sheet says how many are hidden with it")
		assert.Equal(t, until, cause.SnoozedUntil.UTC().Format(time.RFC3339))
		muted, err := r.service.Search(t.Context(), `{"query":"is:snoozed web-7"}`)
		require.NoError(t, err)
		require.NotEmpty(t, muted.Rows)
		assert.Equal(t, until, muted.Rows[0].SnoozedUntil.UTC().Format(time.RFC3339))

		ending := r.snooze(t, head.ID, `,"clear":true`)
		assert.Contains(t, ending.Message, "and of the 100 problems under it ends now")
		require.NoError(t, ending.Commit(t.Context()))
		again, err := r.service.Search(t.Context(), `{"fold":true,"causes":true}`)
		require.NoError(t, err)
		require.Len(t, again.Rows, 1)
		assert.Equal(t, 100, again.Rows[0].Under)
	})
}

// A group that moved while the question stood open is not refused: what was asked about and says what it said is
// hidden, and what came since or says another thing is a row.
func TestAYesHidesOfAGroupWhatWasAskedAboutAndIsUnchanged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		head := r.lostNode(t, 3)
		call := r.snooze(t, head.ID, "")
		records := []problems.Record{failed("head", "node-7"), failed("0", "web-0"), failed("1", "web-1"), failed("2", "web-2"), failed("3", "web-3")}
		records[1].Title = "web-0 burns."
		records[2].Severity = severity.Fatal
		r.registry.Publish(demo(), records, nil)
		r.registry.Link(demo(), []problems.Link{
			{To: problems.Ref{Source: demo(), Key: "f:3"}, From: problems.Ref{Source: demo(), Key: "f:head"}, Kind: problems.LinkCauses},
			{To: problems.Ref{Source: demo(), Key: "f:0"}, From: problems.Ref{Source: demo(), Key: "f:head"}, Kind: problems.LinkCauses},
			{To: problems.Ref{Source: demo(), Key: "f:1"}, From: problems.Ref{Source: demo(), Key: "f:head"}, Kind: problems.LinkCauses},
			{To: problems.Ref{Source: demo(), Key: "f:2"}, From: problems.Ref{Source: demo(), Key: "f:head"}, Kind: problems.LinkCauses},
		}, nil)

		require.NoError(t, call.Commit(t.Context()))
		states := map[string]problems.State{}
		for _, record := range r.registry.Snapshot().Records {
			states[record.Key] = record.State
		}
		assert.Equal(t, map[string]problems.State{
			"f:head": problems.StateSnoozed, "f:2": problems.StateSnoozed,
			"f:0": problems.StateOpen, "f:1": problems.StateOpen, "f:3": problems.StateOpen,
		}, states)
	})
}

func TestPastTheMostThatOneSnoozeHidesTheCauseIsHiddenAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		head := r.lostNode(t, problems.MaxMuted+1)
		call := r.snooze(t, head.ID, "")
		assert.Contains(t, call.Message, "this one problem is hidden until what it says changes. The 1001 problems under it are not hidden.")
		require.NoError(t, call.Commit(t.Context()))

		snoozed := 0
		for _, record := range r.registry.Snapshot().Records {
			if record.State == problems.StateSnoozed {
				snoozed++
			}
		}
		assert.Equal(t, 1, snoozed)
	})
}

// What a person did and that failed is no sign of its cause: muting the cause keeps it.
func TestAFailedRunIsNotHiddenWithWhatItStandsUnder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		head := r.lostNode(t, 1)
		runs := problems.Source{Name: "actions"}
		r.registry.Publish(runs, []problems.Record{{Key: "run:1", Severity: severity.Error, Label: "Fix failed", Title: "Refused.", TargetName: "node-7"}}, nil)
		r.registry.Link(runs, []problems.Link{{To: problems.Ref{Source: runs, Key: "run:1"}, From: problems.Ref{Source: demo(), Key: "f:head"}, Kind: problems.LinkPartOf}}, nil)

		call := r.snooze(t, head.ID, "")
		assert.Contains(t, call.Message, "and the 1 problem under it is hidden")
		require.NoError(t, call.Commit(t.Context()))
		open, err := r.service.Search(t.Context(), `{"fold":true,"causes":true,"query":"-is:snoozed"}`)
		require.NoError(t, err)
		require.Len(t, open.Rows, 1)
		assert.Equal(t, "run:1", open.Rows[0].Key)
	})
}
