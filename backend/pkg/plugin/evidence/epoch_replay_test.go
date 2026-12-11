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

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	audit "github.com/omniviewdev/plugin-sdk/pkg/audit/v1"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type replayObject struct {
	Name, UIDDigest, Revision string
}

type epochReplayInput struct {
	Schema, ClusterNameDigest, EndpointAlias               string
	NamespaceBeforeDigest, NamespaceAfterDigest             string
	SnapshotCut, PreRestoreMutation, Restored               replayObject
	OldListCursor, OldWatchCursor, NewListCursor             string
	OldWatchHTTPStatus, OldWatchError, SnapshotCutRevision   int
	CreateAfterRestoreHTTPStatus                            int
	LogicalClusterChanged                                  bool
	ProjectedPatch                                         struct {
		Key, Stage string
		Time       time.Time
		HTTPStatus int
	}
	ProjectedCreate struct {
		Key        string
		HTTPStatus int
	}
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
	page := &audit.Page{SourceId: r.SourceId, ProfileId: r.ProfileId, ProfileRevision: r.ProfileRevision, SnapshotId: p.snapshot,
		Coverage: &audit.Coverage{Requested: r.Window, Attested: []*audit.Window{r.Window}, Watermark: r.Window.To}}
	if len(r.Continuation) == 0 {
		page.Rows, page.Continuation = []*audit.Evidence{p.row}, []byte(p.nativeCursor)
		return page, nil
	}
	if r.SnapshotId != p.snapshot || string(r.Continuation) != p.nativeCursor {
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
	ctx := context.WithValue(t.Context(), application.WindowKey, &epochReplayWindow{})
	realm := invocation.NewWindowRealm(nil)
	scope, err := realm.AdmitWindow(ctx.Value(application.WindowKey).(application.Window))
	require.NoError(t, err)
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, operation string, _ invocation.Target) error {
		if p != scope.Principal() || operation != ReadOperation {
			return errors.New("wrong replay principal or operation")
		}
		return nil
	}))
	route := Route{PluginID: "archive-owner", ConnectionID: f.ClusterNameDigest}
	target := &audit.ResourceRef{Provider: "fixture", Authority: f.NamespaceBeforeDigest, Type: "object", Id: f.PreRestoreMutation.Name, Incarnation: f.PreRestoreMutation.UIDDigest}
	allowed := &audit.Scope{Authority: target.Authority, Types: []string{target.Type}, IncludeUnscoped: true}
	modes := []audit.Mode{audit.Mode_RESOURCE}
	const source, profile, revision = "retained-archive", "staged-lab-receipts", "archive-revision"
	const adapter, artifact, fingerprint = "evidence-replay", "approved-artifact", "reviewed-description"
	provider.profile = &audit.ProfileReceipt{SourceId: source, ProfileId: profile, Revision: revision, Label: "Retained archive",
		Modes: modes, Scope: allowed, ResourceMatch: audit.MatchPrecision_ADDRESS, MaxRangeSeconds: 60, MaxRows: 2}
	provider.row = &audit.Evidence{Key: f.ProjectedPatch.Key, Time: timestamppb.New(f.ProjectedPatch.Time), TimePrecision: audit.TimePrecision_MICROSECOND,
		Stage: f.ProjectedPatch.Stage, Action: "patch", Phase: audit.Phase_COMPLETION, Outcome: audit.Outcome_SUCCEEDED,
		Target: &audit.ResourceRef{Provider: target.Provider, Authority: target.Authority, Type: target.Type, Id: target.Id},
		Match: audit.MatchPrecision_ADDRESS, Locator: &audit.Locator{Kind: "receipt", Ref: f.ProjectedPatch.Key}}
	provider.snapshot, provider.nativeCursor = f.Restored.Revision, f.OldWatchCursor
	s := NewService(Options{Realm: realm, Boundary: boundary, Epochs: &Epochs{},
		ResolveOwner: func(_ context.Context, actual Route) (OwnerLease, error) {
			if actual != route {
				return OwnerLease{}, errors.New("unexpected owner route")
			}
			return OwnerLease{Revision: f.EndpointAlias, Life: t.Context(), Current: func() bool { return true },
				AdmitTarget: func(_ context.Context, candidate *audit.ResourceRef) bool {
					return candidate.Provider == target.Provider && candidate.Authority == target.Authority && candidate.Type == target.Type &&
						candidate.Scope == target.Scope && candidate.Id == target.Id && (candidate.Incarnation == "" || candidate.Incarnation == target.Incarnation)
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
		err := s.Bind(scope.Principal(), Binding{Route: route, OwnerRevision: f.EndpointAlias, ProviderID: adapter,
			ProviderGeneration: 1, Artifact: artifact, Fingerprint: fingerprint, SourceID: source, ProfileID: profile,
			ProfileRevision: revision, Scope: allowed, Modes: modes, Resource: target, ViewID: viewID,
			Epoch: pin, OwnerLife: t.Context(), ProviderLife: t.Context(), OnRetire: func() { close(retired) }})
		return retired, err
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
			require.Equal(t, f.ProjectedPatch.Key, first.Page.Rows[0].Key)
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
				if tc.continuity == ContinuityRestored {
					// Separate external oracle, not a provider field or UID comparison.
					require.True(t, s.options.Epochs.DeclareRestore(pin))
				} else {
					// Only the generic reset is visible; the Kubernetes adapter,
					// not the host epoch, interprets a native expired watch.
					s.options.Epochs.RecordGap(before.Route.PluginID, before.Route.ConnectionID)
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
				calls := provider.calls.Load()
				stale := s.Read(ctx, prior)
				require.Equal(t, StateResetRequired, stale.State)
				require.Nil(t, stale.Page)
				require.Equal(t, calls, provider.calls.Load(), "retired cursor reached the provider")
				waitEpochEvent(t, retired)
				_, err := bind(pin)
				require.Error(t, err, "approval from a dialog opened before the barrier must not bind the new epoch")
				unapproved := s.Read(ctx, before)
				require.Equal(t, StateNotConfigured, unapproved.State)
				require.Nil(t, unapproved.Page)
				require.Equal(t, calls, provider.calls.Load(), "stale approval must not dispatch a fresh query")
				freshPin, release, err := s.options.Epochs.Pin(before.Route)
				require.NoError(t, err)
				_, err = bind(freshPin)
				release()
				require.NoError(t, err)
				t.Log("retired cursor rejected before dispatch; in-flight read canceled; stale approval rejected; native view retired")
				require.False(t, s.options.Epochs.DeclareRestore(pin), "old declaration cannot alter the new epoch")
			}

			after := before
			after.Resource = &audit.ResourceRef{Provider: before.Resource.Provider, Authority: f.NamespaceAfterDigest,
				Type: before.Resource.Type, Id: f.Restored.Name, Incarnation: f.Restored.UIDDigest}
			fresh := s.Read(ctx, after)
			require.NotNil(t, fresh.Page, "fresh baseline: %s", fresh.State)
			require.Equal(t, tc.continuity, fresh.Page.Continuity)
			require.Len(t, fresh.Page.Rows, 1)
			require.Equal(t, f.ProjectedPatch.Key, fresh.Page.Rows[0].Key)
			require.Equal(t, audit.MatchPrecision_ADDRESS, fresh.Page.Rows[0].Match)
			require.Empty(t, fresh.Page.Rows[0].Target.Incarnation, "old metadata must not name the restored incarnation")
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
				require.Empty(t, empty.Page.Coverage.Attested, "negative results may not certify across a gap")
				require.Nil(t, empty.Page.Coverage.Watermark)
				require.Len(t, empty.Page.Coverage.Gaps, 1)
				gap := empty.Page.Coverage.Gaps[0]
				require.Equal(t, audit.GapReason_UNKNOWN, gap.Reason)
				require.Equal(t, after.From, gap.Window.From.AsTime())
				require.Equal(t, after.To, gap.Window.To.AsTime())
				require.Equal(t, tc.continuity, empty.Page.Continuity)
			}
			t.Logf("prior_native=%s restored_object_revision=%s object_uid_equal=true namespace_uid_equal=true baseline=%s continuity=%s", f.OldWatchCursor, f.Restored.Revision, fresh.State, fresh.Page.Continuity)
		})
	}
}
