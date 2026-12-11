package evidence

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	audit "github.com/omniviewdev/plugin-sdk/pkg/audit/v1"
)

type replayObject struct {
	Name      string `json:"Name"`
	UIDDigest string `json:"UIDDigest"`
	Revision  string `json:"Revision"`
}

type epochReplayInput struct {
	Schema                       string       `json:"Schema"`
	ClusterNameDigest            string       `json:"ClusterNameDigest"`
	EndpointAlias                string       `json:"EndpointAlias"`
	NamespaceBeforeDigest        string       `json:"NamespaceBeforeDigest"`
	NamespaceAfterDigest         string       `json:"NamespaceAfterDigest"`
	SnapshotCut                  replayObject `json:"SnapshotCut"`
	PreRestoreMutation           replayObject `json:"PreRestoreMutation"`
	Restored                     replayObject `json:"Restored"`
	OldListCursor                string       `json:"OldListCursor"`
	OldWatchCursor               string       `json:"OldWatchCursor"`
	NewListCursor                string       `json:"NewListCursor"`
	OldWatchHTTPStatus           int          `json:"OldWatchHTTPStatus"`
	OldWatchError                int          `json:"OldWatchError"`
	SnapshotCutRevision          int          `json:"SnapshotCutRevision"`
	CreateAfterRestoreHTTPStatus int          `json:"CreateAfterRestoreHTTPStatus"`
	LogicalClusterChanged        bool         `json:"LogicalClusterChanged"`
	ProjectedPatch               struct {
		Key        string    `json:"Key"`
		Stage      string    `json:"Stage"`
		Time       time.Time `json:"Time"`
		HTTPStatus int       `json:"HTTPStatus"`
	} `json:"ProjectedPatch"`
	ProjectedCreate struct {
		Key        string `json:"Key"`
		HTTPStatus int    `json:"HTTPStatus"`
	} `json:"ProjectedCreate"`
}

func readEpochReplay(t *testing.T) epochReplayInput {
	t.Helper()
	// The fixture describes a synthetic restore, not retained live audit data.
	payload, err := os.ReadFile(filepath.Join("testdata", "epoch_replay.json"))
	require.NoError(t, err)
	var f epochReplayInput
	require.NoError(t, json.Unmarshal(payload, &f))
	require.Equal(t, "omniview/evidence-epoch-fixture/v1", f.Schema)
	require.NotEmpty(t, f.NamespaceBeforeDigest)
	require.Equal(t, f.NamespaceBeforeDigest, f.NamespaceAfterDigest)
	require.Equal(t, f.SnapshotCut, f.Restored)
	require.Equal(t, f.PreRestoreMutation.Name, f.Restored.Name)
	require.NotEmpty(t, f.Restored.UIDDigest)
	require.Equal(t, f.PreRestoreMutation.UIDDigest, f.Restored.UIDDigest)
	require.NotEqual(t, f.PreRestoreMutation.Revision, f.Restored.Revision)
	require.Equal(t, f.OldListCursor, f.OldWatchCursor)
	require.NotEqual(t, f.OldWatchCursor, f.NewListCursor)
	require.Equal(t, 200, f.OldWatchHTTPStatus)
	require.Equal(t, 410, f.OldWatchError)
	require.Equal(t, 200, f.ProjectedPatch.HTTPStatus)
	require.Equal(t, 201, f.ProjectedCreate.HTTPStatus)
	require.Equal(t, 404, f.CreateAfterRestoreHTTPStatus)
	require.True(t, f.LogicalClusterChanged)
	return f
}

type epochReplayWindow struct{ application.Window }

func (*epochReplayWindow) ID() uint { return 1 }
func (*epochReplayWindow) OnWindowEvent(events.WindowEventType, func(*application.WindowEvent)) func() {
	return func() {}
}

type epochReplayBlock struct {
	entered, canceled, release chan struct{}
}

type epochReplayProvider struct {
	profile      *audit.ProfileReceipt
	row          *audit.Evidence
	snapshot     string
	nativeCursor string
	calls        atomic.Int32
	block        *epochReplayBlock
}

func (p *epochReplayProvider) Describe(context.Context, *audit.DescribeRequest) (*audit.Description, error) {
	return &audit.Description{Major: 1, Profile: p.profile}, nil
}

