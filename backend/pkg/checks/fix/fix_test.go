package fix_test

import (
	"context"
	"encoding/json"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/fix"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const canary = "canary-s3cr3t"

//nolint:gochecknoglobals // One finding that every test asks about.
var finding = fix.Finding{Plugin: "fixture-plugin", Connection: "one", ID: "finding-1"}

func window(t *testing.T) context.Context {
	t.Helper()
	return invocation.NewScope(invocation.KindWindow).Context(t.Context())
}

// rig is a judger and a hub that hold what a test sets in them.
type rig struct {
	judged   checks.Judgement
	listed   []sdkaction.Descriptor
	judges   int
	listings int
	previews int
	preview  sdkaction.Preview

	requests []resourcev2.ActionRequest
	runs     []actions.FixRun
	observer func(actions.ActionSnapshot)
	// record and refusal are what RunFix answers.
	record  string
	refusal error
	// during runs inside RunFix, before it returns.
	during func()
}

func newRig() *rig {
	incarnation := "uid-1"
	return &rig{
		record:  "record-1",
		preview: sdkaction.Preview{Revision: "7"},
		judged: checks.Judgement{
			State: checks.JudgeFires, Check: "fixture-plugin/stopped", CheckTitle: "A widget is stopped", CheckVersion: "1.0.0",
			Version: 3,
			Reference: resourcev2.ResourceReference{
				Address:     resourcev2.ResourceAddress{Provider: "fixture-plugin", Authority: "cluster-one", Type: "widgets", ID: "one"},
				Incarnation: &incarnation,
			},
			Declared: []check.Fix{
				{
					ID: "resume", Title: "Resume the widget", Action: &check.ActionRef{Plugin: "fixture-plugin", ID: "widget.patch"},
					Rollback: &check.Rollback{Action: &check.ActionRef{Plugin: "fixture-plugin", ID: "widget.patch"}},
				},
				{ID: "read", Title: "Read the guide", Steps: "guide.md"},
			},
			Result: check.Result{
				Outcome: check.OutcomeFire, Message: "The widget one is stopped.",
				Evidence: []check.EvidenceItem{{Name: "paused", Value: json.RawMessage(`true`)}},
			},
			Fixes:  []eval.FixCall{{ID: "resume", Params: json.RawMessage(`{"paused":false}`), Rollback: json.RawMessage(`{"paused":true}`)}},
			Params: map[string]json.RawMessage{"after": json.RawMessage(`5`)},
		},
		listed: []sdkaction.Descriptor{{
			ID: "widget.patch", Label: "Patch", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite,
			Preview: sdkaction.PreviewDryRun,
			ParamsSchema: &sdkaction.Schema{
				Properties:           map[string]sdkaction.SchemaProperty{"paused": {Type: sdkaction.SchemaBoolean}, "note": {Type: sdkaction.SchemaString}},
				AdditionalProperties: new(false),
			},
		}},
	}
}

func (r *rig) Judge(context.Context, string, string, string) (checks.Judgement, error) {
	r.judges++
	return r.judged, nil
}

func (r *rig) ListTypeActions(context.Context, string, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error) {
	r.listings++
	return r.listed, nil
}

func (r *rig) Preview(context.Context, string, resourcev2.ActionRequest) (sdkaction.Preview, actions.ActionObservation, error) {
	r.previews++
	return r.preview, actions.ActionObservation{}, nil
}

func (r *rig) RunFix(_ context.Context, _ string, request resourcev2.ActionRequest, run actions.FixRun, observer func(actions.ActionSnapshot)) (string, error) {
	r.requests, r.runs, r.observer = append(r.requests, request), append(r.runs, run), observer
	if r.during != nil {
		r.during()
	}
	return r.record, r.refusal
}

func (r *rig) coordinator() *fix.Coordinator { return fix.New(r, r) }

// offer is the offer of the action fix.
func offer(t *testing.T, c *fix.Coordinator) fix.Offer {
	t.Helper()
	answer, err := c.Offers(window(t), finding)
	require.NoError(t, err)
	require.Len(t, answer.Offers, 2)
	return answer.Offers[0]
}

func TestOffersNameEveryFixOfTheCheck(t *testing.T) {
	r := newRig()

	answer, err := r.coordinator().Offers(window(t), finding)

	require.NoError(t, err)
	require.Equal(t, checks.JudgeFires, answer.State)
	require.Len(t, answer.Offers, 2)
	first := answer.Offers[0]
	assert.Len(t, first.Hash, 64)
	first.Hash = ""
	assert.Equal(t, fix.Offer{
		ID: "resume", Title: "Resume the widget", Kind: fix.KindAction, Effect: sdkaction.EffectWrite, Verify: 5 * time.Minute,
		Rollback: fix.RollbackBound,
	}, first)
	assert.Equal(t, fix.Offer{ID: "read", Title: "Read the guide", Kind: fix.KindManual, Verify: 5 * time.Minute}, answer.Offers[1])
}

func TestEveryReasonNotToOfferAFix(t *testing.T) {
	cases := map[string]struct {
		spoil  func(r *rig)
		reason fix.Reason
	}{
		"clear":            {func(r *rig) { r.judged.State = checks.JudgeClear }, fix.ReasonNotFiring},
		"gone":             {func(r *rig) { r.judged.State = checks.JudgeGone }, fix.ReasonNotFiring},
		"unproven":         {func(r *rig) { r.judged.State = checks.JudgeUnproven }, fix.ReasonUnproven},
		"no action":        {func(r *rig) { r.listed = nil }, fix.ReasonActionMissing},
		"another plugin":   {func(r *rig) { r.judged.Declared[0].Action.Plugin = "other-plugin" }, fix.ReasonUnsupported},
		"a host action":    {func(r *rig) { r.judged.Declared[0].Action.Plugin = "omniview" }, fix.ReasonUnsupported},
		"a related target": {func(r *rig) { r.judged.Declared[0].Target = "owner" }, fix.ReasonUnsupported},
		"a read":           {func(r *rig) { r.listed[0].Effect = sdkaction.EffectRead }, fix.ReasonUnsupported},
		"an open view":     {func(r *rig) { r.listed[0].Effect = sdkaction.EffectOpenUI }, fix.ReasonUnsupported},
		"a stream":         {func(r *rig) { r.listed[0].Streaming = true }, fix.ReasonUnsupported},
		"a lent connection": {
			func(r *rig) { r.listed[0].ConnectionOwner = "other-plugin" }, fix.ReasonUnsupported,
		},
		"a type action":   {func(r *rig) { r.listed[0].Scope = sdkaction.ScopeType }, fix.ReasonUnsupported},
		"disabled":        {func(r *rig) { r.judged.Fixes = nil }, fix.ReasonUnsupported},
		"no dry run":      {func(r *rig) { r.listed[0].Preview = "" }, fix.ReasonNoPreview},
		"no incarnation":  {func(r *rig) { r.judged.Reference.Incarnation = nil }, fix.ReasonNoPreview},
		"an expression":   {func(r *rig) { r.judged.Fixes[0] = eval.FixCall{ID: "resume", Reason: check.ReasonMissing} }, fix.ReasonParams},
		"not the schema":  {func(r *rig) { r.judged.Fixes[0].Params = json.RawMessage(`{"paused":"no"}`) }, fix.ReasonParams},
		"unknown member":  {func(r *rig) { r.judged.Fixes[0].Params = json.RawMessage(`{"other":1}`) }, fix.ReasonParams},
		"no schema":       {func(r *rig) { r.listed[0].ParamsSchema = nil }, fix.ReasonParams},
		"over the cap":    {func(r *rig) { r.judged.Fixes[0].Params = params(strings.Repeat("a", 1<<20)) }, fix.ReasonParams},
		"a hidden letter": {func(r *rig) { r.judged.Fixes[0].Params = params("a\u202eb") }, fix.ReasonParams},
		"withheld":        {func(r *rig) { r.judged.Fixes[0].Params = params("[withheld]") }, fix.ReasonWithheld},
		"a secret":        {func(r *rig) { r.judged.Fixes[0].Params = params("password=" + canary) }, fix.ReasonWithheld},
		"a secret name":   {func(r *rig) { r.judged.Fixes[0].Params = json.RawMessage(`{"password":"` + canary + `"}`) }, fix.ReasonWithheld},
		"a secret in the rollback": {
			func(r *rig) { r.judged.Fixes[0].Rollback = params("password=" + canary) }, fix.ReasonWithheld,
		},
		"a sensitive type": {func(r *rig) { r.judged.Sensitive, r.judged.Fixes = true, nil }, fix.ReasonWithheld},
		"forbidden evidence": {
			func(r *rig) {
				r.judged.Result.Evidence = append(r.judged.Result.Evidence, check.EvidenceItem{Name: "owner", Reason: check.ReasonForbidden})
			}, fix.ReasonWithheld,
		},
		"a forbidden param": {
			func(r *rig) { r.judged.Fixes[0] = eval.FixCall{ID: "resume", Reason: check.ReasonForbidden} }, fix.ReasonWithheld,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := newRig()
			tc.spoil(r)

			got := offer(t, r.coordinator())

			assert.Equal(t, tc.reason, got.Reason)
			assert.Empty(t, got.Hash)
		})
	}
}

