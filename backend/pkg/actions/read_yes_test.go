package actions

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type readRig struct {
	*askedRig
	now     time.Time
	focused bool
}

// newReadRig is a confirmed read of one object, asked for by its plugin's page in the focused window.
func newReadRig(t *testing.T) *readRig {
	t.Helper()
	rig := &readRig{askedRig: newAskedRig(t, sdkaction.EffectRead, true), now: time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC), focused: true}
	rig.fixture.list[0].Scope, rig.fixture.list[0].ParamsSchema, rig.fixture.list[0].Group = sdkaction.ScopeInstance, nil, "access"
	target := rig.request.TypeTarget
	rig.request.Reference = resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
		Provider: target.Provider, Authority: target.Authority, Type: target.Type, ID: "orders", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}},
	}, Incarnation: new("uid-1")}
	rig.request.TypeTarget = nil
	rig.request.ExpectedDescriptor = &rig.fixture.list[0]
	rig.hub.registry.now = func() time.Time { return rig.now }
	rig.hub.SetWindowFocused(func(context.Context) bool { return rig.focused })
	return rig
}

// read is one call of the page for one thing of the object.
func (r *readRig) read(t *testing.T, name string) int {
	t.Helper()
	r.request.Input = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"name": {Kind: "string", String: name}}}
	_, err := r.service.RunAsking(r.window, pipelineGuardPlugin, laneRead, r.encoded(t))
	require.NoError(t, err)
	return r.apart
}

// One yes to a read of one object stands for the object's other reads, says so before it is given, and is recorded once, with nothing of what was read.
func TestOneYesToAReadStandsForThatObject(t *testing.T) {
	rig := newReadRig(t)

	require.Equal(t, 1, rig.read(t, "first-name"))
	require.Equal(t, 1, rig.read(t, "second-name"))
	require.Equal(t, []access.Fact{
		{Label: "Covers", Values: []access.FactValue{{Text: "all of orders"}}},
		{Label: "Until", Values: []access.FactValue{{Text: "10 minutes", Note: "or a page closes, or the computer sleeps"}}},
	}, rig.last.Facts)

	records := rig.records.Snapshot().Records
	require.Len(t, records, 1)
	assert.Equal(t, "Allowed reading orders", records[0].Presentation.Title, "said before the answer, so it claims no more")
	assert.NotContains(t, records[0].Presentation.Message+records[0].Presentation.Title, "first-name")
}

// The yes is for that object, that incarnation and that window while the person is at it: and it ends.
func TestAKeptYesEndsAndCoversNothingElse(t *testing.T) {
	rig := newReadRig(t)
	require.Equal(t, 1, rig.read(t, "a"))

	rig.request.Reference.Incarnation = new("uid-2")
	require.Equal(t, 2, rig.read(t, "a"), "an object made again is another object")

	rig.focused = false
	require.Equal(t, 3, rig.read(t, "a"), "a window the person is not at is asked")
	rig.focused = true
	require.Equal(t, 3, rig.read(t, "a"))

	require.NoError(t, rig.service.ForgetPageReads(rig.window))
	require.Equal(t, 4, rig.read(t, "a"), "a page that closed takes the yes")

	rig.now = rig.now.Add(readYesLife - time.Second)
	require.Equal(t, 4, rig.read(t, "a"))
	rig.now = rig.now.Add(time.Second)
	require.Equal(t, 5, rig.read(t, "a"), "ten minutes after the yes, however often it was used")

	rig.hub.ForgetAllReads()
	require.Equal(t, 6, rig.read(t, "a"), "a machine that slept takes every yes")
}

// A yes covers the reads of its declared group, as revealing and copying a value are, and never a write of that group.
func TestAKeptYesCoversTheReadsOfItsGroupAlone(t *testing.T) {
	rig := newReadRig(t)
	read, write := rig.fixture.list[0], rig.fixture.list[0]
	read.ID, write.ID, write.Effect = "action-other", "action-token", sdkaction.EffectWrite
	rig.fixture.list = append(rig.fixture.list, read, write)
	require.Equal(t, 1, rig.read(t, "a"))

	rig.request.Action, rig.request.ExpectedDescriptor = read.ID, &rig.fixture.list[1]
	require.Equal(t, 1, rig.read(t, "a"), "another read of the group")

	rig.request.Action, rig.request.ExpectedDescriptor = write.ID, &rig.fixture.list[2]
	_, err := rig.service.RunApproved(rig.window, pipelineGuardPlugin, laneRun, rig.encoded(t), "")
	require.NoError(t, err)
	require.Equal(t, 2, rig.apart, "a write of the group is asked for itself")
}