func (p *epochReplayProvider) Query(ctx context.Context, r *audit.QueryRequest) (*audit.Page, error) {
	p.calls.Add(1)
	window := r.GetWindow()
	page := &audit.Page{SourceId: r.GetSourceId(), ProfileId: r.GetProfileId(), ProfileRevision: r.GetProfileRevision(), SnapshotId: p.snapshot,
		Coverage: &audit.Coverage{Requested: window, Attested: []*audit.Window{window}, Watermark: window.GetTo()}}
	if len(r.GetContinuation()) == 0 {
		page.Rows, page.Continuation = []*audit.Evidence{p.row}, []byte(p.nativeCursor)
		return page, nil
	}
	if r.GetSnapshotId() != p.snapshot || string(r.GetContinuation()) != p.nativeCursor {
		return nil, errors.New("incorrect native snapshot or position")
	}
	if p.block != nil {
		close(p.block.entered)
		<-ctx.Done()
		close(p.block.canceled)
		<-p.block.release
	}
	// The archive claims a fully covered empty tail. It cannot certify no
	// matching operations across an owner continuity boundary.
	return page, nil
}

func newEpochReplayService(t *testing.T, f epochReplayInput, provider *epochReplayProvider) (*Service, context.Context, Request, func(EpochPin) (<-chan struct{}, error)) {
	t.Helper()
	window := &epochReplayWindow{}
	ctx := context.WithValue(t.Context(), application.WindowKey, window)
	realm := invocation.NewWindowRealm(nil)
	scope, err := realm.AdmitWindow(window)
	require.NoError(t, err)
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, operation string, _ invocation.Target) error {
		if p != scope.Principal() || operation != ReadOperation {
			return errors.New("wrong replay principal or operation")
		}
		return nil
	}))
	route := Route{PluginID: "archive-owner", ConnectionID: f.ClusterNameDigest}
	target := &audit.ResourceRef{Provider: "fixture", Authority: f.NamespaceBeforeDigest, Type: "object", Id: f.PreRestoreMutation.Name, Incarnation: f.PreRestoreMutation.UIDDigest}
	allowed := &audit.Scope{Authority: target.GetAuthority(), Types: []string{target.GetType()}, IncludeUnscoped: true}
	modes := []audit.Mode{audit.Mode_RESOURCE}
	const source, profile, revision = "retained-archive", "staged-lab-receipts", "archive-revision"
	const adapter, artifact, fingerprint = "evidence-replay", "approved-artifact", "reviewed-description"
	provider.profile = &audit.ProfileReceipt{SourceId: source, ProfileId: profile, Revision: revision, Label: "Retained archive",
		Modes: modes, Scope: allowed, ResourceMatch: audit.MatchPrecision_ADDRESS, MaxRangeSeconds: 60, MaxRows: 2}
	provider.row = &audit.Evidence{Key: f.ProjectedPatch.Key, Time: timestamppb.New(f.ProjectedPatch.Time), TimePrecision: audit.TimePrecision_MICROSECOND,
		Stage: f.ProjectedPatch.Stage, Action: "patch", Phase: audit.Phase_COMPLETION, Outcome: audit.Outcome_SUCCEEDED,
		Target: &audit.ResourceRef{Provider: target.GetProvider(), Authority: target.GetAuthority(), Type: target.GetType(), Id: target.GetId()},
		Match:  audit.MatchPrecision_ADDRESS, Locator: &audit.Locator{Kind: "receipt", Ref: f.ProjectedPatch.Key}}
	provider.snapshot, provider.nativeCursor = f.Restored.Revision, f.OldWatchCursor
	s := NewService(Options{Realm: realm, Boundary: boundary, Epochs: &Epochs{},
		ResolveOwner: func(_ context.Context, actual Route) (OwnerLease, error) {
			if actual != route {
				return OwnerLease{}, errors.New("unexpected owner route")
			}
			return OwnerLease{Revision: f.EndpointAlias, Life: t.Context(), Current: func() bool { return true },
				AdmitTarget: func(_ context.Context, candidate *audit.ResourceRef) bool {
					return candidate.GetProvider() == target.GetProvider() && candidate.GetAuthority() == target.GetAuthority() &&
						candidate.GetType() == target.GetType() && candidate.GetScope() == target.GetScope() &&
						candidate.GetId() == target.GetId() && (candidate.GetIncarnation() == "" || candidate.GetIncarnation() == target.GetIncarnation())
				}, Release: func() {}}, nil
		},
		ResolveProvider: func(actual string) (ProviderLease, error) {
			if actual != adapter {
				return ProviderLease{}, errors.New("unexpected adapter")
			}
			return ProviderLease{Client: provider, Generation: 1, Artifact: artifact, Fingerprint: fingerprint,
				Life: t.Context(), Current: func() bool { return true }, Description: &audit.Description{Major: 1, Sources: []*audit.Source{{
					Id: source, Label: "Retained archive", Modes: modes, ResourceMatch: audit.MatchPrecision_ADDRESS, MaxRangeSeconds: 60, MaxRows: 2,
				}}}}, nil
		},
	})
	const viewID = "retained-evidence-view"
	bind := func(pin EpochPin) (<-chan struct{}, error) {
		retired := make(chan struct{})
		bindErr := s.Bind(scope.Principal(), Binding{Route: route, OwnerRevision: f.EndpointAlias, ProviderID: adapter,
			ProviderGeneration: 1, Artifact: artifact, Fingerprint: fingerprint, SourceID: source, ProfileID: profile,
			ProfileRevision: revision, Scope: allowed, Modes: modes, Resource: target, ViewID: viewID,
			Epoch: pin, OwnerLife: t.Context(), ProviderLife: t.Context(), OnRetire: func() { close(retired) }})
		return retired, bindErr
	}
	return s, ctx, Request{Route: route, Resource: target, From: f.ProjectedPatch.Time.Add(-time.Second), To: f.ProjectedPatch.Time.Add(time.Second), Limit: 2, ViewID: viewID}, bind
}

