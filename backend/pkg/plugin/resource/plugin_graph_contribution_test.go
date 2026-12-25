package resource

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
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

// indexPod tells the live index of the pod of a connection again, ahead of anything that records it: as another incarnation, with the value it has.
func indexPod(rig *graphArmRig, connection, incarnation string) {
	key := graphhistory.Key{Kind: link.KindAWSVPCID, Value: "vpc-1", Relationship: ""}
	if connection == "busy" {
		key.Relationship = "uses"
	}
	indexMember(rig, connection, "pod-"+connection, incarnation, key)
}

func indexMember(rig *graphArmRig, connection, name, incarnation string, key graphhistory.Key) {
	rig.ingest.linkIndex.index.Load().Update(
		graphextract.KeySource{Plugin: "p1", Connection: connection, Type: "pods", Session: 1, Polled: false}, "",
		[]graphextract.KeyMember{{Scope: "", Name: name, Incarnation: incarnation, Keys: []graphhistory.Key{key}}}, nil)
}

// The index is told of a replaced object before the history records it: the answer is of the object that the index holds.
func TestPluginGraphContributionIsOfTheIncarnationsThatTheIndexHolds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, own, reads := pluginGraphRig(t)
		indexPod(rig, "quiet", "uid-next")

		caller, request := contribution(reads.busy, "p1")
		got, err := reads.service.Contribution(own.ctx, caller, request)
		require.NoError(t, err)
		require.Len(t, got.Asks[0].Nodes, 1)
		require.NotNil(t, got.Asks[0].Nodes[0].Resource.Reference.Incarnation)
		assert.Equal(t, "uid-next", *got.Asks[0].Nodes[0].Resource.Reference.Incarnation)

		indexPod(rig, "busy", "uid-next")
		_, err = reads.service.Contribution(own.ctx, caller, request)
		assert.Equal(t, "NOT_FOUND", classOf(err), "the subject that the page names was replaced: %v", err)
	})
}

// What an answer was joined from may change while the host checks it: it is joined once more, and says nothing when it changes again.
func TestPluginGraphContributionIsOfOneStateOfWhatItRestsOn(t *testing.T) {
	// The read with a change made while the gate holds one of its admissions, and how many the gate held.
	read := func(t *testing.T, change func(rig *graphArmRig, held int)) (graphquery.Contribution, int, error) {
		var got graphquery.Contribution
		var readErr error
		held := 0
		synctest.Test(t, func(t *testing.T) {
			rig, own, reads := pluginGraphRig(t)
			gate := make(chan struct{})
			rig.mu.Lock()
			rig.holds[graphquery.OperationLinked] = gate
			rig.mu.Unlock()
			caller, request := contribution(reads.busy, "p1")
			done := make(chan struct{})
			go func() {
				defer close(done)
				got, readErr = reads.service.Contribution(own.ctx, caller, request)
			}()
			for finished := false; !finished; {
				synctest.Wait()
				select {
				case <-done:
					finished = true
				default:
					change(rig, held)
					held++
					gate <- struct{}{}
				}
			}
		})
		return got, held, readErr
	}
	incarnation := func(got graphquery.Contribution, at int) string {
		require.Len(t, got.Asks[0].Nodes, 1, "at %d", at)
		return *got.Asks[0].Nodes[0].Resource.Reference.Incarnation
	}

	_, total, err := read(t, func(*graphArmRig, int) {})
	require.NoError(t, err)
	require.Greater(t, total, 1)
	for at := range total {
		when := func(change func(*graphArmRig)) func(*graphArmRig, int) {
			return func(rig *graphArmRig, held int) {
				if held == at {
					change(rig)
				}
			}
		}

		got, _, readErr := read(t, when(func(rig *graphArmRig) { indexPod(rig, "quiet", "uid-next") }))
		require.NoError(t, readErr)
		assert.Equal(t, graphquery.LinkedYes, got.Asks[0].Linked, "a far end replaced at %d of %d", at, total)
		assert.Equal(t, "uid-next", incarnation(got, at), "a far end replaced at %d of %d", at, total)

		_, _, err = read(t, when(func(rig *graphArmRig) { indexPod(rig, "busy", "uid-next") }))
		assert.Equal(t, "NOT_FOUND", classOf(err), "the subject replaced at %d of %d: %v", at, total, err)

		got, _, err = read(t, when(func(rig *graphArmRig) {
			indexMember(rig, "quiet", "pod-other", "uid-other", graphhistory.Key{Kind: link.KindAWSVPCID, Value: "vpc-2", Relationship: ""})
		}))
		require.NoError(t, err)
		assert.Equal(t, graphquery.LinkedYes, got.Asks[0].Linked, "a value that the answer does not rest on began at %d of %d", at, total)
	}

	got, _, err := read(t, func(rig *graphArmRig, held int) { indexPod(rig, "quiet", fmt.Sprintf("uid-%d", held)) })
	require.NoError(t, err)
	assert.Equal(t, graphquery.LinkedUnknown, got.Asks[0].Linked, "replaced at every step")
	assert.Empty(t, got.Asks[0].Nodes)
}