// The rails of a change that runs unasked hold for a read under a kept yes.
func TestAKeptYesHoldsNotPastTheRails(t *testing.T) {
	rig := newReadRig(t)
	require.Equal(t, 1, rig.read(t, "a"))
	for range pageBurstLimit {
		require.Equal(t, 1, rig.read(t, "a"))
	}
	require.Equal(t, 2, rig.read(t, "a"), "a burst is a script's")

	rig = newReadRig(t)
	rig.hub.SetUnbackedUI(func() bool { return true })
	require.Equal(t, 1, rig.read(t, "a"))
	require.Equal(t, 2, rig.read(t, "a"), "a plugin with no process of its own runs code in the window")
	assert.Empty(t, rig.last.Facts, "nothing is said to stand")

	// A call that no page of the plugin made keeps nothing.
	rig = newReadRig(t)
	for range 2 {
		_, err := rig.service.RunAsking(rig.window, pipelineGuardPlugin, laneUnary, rig.encoded(t))
		require.NoError(t, err)
	}
	require.Empty(t, rig.records.Snapshot().Records)
}

// Two reads pressed before the first answer wait in one line: the second looks again when its turn comes. A yes given to the first answers it, and a no does not.
func TestASecondReadInTheLineIsAnsweredByTheFirstsYes(t *testing.T) {
	for name, tc := range map[string]struct {
		first bool
		asked int
	}{"allowed": {true, 1}, "refused": {false, 2}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newReadRig(t)
				answers, asked := make(chan bool), 0
				rig.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
					asked++
					return <-answers, nil
				})))
				done := make(chan error, 2)
				for _, name := range []string{"first-name", "second-name"} {
					rig.request.Input = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"name": {Kind: "string", String: name}}}
					encoded := rig.encoded(t)
					go func() {
						_, err := rig.service.RunAsking(rig.window, pipelineGuardPlugin, laneRead, encoded)
						done <- err
					}()
					synctest.Wait()
				}

				answers <- tc.first
				synctest.Wait()
				if !tc.first {
					answers <- true
				}
				first, second := <-done, <-done

				require.Equal(t, tc.asked, asked)
				require.Equal(t, tc.first, first == nil && second == nil)
				require.Len(t, rig.records.Snapshot().Records, 1, "one yes, one record")
				if tc.first {
					require.Empty(t, rig.hub.pageDeclines.refusals, "the question that the earlier yes answered is no no of the pause's")
					require.Empty(t, rig.hub.pageDeclines.held)
				}
			})
		})
	}
}

// The first question's own window has the focus while the person reads it: a read pressed then waits in the same line and takes the same yes.
func TestAReadPressedWhileTheQuestionHasTheFocusTakesItsYes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newReadRig(t)
		answers, asked := make(chan bool), 0
		rig.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
			asked++
			return <-answers, nil
		})))
		done := make(chan error, 2)
		for _, name := range []string{"first-name", "second-name"} {
			rig.request.Input = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"name": {Kind: "string", String: name}}}
			encoded := rig.encoded(t)
			go func() {
				_, err := rig.service.RunAsking(rig.window, pipelineGuardPlugin, laneRead, encoded)
				done <- err
			}()
			synctest.Wait()
			rig.focused = false
		}

		answers <- true
		require.NoError(t, <-done)
		require.NoError(t, <-done)
		require.Equal(t, 1, asked)
	})
}

