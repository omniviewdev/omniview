package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
)

// A contribution's read through `PluginGraphService.Contribution`: the caller names the subject of a page, and is answered what of its own plugin's resources the subject is linked to.

// contribution is what a plugin that contributes to the page of a resource is asked of it.
func contribution(subject graphquery.Target, plugin string) (PluginGraphCaller, graphquery.ContributionRequest) {
	return PluginGraphCaller{Plugin: plugin, Subject: &subject}, graphquery.ContributionRequest{Asks: []graphquery.LinkedAsk{{ID: "pods", Kinds: []string{"pods"}}}}
}

func TestPluginGraphContributionIsLinkedFromTheSubjectOfThePage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, own, reads := pluginGraphRig(t)

		caller, request := contribution(reads.busy, "p1")
		got, err := reads.service.Contribution(own.ctx, caller, request)
		require.NoError(t, err)
		require.Len(t, got.Asks, 1)
		assert.Equal(t, graphquery.LinkedYes, got.Asks[0].Linked)
		require.Len(t, got.Asks[0].Nodes, 1, "the pod that the key links, which a page of the plugin is not told of")
		linked := got.Asks[0].Nodes[0].Resource
		assert.Equal(t, "quiet", linked.Route.Connection)
		assert.NotEmpty(t, linked.Handle, "a row carries the handle that opens it")
		require.Len(t, got.Asks[0].Edges, 1)
		assert.NotNil(t, got.Asks[0].Edges[0].Via, "and says what joined it")
		assert.Empty(t, got.Asks[0].Edges[0].Attributes)

		// Another plugin's subject: the contributor is told of its own plugin's resources, of which there are none.
		caller, request = contribution(reads.busy, "p2")
		got, err = reads.service.Contribution(own.ctx, caller, request)
		require.NoError(t, err)
		assert.NotEqual(t, graphquery.LinkedYes, got.Asks[0].Linked)
		assert.Empty(t, got.Asks[0].Nodes)
	})
}

func TestPluginGraphContributionIsRefusedBeforeAnythingIsRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, own, reads := pluginGraphRig(t)
		before := rig.admittedReads()

		caller, request := contribution(reads.busy, "p1")
		_, err := reads.service.Contribution(rig.reader(11).ctx, caller, request)
		assert.Equal(t, "FORBIDDEN", classOf(err), "not the person's own window: %v", err)

		caller, request = contribution(reads.busy, "ghost")
		_, err = reads.service.Contribution(own.ctx, caller, request)
		assert.Equal(t, "FORBIDDEN", classOf(err), "a plugin that shows no page: %v", err)

		connection := reads.busy
		connection.Reference = nil
		caller, request = contribution(connection, "p1")
		_, err = reads.service.Contribution(own.ctx, caller, request)
		assert.Equal(t, "INVALID_REQUEST", classOf(err), "a subject is a resource: %v", err)

		assert.Equal(t, before, rig.admittedReads(), "nothing was admitted")
	})
}

func TestPluginGraphContributionAnswersThePersonsOwnWindowAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, own, reads := pluginGraphRig(t)
		before := rig.admittedReads()
		// The same window, authenticated as before, in a host that does not count it among its own: a remote or a browser window.
		reads.queries.realm = nil

		caller, request := contribution(reads.busy, "p1")
		_, err := reads.service.Contribution(own.ctx, caller, request)

		assert.Equal(t, "FORBIDDEN", classOf(err), "%v", err)
		assert.Equal(t, before, rig.admittedReads(), "nothing was admitted")
	})
}

func TestPluginGraphContributionFailsForAnotherIncarnationOfTheSubject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, own, reads := pluginGraphRig(t)
		subject := reads.busy
		reference := *subject.Reference
		replaced := "uid-another-object"
		reference.Incarnation = &replaced
		subject.Reference = &reference

		caller, request := contribution(subject, "p1")
		_, err := reads.service.Contribution(own.ctx, caller, request)

		assert.Equal(t, "NOT_FOUND", classOf(err), "%v", err)
	})
}

// The read takes a while: what was joined is admitted again before it goes out, and an answer with an end that is refused by then says nothing.
func TestPluginGraphContributionIsConfirmedBeforeItGoesOut(t *testing.T) {
	// The read with the host refusing the far end's connection from its admission number refused+1 on, and how many admissions of that connection it made.
	read := func(t *testing.T, refused int) (graphquery.Contribution, int) {
		var got graphquery.Contribution
		admissions := 0
		synctest.Test(t, func(t *testing.T) {
			rig, own, reads := pluginGraphRig(t)
			quiet := [2]string{graphquery.OperationLinked, "quiet"}
			rig.mu.Lock()
			before := rig.connectionCalls[quiet]
			gate := make(chan struct{})
			rig.holds[graphquery.OperationLinked] = gate
			rig.mu.Unlock()
			caller, request := contribution(reads.busy, "p1")
			var readErr error
			done := make(chan struct{})
			go func() {
				defer close(done)
				got, readErr = reads.service.Contribution(own.ctx, caller, request)
			}()

			// Every admission of a read waits here: the one that waits was already decided, and the next one is not yet.
			for finished := false; !finished; {
				synctest.Wait()
				select {
				case <-done:
					finished = true
				default:
					rig.mu.Lock()
					admissions = rig.connectionCalls[quiet] - before
					if refused > 0 && admissions >= refused {
						rig.refusedConnection = "quiet"
					}
					rig.mu.Unlock()
					gate <- struct{}{}
				}
			}

			require.NoError(t, readErr)
		})
		return got, admissions
	}

	whole, total := read(t, 0)
	require.Equal(t, graphquery.LinkedYes, whole.Asks[0].Linked)
	require.Greater(t, total, 1)
	for refused := 1; refused < total; refused++ {
		got, _ := read(t, refused)
		assert.NotEqual(t, graphquery.LinkedYes, got.Asks[0].Linked, "refused after admission %d of %d", refused, total)
		assert.Empty(t, got.Asks[0].Nodes, "refused after admission %d of %d", refused, total)
	}
}
