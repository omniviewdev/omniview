package actions

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Measure the question delivered to the approver, not a hand-built envelope.
// A denial keeps the benchmark independent of the write handler.
func BenchmarkFixRunConfirmation(b *testing.B) {
	for _, kind := range []string{"plain", "batch50", "fix16x64"} {
		b.Run(kind, func(b *testing.B) {
			q := benchmarkQuestion(b, kind)
			var size int
			for b.Loop() {
				wire, err := json.Marshal(q)
				if err != nil {
					b.Fatal(err)
				}
				size = len(wire)
			}
			b.ReportMetric(float64(size), "bytes/question")
		})
	}
}

func benchmarkQuestion(b *testing.B, kind string) *access.Confirmation {
	b.Helper()
	fixture := newRegistryFixture(b, 1, 1)
	d := &fixture.list[0]
	d.Scope, d.Effect, d.Label = sdkaction.ScopeInstance, sdkaction.EffectWrite, "Adjust limit"
	d.Confirmation = &sdkaction.Confirmation{Title: "Adjust {name}?", Message: "This changes the limit.", Label: "Adjust"}
	ctx := invocation.NewScope(invocation.KindWindow).Context(b.Context())
	source := fixture.source(ctx)
	p := &previewProvider{registryFeatureProvider: &registryFeatureProvider{
		registryTestProvider: &fixture.p, features: resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeaturePreparedActions, resourcev2.FeatureActionPreview}},
	}}
	source.Provider = p
	hub := New(diagnosticHost{source: source, boundary: invocation.NewBoundary(nil)}, nil)
	b.Cleanup(hub.Runs().StopAll)
	person := &countedApprover{}
	hub.SetBroker(NewBroker(person))
	hub.SetRecorder(NewRecorder(newRecorderTestService(b), nil, nil))
	if kind == "fix16x64" {
		d.Preview = sdkaction.PreviewDryRun
		reason := fixReason()
		reason.Evidence = make([]access.EvidenceRow, 16)
		for i := range reason.Evidence {
			reason.Evidence[i] = access.EvidenceRow{Label: fmt.Sprintf("Limit %02d", i), Value: "Below the minimum"}
		}
		ctx = WithRunContext(WithOrigin(ctx, fixtureOrigin()), reason)
		p.preview = func(context.Context, resourcev2.ActionRequest) (sdkaction.Preview, error) {
			changes := make([]sdkaction.Change, 64)
			for i := range changes {
				changes[i] = sdkaction.Change{Path: fmt.Sprintf("/limits/%d", i), Op: sdkaction.ChangeReplace, Before: "1", After: "2"}
			}
			return sdkaction.Preview{Revision: "r1", Changes: changes}, nil
		}
	}
	d.Bulk = kind == "batch50"
	input := recorderInstanceRequest(fixture, "fixture-target-00", new("version-1"))
	input.ExpectedDescriptor = d
	var err error
	if d.Bulk {
		requests := make([]resourcev2.ActionRequest, 50)
		for i := range requests {
			requests[i] = input
			requests[i].Reference.Address.ID = fmt.Sprintf("fixture-target-%02d", i)
		}
		_, err = hub.RunBulk(ctx, pipelineGuardPlugin, BulkRequest{Requests: requests})
	} else {
		_, err = hub.Action(ctx, pipelineGuardPlugin, input)
	}
	require.Error(b, err)
	question := person.last.Load()
	require.NotNil(b, question, "expected a denial at consent, got %v", err)
	// Fixed precision keeps timestamp encoding independent of the system clock.
	at := time.Date(2026, time.December, 15, 1, 2, 3, 123456789, time.UTC)
	question.RequestedAt = at
	if question.Context != nil {
		question.Context.PreviewedAt = &at
	}
	return question
}