// A yes that stood when two reads came does not answer them, the window being away, but a newer one given while they wait does.
func TestANewerYesAnswersTheReadsThatWaited(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newReadRig(t)
		require.Equal(t, 1, rig.read(t, "first-name"))
		rig.focused = false
		answers, asked := make(chan bool), 0
		rig.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
			asked++
			return <-answers, nil
		})))
		done := make(chan error, 2)
		for _, name := range []string{"second-name", "third-name"} {
			rig.request.Input = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"name": {Kind: "string", String: name}}}
			encoded := rig.encoded(t)
			go func() {
				_, err := rig.service.RunAsking(rig.window, pipelineGuardPlugin, laneRead, encoded)
				done <- err
			}()
			synctest.Wait()
		}

		answers <- true
		require.NoError(t, <-done)
		require.NoError(t, <-done)
		require.Equal(t, 1, asked)
	})
}

// slowRecorder holds the record of an allowed read until released, as a store that is slow does.
type slowRecorder struct {
	Recorder
	begun, release chan struct{}
}

func (r slowRecorder) Begin(ctx context.Context, plugin string, input resourcev2.ActionRequest, presentation *resourcev2.ActivityPresentation, parentID string) (Recording, error) {
	r.begun <- struct{}{}
	<-r.release
	return r.Recorder.Begin(ctx, plugin, input, presentation, parentID)
}

// A yes is given when the person gives it, not when its record is written: a read that comes between the two, from a window nobody is at, is asked.
func TestAReadThatCameAfterTheYesDoesNotTakeItWhileItIsRecorded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newReadRig(t)
		slow := slowRecorder{Recorder: rig.hub.recorder, begun: make(chan struct{}, 2), release: make(chan struct{})}
		rig.hub.SetRecorder(slow)
		asked := 0
		rig.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
			asked++
			return true, nil
		})))
		done := make(chan error, 2)
		press := func(name string) {
			rig.request.Input = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"name": {Kind: "string", String: name}}}
			encoded := rig.encoded(t)
			go func() {
				_, err := rig.service.RunAsking(rig.window, pipelineGuardPlugin, laneRead, encoded)
				done <- err
			}()
			synctest.Wait()
		}

		press("first-name")
		<-slow.begun
		rig.focused = false
		press("second-name")
		close(slow.release)

		require.NoError(t, <-done)
		require.NoError(t, <-done)
		require.Equal(t, 2, asked)
	})
}

// An agent has no part in a kept yes. Its relay asks its question itself: one waiting in the line behind the page's is put to the person after their yes to the
// page's, and an agent's run leaves no yes for a page.
func TestAnAgentHasNoPartInAKeptYes(t *testing.T) {
	t.Run("its question takes none", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rig := newReadRig(t)
			answers, asked := make(chan bool), []string(nil)
			broker := NewBroker(pipelineConsentApprover(func(_ context.Context, question access.Confirmation) (bool, error) {
				asked = append(asked, question.Kind)
				return <-answers, nil
			}))
			rig.hub.SetBroker(broker)
			done := make(chan struct{}, 2)
			rig.request.Input = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"name": {Kind: "string", String: "first-name"}}}
			encoded := rig.encoded(t)
			go func() {
				_, err := rig.service.RunAsking(rig.window, pipelineGuardPlugin, laneRead, encoded)
				assert.NoError(t, err)
				done <- struct{}{}
			}()
			synctest.Wait()
			go func() {
				allowed, _ := broker.Ask(t.Context(), access.Confirmation{Kind: string(invocation.KindAgent), PluginID: pipelineGuardPlugin, SessionID: agentTestSession})
				assert.True(t, allowed)
				done <- struct{}{}
			}()
			synctest.Wait()

			answers <- true
			synctest.Wait()
			answers <- true
			<-done
			<-done

			require.Equal(t, []string{string(invocation.KindWindow), string(invocation.KindAgent)}, asked)
		})
	})
	t.Run("its run gives none", func(t *testing.T) {
		rig := newReadRig(t)
		// The rig's action is closed to agents, and its host admits the window alone.
		rig.fixture.list[0].Presentation = nil
		host, ok := rig.hub.host.(diagnosticHost)
		require.True(t, ok)
		host.boundary = invocation.NewBoundary(allowEverything())
		rig.hub.host = host
		rig.request.Input = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"name": {Kind: "string", String: "first-name"}}}

		_, err := rig.hub.Action(invocation.NewScope(invocation.KindAgent).Context(t.Context()), pipelineGuardPlugin, rig.request)
		require.NoError(t, err)

		require.Equal(t, 1, rig.read(t, "second-name"), "the page asks for itself")
	})
}