func params(note string) json.RawMessage {
	encoded, _ := json.Marshal(map[string]any{"note": note})
	return encoded
}

func TestTheHashChangesWithEachOfItsMembers(t *testing.T) {
	base := offer(t, newRig().coordinator()).Hash
	require.Equal(t, base, offer(t, newRig().coordinator()).Hash, "the same finding has the same offer")

	seen := map[string]string{base: "nothing"}
	for name, change := range map[string]func(r *rig){
		"check":       func(r *rig) { r.judged.Check = "fixture-plugin/other" },
		"version":     func(r *rig) { r.judged.CheckVersion = "1.0.1" },
		"fix":         func(r *rig) { r.judged.Declared[0].ID, r.judged.Fixes[0].ID = "start", "start" },
		"incarnation": func(r *rig) { other := "uid-2"; r.judged.Reference.Incarnation = &other },
		"address":     func(r *rig) { r.judged.Reference.Address.ID = "two" },
		"part":        func(r *rig) { r.judged.Part = &resourcev2.Part{Kind: "slot", Name: "a"} },
		"evidence":    func(r *rig) { r.judged.Result.Evidence[0].Value = json.RawMessage(`false`) },
		"params":      func(r *rig) { r.judged.Fixes[0].Params = json.RawMessage(`{"paused":true}`) },
		"rollback":    func(r *rig) { r.judged.Fixes[0].Rollback = json.RawMessage(`{"paused":false}`) },
		"effective":   func(r *rig) { r.judged.Params["after"] = json.RawMessage(`6`) },
		"descriptor":  func(r *rig) { r.listed[0].Effect = sdkaction.EffectDestructive },
	} {
		r := newRig()
		change(r)
		hash := offer(t, r.coordinator()).Hash
		require.Len(t, hash, 64, name)
		assert.Empty(t, seen[hash], "%s leaves the hash as %s", name, seen[hash])
		seen[hash] = name
	}
	for name, other := range map[string]fix.Finding{
		"plugin":     {Plugin: "fixture-plugin", Connection: "one", ID: "finding-2"},
		"connection": {Plugin: "fixture-plugin", Connection: "two", ID: "finding-1"},
	} {
		answer, err := newRig().coordinator().Offers(window(t), other)
		require.NoError(t, err)
		require.NotEmpty(t, answer.Offers, name)
		assert.NotEqual(t, base, answer.Offers[0].Hash, name)
	}
}

