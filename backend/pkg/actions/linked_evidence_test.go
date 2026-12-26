package actions

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// linkingCounter is a counter that reads links too.
type linkingCounter struct {
	dependentCounterFunc
	links func(context.Context, resourcev2.ResourceReference) *access.LinkedEvidence
}

func (c linkingCounter) LinkedResources(ctx context.Context, _ string, _ resourcev2.AccessRoute, reference resourcev2.ResourceReference) (*access.LinkedEvidence, Users) {
	return c.links(ctx, reference), Users{}
}

func countsTwo(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) access.DependentCounts {
	return countedDependents(2, false)
}

func claim(name string) access.LinkedResource {
	return access.LinkedResource{Direction: "from", Relationship: "mounts", Plugin: "other", Type: "claims", Connection: "west", Name: name, Hidden: false}
}

func linkedClaims(names ...string) *access.LinkedEvidence {
	evidence := &access.LinkedEvidence{Items: nil, Omitted: 0, Partial: false, Reason: ""}
	for _, name := range names {
		evidence.Items = append(evidence.Items, claim(name))
	}
	return evidence
}

// askedOfARun is the question of a window's run of an action of effect, and how often the links were read for it.
func askedOfARun(t *testing.T, effect sdkaction.Effect, links *access.LinkedEvidence) (access.Confirmation, int32) {
	t.Helper()
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, false, effect)
	fixture.list[0].Scope = sdkaction.ScopeInstance
	fixture.list[0].ParamsSchema = nil
	hub, _, ctx := newPipelineGuardHub(t, fixture, nil)
	usePipelineGuardRecorder(t, hub)
	var reads atomic.Int32
	hub.SetDependents(linkingCounter{dependentCounterFunc: countsTwo, links: func(context.Context, resourcev2.ResourceReference) *access.LinkedEvidence {
		reads.Add(1)
		return links
	}})
	presented := make(chan access.Confirmation, 1)
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(_ context.Context, req access.Confirmation) (bool, error) {
		presented <- req
		return false, nil
	})))
	request := pipelineGuardRequest(fixture)
	request.Reference = widgetReference(request)
	request.TypeTarget = nil

	_, err := hub.Action(ctx, pipelineGuardPlugin, request)

	requirePipelineCode(t, err, "DECLINED")
	return receiveConsentTest(t, presented), reads.Load()
}

func TestADestructiveQuestionNamesWhatKeysLinkToItsTarget(t *testing.T) {
	confirmation, reads := askedOfARun(t, sdkaction.EffectDestructive, linkedClaims("data"))

	require.Equal(t, int32(1), reads)
	require.Equal(t, linkedClaims("data"), confirmation.LinkedEvidence)
	require.Equal(t, 2, confirmation.DependentCounts.Total.N)

	written, reads := askedOfARun(t, sdkaction.EffectWrite, linkedClaims("data"))
	require.Nil(t, written.LinkedEvidence)
	require.Zero(t, reads, "a write reads no links")

	none, _ := askedOfARun(t, sdkaction.EffectDestructive, nil)
	require.Nil(t, none.LinkedEvidence, "read whole and nothing linked: no member")
}

// What a reader says is bounded before a window that would refuse it, and so block the question, is asked.
func TestTheQuestionNeverCarriesLinksTheWindowRefuses(t *testing.T) {
	nine := linkedClaims("1", "2", "3", "4", "5", "6", "7", "8", "9")
	got, _ := askedOfARun(t, sdkaction.EffectDestructive, nine)
	require.Len(t, got.LinkedEvidence.Items, access.MaxLinkedEvidence)
	require.Equal(t, 1, got.LinkedEvidence.Omitted)

	odd := linkedClaims("kept", "bad\u202ename", strings.Repeat("n", 257))
	got, _ = askedOfARun(t, sdkaction.EffectDestructive, odd)
	require.Equal(t, []access.LinkedResource{claim("kept")}, got.LinkedEvidence.Items, "a string that is no plain text, or too long, is not drawn")
	require.Equal(t, 2, got.LinkedEvidence.Omitted, "and is counted")

	wrong := linkedClaims("data")
	wrong.Reason = "denied"
	got, _ = askedOfARun(t, sdkaction.EffectDestructive, wrong)
	require.Equal(t, access.LinksNotChecked(), *got.LinkedEvidence)
}