func waitEpochReader(t *testing.T, s *Service) {
	t.Helper()
	require.Eventually(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.active) == 0
	}, time.Second, time.Millisecond, "previous read did not release its reservation")
}

func waitEpochEvent(t *testing.T, ready <-chan struct{}) {
	t.Helper()
	select {
	case <-ready:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for the replay reader")
	}
}

func interruptEpochReplay(ctx context.Context, t *testing.T, s *Service, provider *epochReplayProvider, prior Request, pin EpochPin, continuity string) {
	t.Helper()
	block := &epochReplayBlock{entered: make(chan struct{}), canceled: make(chan struct{}), release: make(chan struct{})}
	provider.block = block
	defer func() {
		select {
		case <-block.release:
		default:
			close(block.release)
		}
	}()
	pending := make(chan Result, 1)
	go func() { pending <- s.Read(ctx, prior) }()
	waitEpochEvent(t, block.entered)
	if continuity == ContinuityRestored {
		// Separate external oracle, not a provider field or UID comparison.
		require.True(t, s.options.Epochs.DeclareRestore(pin))
	} else {
		// Only the generic reset is visible; the Kubernetes adapter,
		// not the host epoch, interprets a native expired watch.
		s.options.Epochs.RecordGap(prior.Route.PluginID, prior.Route.ConnectionID)
	}
	waitEpochEvent(t, block.canceled)
	select {
	case result := <-pending:
		require.Equal(t, StateResetRequired, result.State)
		require.Nil(t, result.Page)
	case <-time.After(time.Second):
		t.Fatal("epoch retirement did not release the caller")
	}
	close(block.release)
	waitEpochReader(t, s)
	provider.block = nil
}