// Nobody but a window of the host reaches the judge or the hub.
func TestOnlyAWindowAsksForFixes(t *testing.T) {
	for name, scope := range map[string]*invocation.Scope{
		"an agent":      invocation.ForAgent("session-1"),
		"a plugin":      invocation.ForPlugin("fixture-plugin"),
		"the host":      invocation.NewScope(invocation.KindHost),
		"an automation": invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "fixture-plugin", "one")),
		"nobody":        nil,
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig()
			c := r.coordinator()
			ctx := t.Context()
			if scope != nil {
				ctx = scope.Context(ctx)
			}

			_, offers := c.Offers(ctx, finding)
			_, preview := c.PreviewFix(ctx, finding, "resume")
			_, apply := c.ApplyFix(ctx, finding, "resume", offer(t, newRig().coordinator()).Hash)

			require.Error(t, offers)
			require.Error(t, preview)
			require.Error(t, apply)
			assert.Zero(t, r.judges+r.listings+r.previews+len(r.requests))
		})
	}
}

func apply(t *testing.T, c *fix.Coordinator, hash string) (fix.Applied, error) {
	t.Helper()
	return c.ApplyFix(window(t), finding, "resume", hash)
}

func TestApplyRunsWhatTheOfferWasMadeOf(t *testing.T) {
	r := newRig()
	r.listed[0].Effect = sdkaction.EffectDestructive
	r.listed[0].Confirmation = &sdkaction.Confirmation{Title: "Patch the widget"}
	c := r.coordinator()
	hash := offer(t, c).Hash

	applied, err := apply(t, c, hash)

	require.NoError(t, err)
	assert.Equal(t, fix.Applied{Record: "record-1"}, applied)
	require.Len(t, r.requests, 1)
	request, run := r.requests[0], r.runs[0]
	assert.Equal(t, "widget.patch", request.Action)
	assert.Equal(t, "one", request.Route.Connection)
	assert.Equal(t, r.judged.Reference, request.Reference)
	// What asks and confirms is the action's own descriptor.
	require.NotNil(t, request.ExpectedDescriptor)
	assert.Equal(t, r.listed[0], *request.ExpectedDescriptor)
	assert.Nil(t, request.ExpectedRevision)
	input, err := resourcev2.NativeFromValue(request.Input)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"paused": false}, input)
	require.NoError(t, run.Origin.Validate())
	assert.Equal(t, "fix", run.Origin.Kind)
	assert.Equal(t, hash, run.Origin.EvidenceHash)
	assert.Equal(t, "finding-1", run.Origin.FindingID)
	assert.Equal(t, "resume", run.Origin.FixID)
	assert.Equal(t, "A widget is stopped", run.Context.CheckTitle)
	assert.Equal(t, "The widget one is stopped.", run.Context.Message)
	require.Len(t, run.Context.Evidence, 1)
	require.NotNil(t, run.Fence)
}