func TestABulkQuestionNamesTheLinksOfEachTarget(t *testing.T) {
	f := newBulkTestFixture(t, 2, false, nil)
	descriptor := &f.catalog.list[0]
	descriptor.Effect = sdkaction.EffectDestructive
	descriptor.Confirmation = &sdkaction.Confirmation{Title: "Confirm batch", Message: "Check the selected resources.", Label: "Continue"}
	for i := range f.input.Requests {
		f.input.Requests[i].ExpectedDescriptor = new(descriptor.Clone())
	}
	f.hub.SetDependents(linkingCounter{dependentCounterFunc: countsTwo, links: func(_ context.Context, reference resourcev2.ResourceReference) *access.LinkedEvidence {
		return linkedClaims("claim-of-" + reference.Address.ID)
	}})
	arguments := make(chan string, 1)
	f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(_ context.Context, req access.Confirmation) (bool, error) {
		arguments <- req.ArgumentsJSON
		return false, nil
	})))

	_, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)

	requirePipelineCode(t, err, "DECLINED")
	var shown batchConsentArguments
	require.NoError(t, json.Unmarshal([]byte(receiveConsentTest(t, arguments)), &shown))
	require.Len(t, shown.Targets, 2)
	for i := range shown.Targets {
		require.Equal(t, linkedClaims(fmt.Sprintf("claim-of-deployment-%d", i)), shown.Targets[i].LinkedEvidence)
	}
}

func TestASlowLinkReadKeepsTheCount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := New(diagnosticHost{}, nil)
		start := time.Now()
		var stopped time.Duration
		hub.SetDependents(linkingCounter{dependentCounterFunc: countsTwo, links: func(ctx context.Context, _ resourcev2.ResourceReference) *access.LinkedEvidence {
			<-ctx.Done()
			stopped = time.Since(start)
			return new(access.LinksNotChecked())
		}})

		evidence := hub.Evidence(t.Context(), "acme", resourcev2.AccessRoute{}, resourcev2.ResourceReference{})

		require.Equal(t, 2, evidence.Counts.Total.N)
		require.Equal(t, access.LinksNotChecked(), *evidence.Linked)
		synctest.Wait() // The question does not wait for a read it told to stop.
		require.Equal(t, dependentsReadBound-500*time.Millisecond, stopped, "the link read is told to stop inside the bound")
	})
}

// A reader that never looks at its context holds neither the question nor the counts: the question stops waiting for links where the read was to stop.
func TestAHungLinkReadEndsAtItsOwnDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := New(diagnosticHost{}, nil)
		release := make(chan struct{})
		hub.SetDependents(linkingCounter{dependentCounterFunc: countsTwo, links: func(context.Context, resourcev2.ResourceReference) *access.LinkedEvidence {
			<-release
			return linkedClaims("late")
		}})
		start := time.Now()

		evidence := hub.EvidenceEach(t.Context(), "acme", make([]DependentTarget, 3))

		require.Equal(t, dependentsReadBound-linkReadMargin, time.Since(start))
		for i, one := range evidence {
			require.Equal(t, 2, one.Counts.Total.N, "target %d", i)
			require.Equal(t, access.LinksNotChecked(), *one.Linked, "target %d", i)
		}
		close(release)
		synctest.Wait()
	})
}

func TestSlowLinksCostNoCountOfALaterTarget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := New(diagnosticHost{}, nil)
		hub.SetDependents(linkingCounter{dependentCounterFunc: countsTwo, links: func(context.Context, resourcev2.ResourceReference) *access.LinkedEvidence {
			time.Sleep(time.Second)
			return linkedClaims("data")
		}})

		evidence := hub.EvidenceEach(t.Context(), "acme", make([]DependentTarget, 10))

		for i, one := range evidence {
			require.NotNil(t, one.Counts.Total, "target %d", i)
		}
		require.Equal(t, linkedClaims("data"), evidence[0].Linked)
		require.Equal(t, access.LinksNotChecked(), *evidence[9].Linked)
		time.Sleep(time.Minute)
	})
}

