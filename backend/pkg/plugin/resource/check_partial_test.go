package resource

import (
	"maps"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// relist has the source of a type lose its place and list it again, over the stream the host opens for that: the named
// members, exhaustive or not.
func (r *checkRig) relist(t *testing.T, open scriptedSourceOpen, enumeration string, ids ...string) scriptedSourceOpen {
	t.Helper()
	sourceSend(open.stream, resourcev2.SourceFrame{Reset: &resourcev2.SourceReset{Reason: resourcev2.SourceResetContinuityLost}})
	open = r.open(t, "pods")
	observations := make([]resourcev2.SourceObservation, len(ids))
	for i, id := range ids {
		observations[i] = ingestObservation(open, id, "uid-"+id, map[string]resourcev2.Value{}, nil)
	}
	ingestSnapshot(open, enumeration, observations...)
	r.judge()
	return open
}

// standing is what is found, by the name of its object, with "stale" after one that is not confirmed and "badge" after one
// that its object shows.
func (r *checkRig) standing(typ string) map[string]string {
	out := map[string]string{}
	for f := range r.findings().All() {
		said := ""
		if f.IsStale() {
			said = "stale"
		}
		connection := checks.Connection{ID: f.Connection, Provider: f.Reference.Address.Provider}
		if subject, held := r.host.feed.lookup(connection, typ, f.Key); held && r.host.engine.OpenBadge(f.Connection, f.Key, f.Reference, subject.Version).Count > 0 {
			said += "badge"
		}
		out[f.Reference.Address.ID] = said
	}
	return out
}

func TestAPartOfATypeIsChecked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)

		rig.list(t, "pods", resourcev2.EnumerationPartial)

		require.Equal(t, map[string]string{"one": "badge"}, rig.standing("pods"))
		require.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageIncomplete}}, rig.coverage())
		f := rig.findings().At(0)
		err := rig.host.feed.Subjects(t.Context(), checks.Connection{ID: f.Connection, Provider: f.Reference.Address.Provider}, "pods", func([]checks.Subject) bool { return true })
		require.Error(t, err, "a part is not the objects of the type")
	})
}

// What changes under a part is judged, and a member that the source says left resolves nothing: of a part, absence says
// nothing.
func TestAChangeUnderAPartIsJudgedAndALeaveResolvesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		open := rig.list(t, "pods", resourcev2.EnumerationPartial)
		two := ingestObservation(open, "two", "uid-two", map[string]resourcev2.Value{}, nil)
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &two}}}})
		rig.judge()
		require.Equal(t, map[string]string{"one": "badge", "two": "badge"}, rig.standing("pods"))

		// A member that the source says was removed is gone, under a part too: replaced members leave nothing behind.
		gone := sourceTestRecord(open.request.Target, "one", "uid-1").Reference
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeRemove, Reference: &gone}}}})
		rig.judge()

		require.Equal(t, map[string]string{"two": "badge"}, rig.standing("pods"))
	})
}

func TestAPartShowsItsBadgeOnTheGraph(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		open := rig.list(t, "pods", resourcev2.EnumerationPartial)
		reference := sourceTestRecord(open.request.Target, "one", "uid-1").Reference
		address, err := resourcev2.AddressKey(reference.Address)
		require.NoError(t, err)

		badge := rig.host.badge(graphquery.Resource{
			PluginID: "p1", AddressKey: address,
			Subject: resourcev2.Subject{Route: resourcev2.AccessRoute{Connection: checkRigConnection}, Reference: &reference},
		})

		require.Equal(t, 1, badge.Count)
	})
}

// A part says nothing of what it does not hold, so a finding on such a subject is not judged to be gone. This holds
// while the follower has not yet said why the type is not proven.
func TestAJudgementOfAPartNeverSaysThatASubjectIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		open := rig.open(t, "pods")
		ingestSnapshot(open, resourcev2.EnumerationExhausted,
			ingestObservation(open, "one", "uid-one", map[string]resourcev2.Value{}, nil),
			ingestObservation(open, "two", "uid-two", map[string]resourcev2.Value{}, nil))
		rig.judge()
		rig.relist(t, open, resourcev2.EnumerationPartial, "one")
		follower, _ := rig.host.follower(checkRigKey(), "pods")
		follower.mu.Lock()
		follower.reason = ""
		follower.mu.Unlock()
		var two string
		for f := range rig.findings().All() {
			if f.Reference.Address.ID == "two" {
				two = f.ID
			}
		}

		judged := rig.judgeFinding(t, two)

		requireUnproven(t, judged, checks.JudgeReason(CheckCoverageIncomplete))
	})
}

// A source that relisted between two reads can give a part where the whole list is still published.
func TestAPartThatFollowsAWholeListDirectlyIsToldThoughNothingChanged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		f, _ := rig.host.follower(checkRigKey(), "pods")
		found := rig.findings().At(0)

		f.publish(checkPass{part: true, whole: true, rows: maps.Clone(f.rows), reason: CheckCoverageIncomplete})
		rig.judge()

		err := rig.host.feed.Subjects(t.Context(), checks.Connection{ID: found.Connection, Provider: found.Reference.Address.Provider}, "pods", func([]checks.Subject) bool { return true })
		require.ErrorIs(t, err, checks.ErrPartial)
	})
}