func TestAStaleOfferIsRefusedWithTheFreshOneAndNoDryRun(t *testing.T) {
	r := newRig()
	c := r.coordinator()
	hash := offer(t, c).Hash
	r.judged.Result.Evidence[0].Value = json.RawMessage(`false`)

	applied, err := apply(t, c, hash)

	require.Error(t, err)
	require.NotNil(t, applied.Fresh)
	require.Len(t, applied.Fresh.Offers, 2)
	assert.NotEqual(t, hash, applied.Fresh.Offers[0].Hash)
	assert.Empty(t, applied.Fresh.Offers[0].Reason)
	assert.Empty(t, r.requests)
	assert.Zero(t, r.previews)
	// The refusal holds nothing.
	_, err = apply(t, c, applied.Fresh.Offers[0].Hash)
	require.NoError(t, err)
}

func TestTheFenceRefusesWhatChangedWhileThePersonWasAsked(t *testing.T) {
	for name, change := range map[string]func(r *rig){
		"nothing":   nil,
		"it clears": func(r *rig) { r.judged.State = checks.JudgeClear },
		"another object": func(r *rig) {
			other := "uid-2"
			r.judged.Reference.Incarnation = &other
		},
		"other evidence": func(r *rig) { r.judged.Result.Evidence[0].Value = json.RawMessage(`false`) },
		"unproven":       func(r *rig) { r.judged.State = checks.JudgeUnproven },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig()
			c := r.coordinator()
			_, err := apply(t, c, offer(t, c).Hash)
			require.NoError(t, err)
			listings := r.listings
			if change != nil {
				change(r)
			}

			err = r.runs[0].Fence(t.Context())

			if change == nil {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, "changed while you were asked")
			}
			assert.Equal(t, listings, r.listings, "the fence calls no plugin")
		})
	}
}

func TestOneRunOfAFindingAtATime(t *testing.T) {
	r := newRig()
	c := r.coordinator()
	hash := offer(t, c).Hash
	var second error
	var while fix.Offer
	r.during = func() {
		r.during = nil
		// The second apply arrives while the first asks.
		_, second = apply(t, c, hash)
		while = offer(t, c)
	}

	_, err := apply(t, c, hash)

	require.NoError(t, err)
	require.Error(t, second)
	assert.Equal(t, fix.ReasonRunning, while.Reason)
	assert.Empty(t, while.Hash)
	assert.Len(t, r.requests, 1, "one question")
	assert.Equal(t, fix.ReasonRunning, offer(t, c).Reason, "it runs until its record ends")

	r.observer(actions.ActionSnapshot{})

	assert.Equal(t, hash, offer(t, c).Hash)
}