func TestALinkAnswerThatCameAfterTheQuestionWasGivenUpIsNotShown(t *testing.T) {
	hub := New(diagnosticHost{}, nil)
	ctx, cancel := context.WithCancel(t.Context())
	hub.SetDependents(linkingCounter{dependentCounterFunc: countsTwo, links: func(context.Context, resourcev2.ResourceReference) *access.LinkedEvidence {
		cancel()
		return linkedClaims("data")
	}})

	require.Equal(t, access.LinksNotChecked(), *hub.Evidence(ctx, "acme", resourcev2.AccessRoute{}, resourcev2.ResourceReference{}).Linked)
}

// The place of a question among the outstanding reads is given back when both of its reads have ended, and not before.
func TestAQuestionKeepsItsPlaceUntilItsLinkReadEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := New(diagnosticHost{}, nil)
		release := make(chan struct{})
		var asked atomic.Int32
		hub.SetDependents(linkingCounter{
			dependentCounterFunc: func(ctx context.Context, plugin string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) access.DependentCounts {
				asked.Add(1)
				return countsTwo(ctx, plugin, route, reference)
			},
			links: func(context.Context, resourcev2.ResourceReference) *access.LinkedEvidence {
				<-release
				return nil
			},
		})
		ask := func() TargetEvidence {
			return hub.Evidence(t.Context(), "acme", resourcev2.AccessRoute{}, resourcev2.ResourceReference{})
		}
		for range maxOutstandingCountsPerWindow {
			ask()
		}
		require.Equal(t, access.NotCounted(), ask().Counts)
		require.Equal(t, int32(maxOutstandingCountsPerWindow), asked.Load())

		close(release)
		synctest.Wait()
		require.NotNil(t, ask().Counts.Total)
	})
}

// A place that is given back after the answer is sent would make the next question, asked at once, find none.
func TestTheNextQuestionFindsThePlaceOfTheLast(t *testing.T) {
	hub := New(diagnosticHost{}, nil)
	hub.SetDependents(linkingCounter{dependentCounterFunc: countsTwo, links: func(context.Context, resourcev2.ResourceReference) *access.LinkedEvidence { return nil }})
	for i := range 2000 {
		require.NotNil(t, hub.Evidence(t.Context(), "acme", resourcev2.AccessRoute{}, resourcev2.ResourceReference{}).Counts.Total, "question %d", i)
	}
}

type namingHost struct {
	diagnosticHost
	name   string
	shared bool
}

func (h namingHost) ConsentConnectionName(string, string) string { return h.name }

func (h namingHost) ConsentConnectionLabel(string, string) (string, bool) { return h.name, h.shared }

func TestWhatAReaderSaysIsHeldToWhatTheWindowDraws(t *testing.T) {
	bound := func(name string, evidence *access.LinkedEvidence) *access.LinkedEvidence {
		return New(namingHost{diagnosticHost: diagnosticHost{}, name: name}, nil).boundLinkedEvidence(evidence)
	}
	with := func(change func(*access.LinkedResource)) *access.LinkedEvidence {
		evidence := linkedClaims("data")
		change(&evidence.Items[0])
		return evidence
	}

	require.Equal(t, "East cluster", bound("East cluster", linkedClaims("data")).Items[0].Connection, "named as the host's list names it")
	require.Equal(t, "west", bound(strings.Repeat("n ", 64)+"n", linkedClaims("data")).Items[0].Connection, "a name over the bound leaves the id, and the resource stays")

	for name, evidence := range map[string]*access.LinkedEvidence{
		"a name that looks like a secret": with(func(r *access.LinkedResource) { r.Name = "password=hunter2hunter2" }),
		"a relationship of hidden text":   with(func(r *access.LinkedResource) { r.Relationship = "uses\u202e" }),
		"a plugin of hidden text":         with(func(r *access.LinkedResource) { r.Plugin = "ot\u200bher" }),
		"a type of two lines":             with(func(r *access.LinkedResource) { r.Type = "claims\nand more" }),
		"a connection of hidden text":     with(func(r *access.LinkedResource) { r.Connection = "we\u202est" }),
	} {
		got := bound("", evidence)
		require.NotNil(t, got, name)
		require.Empty(t, got.Items, name)
		require.Equal(t, 1, got.Omitted, name)
	}

	require.Nil(t, bound("", linkedClaims()), "nothing is left: no member")
	require.Equal(t, access.LinksNotChecked(), *bound("", &access.LinkedEvidence{Items: nil, Omitted: -1, Partial: true, Reason: ""}))
}
