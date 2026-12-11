package main

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/evidence"
	"github.com/omniviewdev/omniview/internal/auditgate"
	audit "github.com/omniviewdev/plugin-sdk/pkg/audit/v1"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestEvidenceWindowSurfaceIsPrivate(t *testing.T) {
	policy := auditPolicy(t)
	typ := reflect.TypeFor[*EvidenceWindowService]()
	var names []string
	for m := range typ.Methods() {
		names = append(names, m.Name)
		rule, ok := policy.Method("main.EvidenceWindowService." + m.Name)
		require.True(t, ok)
		require.Equal(t, auditgate.Deny, rule.Decision)
	}
	require.ElementsMatch(t, []string{"Read", "Close"}, names)
}

type evidenceTestWindow struct {
	application.Window
	retired chan string
}

func (*evidenceTestWindow) ID() uint { return 1 }
func (*evidenceTestWindow) OnWindowEvent(events.WindowEventType, func(*application.WindowEvent)) func() {
	return func() {}
}
func (w *evidenceTestWindow) EmitEvent(name string, _ ...any) bool { w.retired <- name; return true }

type consentSource struct {
	source  *audit.Source
	profile *audit.ProfileReceipt
	reads   int
}

func (s *consentSource) Describe(context.Context, *audit.DescribeRequest) (*audit.Description, error) {
	return &audit.Description{Major: audit.Major, Profile: s.profile}, nil
}
func (s *consentSource) Query(_ context.Context, r *audit.QueryRequest) (*audit.Page, error) {
	s.reads++
	window := r.GetWindow()
	return &audit.Page{
		SourceId: r.GetSourceId(), ProfileId: r.GetProfileId(), ProfileRevision: r.GetProfileRevision(),
		SnapshotId: "snapshot", Coverage: &audit.Coverage{Requested: window, Attested: []*audit.Window{window}},
		Rows: []*audit.Evidence{{
			Key: "event", Time: window.GetFrom(), TimePrecision: audit.TimePrecision_SECOND,
			Stage: "finish", Action: "read", Phase: audit.Phase_COMPLETION, Outcome: audit.Outcome_UNKNOWN,
			Target: r.GetResource(), Match: audit.MatchPrecision_ADDRESS, Locator: &audit.Locator{Kind: "sequence", Ref: "1"},
		}},
	}, nil
}

func TestEvidenceWindowApprovalPinsSelectedSourceAndEpoch(t *testing.T) {
	for _, scenario := range []struct {
		name        string
		wantState   string
		wantPrompts int
	}{
		{name: "allowed", wantState: evidenceWindowOK, wantPrompts: 1},
		{name: "native denial", wantState: auditDenied, wantPrompts: 1},
		{name: "break while prompting", wantState: auditResetRequired, wantPrompts: 1},
		{name: "closed while prompting", wantState: auditResetRequired, wantPrompts: 1},
		{name: "forged dimension", wantState: auditDenied, wantPrompts: 0},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			window := &evidenceTestWindow{retired: make(chan string, 2)}
			ctx := context.WithValue(t.Context(), application.WindowKey, window)
			route := evidence.Route{PluginID: "ledger", ConnectionID: "north"}
			modes := []audit.Mode{audit.Mode_RESOURCE}
			remote := &consentSource{source: &audit.Source{Id: "receipts", Label: "Receipts", Modes: modes, ResourceMatch: audit.MatchPrecision_ADDRESS, MaxRangeSeconds: 3600, MaxRows: 8}, profile: &audit.ProfileReceipt{SourceId: "receipts", ProfileId: "north", Revision: "p-1", Label: "North", Modes: modes, Scope: &audit.Scope{Authority: "ledger-north", Types: []string{"entry"}, Scopes: []string{"work"}}, ResourceMatch: audit.MatchPrecision_ADDRESS, MaxRangeSeconds: 3600, MaxRows: 8}}
			opts := evidence.Options{Realm: invocation.NewWindowRealm(nil), Boundary: invocation.NewBoundary(nil), Epochs: &evidence.Epochs{}, ResolveOwner: func(context.Context, evidence.Route) (evidence.OwnerLease, error) {
				return evidence.OwnerLease{Revision: "owner-1", Life: t.Context(), Current: func() bool { return true }, AdmitTarget: func(_ context.Context, ref *audit.ResourceRef) bool { return ref.GetId() == "first" }}, nil
			}, ResolveProvider: func(id string) (evidence.ProviderLease, error) {
				require.Equal(t, "ledger", id)
				return evidence.ProviderLease{Client: remote, Description: &audit.Description{Major: audit.Major, Sources: []*audit.Source{remote.source}}, Life: t.Context(), Current: func() bool { return true }, Generation: 1, Fingerprint: "fp"}, nil
			}}
			prompts := 0
			token := uuid.NewString()
			var closePanel func()
			s := &EvidenceWindowService{options: opts, reads: evidence.NewService(opts), validate: func(_ context.Context, _ string, _ resourcev2.AccessRoute, r resourcev2.ResourceReference) error {
				if r.Address.Scope[0].Dimension != "tenant" {
					return errors.New("invalid dimension")
				}
				return nil
			}, confirm: func(_ context.Context, _ grantPair, _, msg string) error {
				prompts++
				require.Contains(t, msg, `Evidence source: "receipts"`)
				require.Contains(t, msg, `Authority: "ledger-north"`)
				switch scenario.name {
				case "native denial":
					return errors.New(auditDenied)
				case "break while prompting":
					opts.Epochs.RecordGap(route.PluginID, route.ConnectionID)
				case "closed while prompting":
					closePanel() // Native answer arrives after the panel's independent Close.
				}
				return nil
			}}
			closePanel = func() { s.Close(ctx, route.PluginID, route.ConnectionID, token) }
			from := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
			in := EvidenceWindowRequest{PluginID: "ledger", ConnectionID: "north", From: from, To: from.Add(time.Hour), Limit: 8, ClientToken: token, Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "ledger", Authority: "ledger-north", Type: "entry", ID: "first", Scope: []resourcev2.ScopeEntry{{Dimension: "tenant", Value: "work"}}}}}
			if scenario.name == "forged dimension" {
				in.Reference.Address.Scope[0].Dimension = "other"
			}
			result := s.Read(ctx, in)
			require.Equal(t, scenario.wantPrompts, prompts)
			if scenario.wantState != evidenceWindowOK {
				require.Equal(t, EvidenceWindowResult{State: scenario.wantState}, result)
				require.Zero(t, remote.reads)
				return
			}
			require.Equal(t, evidenceWindowOK, result.State)
			require.Equal(t, "attested", result.Coverage)
			require.Len(t, result.Rows, 1)
			require.Equal(t, auditUnknown, result.Rows[0].Outcome)
			require.Equal(t, "address", result.Rows[0].Match)
			require.Equal(t, 1, remote.reads)
			s.Close(ctx, "ledger", "north", in.ClientToken)
			select {
			case event := <-window.retired:
				require.Equal(t, "evidence/retired/"+in.ClientToken, event)
			case <-time.After(time.Second):
				t.Fatal("view did not retire")
			}
		})
	}
}