func TestARefusedRunHoldsNothing(t *testing.T) {
	for name, spoil := range map[string]func(r *rig){
		// Approval denied, a preview error and a window that closes all come back with no record.
		"refused with no record": func(r *rig) { r.record, r.refusal = "", context.Canceled },
		"a record that ended at once": func(r *rig) {
			r.refusal = context.Canceled
			r.during = func() { r.observer(actions.ActionSnapshot{}) }
		},
		"a panic": func(r *rig) { r.during = func() { panic("fixture") } },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig()
			c := r.coordinator()
			hash := offer(t, c).Hash
			spoil(r)

			func() {
				defer func() { _ = recover() }()
				_, _ = apply(t, c, hash)
			}()

			require.Len(t, r.requests, 1)
			assert.Equal(t, hash, offer(t, c).Hash)
		})
	}
}

func TestPreviewBuildsItsOwnParamsAndSaysWhenNothingPinsThem(t *testing.T) {
	r := newRig()
	c := r.coordinator()

	got, err := c.PreviewFix(window(t), finding, "resume")
	require.NoError(t, err)
	assert.Equal(t, "7", got.Preview.Revision)
	assert.Equal(t, offer(t, c).Hash, got.Offer.Hash)

	r.preview.Revision = ""
	got, err = c.PreviewFix(window(t), finding, "resume")
	require.NoError(t, err)
	assert.Equal(t, fix.ReasonUnpinned, got.Offer.Reason)
	assert.Empty(t, got.Offer.Hash)
	assert.Equal(t, sdkaction.Preview{}, got.Preview)
}

func TestNoAnswerContextOrErrorHoldsAWithheldValue(t *testing.T) {
	r := newRig()
	r.judged.Fixes[0].Params = params("password=" + canary)
	c := r.coordinator()

	answer, err := c.Offers(window(t), finding)
	require.NoError(t, err)
	previewed, err := c.PreviewFix(window(t), finding, "resume")
	require.NoError(t, err)
	applied, err := apply(t, c, strings.Repeat("a", 64))
	require.Error(t, err)

	encoded, marshal := json.Marshal([]any{answer, previewed, applied, err.Error()})
	require.NoError(t, marshal)
	assert.NotContains(t, string(encoded), canary)
	assert.Zero(t, r.previews+len(r.requests))
}

func TestWhatTheQuestionIsToldIsCutAndCleaned(t *testing.T) {
	r := newRig()
	r.judged.CheckTitle = "Stopped\u202e widget " + strings.Repeat("é", 400)
	r.judged.Result.Message = "password=" + canary + " " + strings.Repeat("é", 4096)
	r.judged.Result.Evidence = nil
	for i := range 40 {
		r.judged.Result.Evidence = append(r.judged.Result.Evidence, check.EvidenceItem{
			Name: "row" + strconv.Itoa(i), Value: json.RawMessage(`"` + strings.Repeat("é", 4096) + `"`),
		})
	}
	c := r.coordinator()

	_, err := apply(t, c, offer(t, c).Hash)

	require.NoError(t, err)
	told := r.runs[0].Context
	assert.LessOrEqual(t, len(told.CheckTitle), actions.MaxCheckTitleBytes)
	assert.LessOrEqual(t, len(told.Message), actions.MaxFindingBytes)
	assert.NotContains(t, told.Message, canary)
	require.Len(t, told.Evidence, actions.MaxEvidenceRows)
	for _, row := range told.Evidence {
		assert.LessOrEqual(t, len(row.Value), actions.MaxEvidenceValueBytes)
	}
}

// The door is shut: nothing of the host imports the coordinator yet, so no caller reaches it. The change that opens it
// adds its importer here. The coordinator itself knows nothing of the resource host.
func TestNothingAppliesAFixYet(t *testing.T) {
	const module, self = "github.com/omniviewdev/omniview/", "backend/pkg/checks/fix"
	openedBy := map[string]bool{}
	root := "../../../.."
	require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if name := entry.Name(); path != root && (strings.HasPrefix(name, ".") || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		dir := filepath.ToSlash(filepath.Dir(strings.TrimPrefix(filepath.ToSlash(path), root+"/")))
		for _, imported := range file.Imports {
			target := strings.TrimPrefix(strings.Trim(imported.Path.Value, `"`), module)
			if dir == self {
				assert.NotContains(t, target, "pkg/plugin/resource", path)
			} else if target == self {
				assert.True(t, openedBy[dir], "%s imports the fix coordinator", path)
			}
		}
		return nil
	}))
}