// A read may find the whole list with the part still published, when the source relisted between two reads. What that
// list does not name is gone, also what the part held no row of.
func TestAWholeListThatFollowsAPartDirectlyIsAWholeList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		open := rig.open(t, "pods")
		ingestSnapshot(open, resourcev2.EnumerationExhausted,
			ingestObservation(open, "one", "uid-one", map[string]resourcev2.Value{}, nil),
			ingestObservation(open, "two", "uid-two", map[string]resourcev2.Value{}, nil))
		rig.judge()
		rig.relist(t, open, resourcev2.EnumerationPartial, "one")
		f, _ := rig.host.follower(checkRigKey(), "pods")
		require.NotNil(t, f)

		f.publish(checkPass{complete: true, whole: true, rows: map[string]checkRow{}})
		rig.judge()

		require.Empty(t, rig.standing("pods"))
	})
}

func TestAnObservationThatJoinsAPartHearsThatItIsAPart(t *testing.T) {
	c := checks.Connection{ID: "route", Provider: "provider"}
	f := newCheckFeed()
	first := new(feedTestSink)
	observeFeedTest(t, f, c, []string{"*"}, first)
	writer := feedWriter(f, c, feedTestType)
	writer.partial([]checks.Subject{feedTestSubject(c, "a", 1)})
	second := new(feedTestSink)
	observeFeedTest(t, f, c, []string{"*"}, second)

	first.want(t, "part group/item a:1")
	second.want(t, "part group/item a:1")
}

func TestWhatAPartDoesNotListStaysUnconfirmedUntilAWholeListSaysItIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		open := rig.open(t, "pods")
		ingestSnapshot(open, resourcev2.EnumerationExhausted,
			ingestObservation(open, "one", "uid-one", map[string]resourcev2.Value{}, nil),
			ingestObservation(open, "two", "uid-two", map[string]resourcev2.Value{}, nil))
		rig.judge()

		open = rig.relist(t, open, resourcev2.EnumerationPartial, "one")
		require.Equal(t, map[string]string{"one": "badge", "two": "stale"}, rig.standing("pods"))
		require.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageIncomplete}}, rig.coverage())

		rig.relist(t, open, resourcev2.EnumerationExhausted, "one")
		require.Equal(t, map[string]string{"one": "badge"}, rig.standing("pods"))
		require.Empty(t, rig.coverage())
	})
}

// A part that is read again whole without a member it named says nothing of why it left, so that member's finding stays,
// unconfirmed.
func TestAMemberThatAWholeReadOfAPartNoLongerNamesStaysUnconfirmed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		open := rig.open(t, "pods")
		ingestSnapshot(open, resourcev2.EnumerationPartial,
			ingestObservation(open, "one", "uid-one", map[string]resourcev2.Value{}, nil),
			ingestObservation(open, "two", "uid-two", map[string]resourcev2.Value{}, nil))
		rig.judge()
		require.Equal(t, map[string]string{"one": "badge", "two": "badge"}, rig.standing("pods"))
		f, _ := rig.host.follower(checkRigKey(), "pods")
		rows := maps.Clone(f.rows)
		for address, row := range rows {
			if row.subject.Reference.Address.ID == "two" {
				delete(rows, address)
			}
		}

		f.publish(checkPass{part: true, whole: true, rows: rows, reason: CheckCoverageIncomplete})
		rig.judge()

		require.Equal(t, map[string]string{"one": "badge", "two": "stale"}, rig.standing("pods"))
	})
}

// A follower that is busy while its source loses its place and lists a part again reads both as one change: a member
// that the new part does not name cannot be told from the changes, so the part is read again whole.
func TestAMemberThatIsStaledBetweenTwoReadsOfAPartStaysUnconfirmed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		open := rig.open(t, "pods")
		ingestSnapshot(open, resourcev2.EnumerationPartial,
			ingestObservation(open, "one", "uid-one", map[string]resourcev2.Value{}, nil),
			ingestObservation(open, "two", "uid-two", map[string]resourcev2.Value{}, nil))
		rig.judge()
		// The follower is held where it says that a badge changed, at the end of the publication of a change.
		var armed atomic.Bool
		held := make(chan struct{})
		defer rig.host.OnChange(func(string, string) {
			if armed.CompareAndSwap(true, false) {
				<-held
			}
		})()
		armed.Store(true)
		changed := ingestObservation(open, "one", "uid-one", map[string]resourcev2.Value{}, map[string]string{"app": "web"})
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &changed}}}})
		synctest.Wait()
		require.False(t, armed.Load(), "the follower is held")

		rig.relist(t, open, resourcev2.EnumerationPartial, "one")
		close(held)
		rig.judge()

		require.Equal(t, map[string]string{"one": "badge", "two": "stale"}, rig.standing("pods"))
		require.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageIncomplete}}, rig.coverage())
	})
}