func TestEvidenceEpochSnapshotReplay(t *testing.T) {
	f := readEpochReplay(t)
	for _, tc := range []struct {
		name       string
		continuity string
	}{
		{name: "trusted_restore", continuity: ContinuityRestored},
		{name: "watch_break_without_restore_declaration", continuity: ContinuityUnknown},
		{name: "no_observable_break", continuity: ContinuityUnverified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := &epochReplayProvider{}
			s, ctx, before, bind := newEpochReplayService(t, f, provider)
			pin, release, err := s.options.Epochs.Pin(before.Route)
			require.NoError(t, err)
			retired, err := bind(pin)
			release()
			require.NoError(t, err)
			first := s.Read(ctx, before)
			require.Equal(t, StateOK, first.State)
			require.NotNil(t, first.Page, "first page: %s", first.State)
			require.Equal(t, ContinuityUnverified, first.Page.Continuity)
			require.Len(t, first.Page.Rows, 1)
			require.Equal(t, f.ProjectedPatch.Key, first.Page.Rows[0].GetKey())
			require.NotEmpty(t, first.Page.Cursor)
			require.NotEqual(t, f.OldWatchCursor, first.Page.Cursor)
			waitEpochReader(t, s)

			prior := before
			prior.Cursor = first.Page.Cursor
			if tc.continuity == ContinuityUnverified {
				// A truly silent replacement is indistinguishable from reading
				// the same immutable archive. It does not upgrade continuity.
				tail := s.Read(ctx, prior)
				require.NotNil(t, tail.Page, "silent continuation: %s", tail.State)
				require.Equal(t, ContinuityUnverified, tail.Page.Continuity)
				waitEpochReader(t, s)
			} else {
				interruptEpochReplay(ctx, t, s, provider, prior, pin, tc.continuity)
				calls := provider.calls.Load()
				stale := s.Read(ctx, prior)
				require.Equal(t, StateResetRequired, stale.State)
				require.Nil(t, stale.Page)
				require.Equal(t, calls, provider.calls.Load(), "retired cursor reached the provider")
				waitEpochEvent(t, retired)
				_, staleErr := bind(pin)
				require.Error(t, staleErr, "approval from a dialog opened before the barrier must not bind the new epoch")
				unapproved := s.Read(ctx, before)
				require.Equal(t, StateNotConfigured, unapproved.State)
				require.Nil(t, unapproved.Page)
				require.Equal(t, calls, provider.calls.Load(), "stale approval must not dispatch a fresh query")
				freshPin, releaseFresh, pinErr := s.options.Epochs.Pin(before.Route)
				require.NoError(t, pinErr)
				_, bindErr := bind(freshPin)
				releaseFresh()
				require.NoError(t, bindErr)
				t.Log("retired cursor rejected before dispatch; in-flight read canceled; stale approval rejected; native view retired")
				require.False(t, s.options.Epochs.DeclareRestore(pin), "old declaration cannot alter the new epoch")
			}

			after := before
			after.Resource = &audit.ResourceRef{Provider: before.Resource.GetProvider(), Authority: f.NamespaceAfterDigest,
				Type: before.Resource.GetType(), Id: f.Restored.Name, Incarnation: f.Restored.UIDDigest}
			fresh := s.Read(ctx, after)
			require.NotNil(t, fresh.Page, "fresh baseline: %s", fresh.State)
			require.Equal(t, tc.continuity, fresh.Page.Continuity)
			require.Len(t, fresh.Page.Rows, 1)
			require.Equal(t, f.ProjectedPatch.Key, fresh.Page.Rows[0].GetKey())
			require.Equal(t, audit.MatchPrecision_ADDRESS, fresh.Page.Rows[0].GetMatch())
			require.Empty(t, fresh.Page.Rows[0].GetTarget().GetIncarnation(), "old metadata must not name the restored incarnation")
			require.NotEmpty(t, fresh.Page.Cursor)
			if tc.continuity != ContinuityUnverified {
				require.Equal(t, StatePartial, fresh.State)
				require.NotEqual(t, first.Page.Cursor, fresh.Page.Cursor, "a reused native position must not re-enable an old host cursor")
				waitEpochReader(t, s)
				calls := provider.calls.Load()
				reopened := s.Read(ctx, prior)
				require.Equal(t, StateResetRequired, reopened.State, "a new baseline must not revive an old consumer cursor")
				require.Nil(t, reopened.Page)
				require.Equal(t, calls, provider.calls.Load())
				after.Cursor = fresh.Page.Cursor
				empty := s.Read(ctx, after)
				require.Equal(t, StatePartial, empty.State)
				require.NotNil(t, empty.Page)
				require.Empty(t, empty.Page.Rows)
				require.Empty(t, empty.Page.Coverage.GetAttested(), "negative results may not certify across a gap")
				require.Nil(t, empty.Page.Coverage.GetWatermark())
				require.Len(t, empty.Page.Coverage.GetGaps(), 1)
				gap := empty.Page.Coverage.GetGaps()[0]
				require.Equal(t, audit.GapReason_UNKNOWN, gap.GetReason())
				require.Equal(t, after.From, gap.GetWindow().GetFrom().AsTime())
				require.Equal(t, after.To, gap.GetWindow().GetTo().AsTime())
				require.Equal(t, tc.continuity, empty.Page.Continuity)
			}
			t.Logf("prior_native=%s restored_object_revision=%s object_uid_equal=true namespace_uid_equal=true baseline=%s continuity=%s", f.OldWatchCursor, f.Restored.Revision, fresh.State, fresh.Page.Continuity)
		})
	}
}