// A row's handle names the resource to the plugin UI it was sealed for, the same plugin in the same window, and to no other caller.
func TestPluginGraphOpensTheHandleOfARowForTheUIItWasGivenTo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, own, reads := pluginGraphRig(t)
		caller, request := contribution(reads.busy, "p1")
		got, err := reads.service.Contribution(own.ctx, caller, request)
		require.NoError(t, err)
		require.Len(t, got.Asks[0].Nodes, 1)
		handle := got.Asks[0].Nodes[0].Resource.Handle

		opened, err := reads.service.Open(own.ctx, PluginGraphCaller{Plugin: "p1", Subject: nil}, handle)
		require.NoError(t, err)
		assert.Equal(t, "p1", opened.PluginID)
		assert.Equal(t, "quiet", opened.Route.Connection)
		require.NotNil(t, opened.Reference)
		assert.Equal(t, "pod-quiet", opened.Reference.Address.ID)

		for name, refused := range map[string]struct {
			plugin string
			handle graphquery.Handle
		}{
			"another plugin":         {plugin: "p2", handle: handle},
			"a handle no hub sealed": {plugin: "p1", handle: "not-a-handle"},
		} {
			_, err = reads.service.Open(own.ctx, PluginGraphCaller{Plugin: refused.plugin, Subject: nil}, refused.handle)
			assert.Equal(t, "NOT_FOUND", classOf(err), "%s: %v", name, err)
		}

		_, err = reads.service.Open(rig.reader(11).ctx, PluginGraphCaller{Plugin: "p1", Subject: nil}, handle)
		assert.Equal(t, "FORBIDDEN", classOf(err), "not the person's own window: %v", err)
	})
}

// What a contributor is told rests on what the subject's plugin and its own declare: two resources of one type link by a value only when something else holds its kind too, and another plugin that comes to hold it, by its
// catalog or by the keys of a connection it has configured, must not be how a contributor learns that. The person's own window follows every rule.
func TestPluginGraphContributionIsNotToldWhetherAnotherPluginHoldsAKind(t *testing.T) {
	vpc := keyKind{name: link.KindAWSVPCID, cardinality: link.Exclusive, strength: link.Strong}
	holdsOne := func(plugin string) *keyContribution {
		return &keyContribution{
			plugin: plugin, specs: nil, kinds: []keyKind{vpc}, references: nil, holders: []keyHolder{{name: plugin + "/pods", connection: false, kinds: []string{link.KindAWSVPCID}}},
		}
	}
	others := map[string]func(rig *graphArmRig){
		"by its catalog": func(rig *graphArmRig) {
			rig.ingest.ruleSet.set(ingestConnectionKey{pluginID: "p2", connection: "cloud"}, holdsOne("p2"))
		},
		"by a configured connection": func(rig *graphArmRig) {
			rig.ingest.ruleSet.replaceConfigured("p2", map[ingestConnectionKey]configuredKinds{{pluginID: "p2", connection: "closed"}: holding(link.KindAWSVPCID)})
		},
	}
	for how, comes := range others {
		t.Run(how, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig, own, reads := pluginGraphRig(t)
				for _, connection := range []string{"busy", "quiet"} {
					rig.ingest.ruleSet.set(ingestConnectionKey{pluginID: "p1", connection: connection}, holdsOne("p1"))
				}
				// The pod of busy holds the value as the pod of quiet does, in the history and in the index.
				held := graphhistory.Key{Kind: link.KindAWSVPCID, Value: "vpc-1", Relationship: ""}
				var pod graphhistory.Upsert
				pod.Name, pod.Incarnation, pod.Keys = "pod-busy", "uid-busy", []graphhistory.Key{held}
				rig.history.Advance(time.Second)
				require.NoError(t, rig.history.Update(graphhistory.Population{Environment: rig.sink.named("busy"), Type: "pods", Scope: ""}, []graphhistory.Upsert{pod}, nil))
				require.True(t, rig.history.Drain(time.Minute))
				indexMember(rig, "busy", "pod-busy", "uid-busy", held)
				caller, request := contribution(reads.busy, "p1")
				answered := func() (graphquery.LinkedVerdict, int, int) {
					// As the host does when its rules change.
					require.NoError(t, rig.history.SetKeyLinkRules(t.Context(), rig.ingest.ruleSet.rules()))
					synctest.Wait()
					got, err := reads.service.Contribution(own.ctx, caller, request)
					require.NoError(t, err)
					window, err := reads.queries.Linked(own.ctx, graphquery.LinkedRequest{Target: reads.busy, Types: []string{"pods"}})
					require.NoError(t, err)
					require.Len(t, window.Roots, 1)
					return got.Asks[0].Linked, len(got.Asks[0].Nodes), len(window.Roots[0].Nodes)
				}

				verdict, rows, windowRows := answered()
				assert.Zero(t, windowRows, "one type holds the kind, so no rule joins it yet")
				comes(rig)
				verdictAfter, rowsAfter, windowRowsAfter := answered()

				assert.Equal(t, verdict, verdictAfter, "the contributor's answer is the same")
				assert.Equal(t, rows, rowsAfter)
				assert.Equal(t, 1, windowRowsAfter, "while the person's window now follows the link")
			})
		})
	}
}
