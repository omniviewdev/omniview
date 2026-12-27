package resource

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The secrets a stored object and its edited copy hold. Neither is ever logged, recorded, shown or put in a question.
const (
	applySecret    = "private-apply-credential"
	applySecretNew = "private-apply-replacement"
)

type applyFixture struct {
	ctrl      *controller
	provider  *mockProvider
	activity  *hostactivity.Service
	history   *deleteHistoryProbe
	logs      *logtest.RecordingSink
	stored    resourcev2.Record
	mutations []resourcev2.MutationRequest
	gets      int
	asked     []access.Confirmation
	approve   bool
	// onAsk runs while the person is asked, before the answer.
	onAsk func()
}

func newApplyFixture(t *testing.T) *applyFixture {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	f := &applyFixture{ctrl: ctrl, provider: finiteTestProvider("native"), approve: true, logs: &logtest.RecordingSink{}}
	ctrl.logger = logging.New(logging.Config{Backend: logging.NewSinkBackend(f.logs), Level: logging.NewLevelController(logging.LevelDebug)})
	ctrl.SetChangeListConsent(true)
	f.activity = newTestActionRecorder(t, ctrl)
	f.history = observeDeleteHistory(ctrl, f.activity)
	ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(_ context.Context, confirmation access.Confirmation) (bool, error) {
		f.asked = append(f.asked, confirmation)
		if f.onAsk != nil {
			f.onAsk()
		}
		return f.approve, nil
	})))
	f.provider.GetFunc = func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
		f.gets++
		record := f.stored
		record.Reference.Address = request.Reference.Address
		return record, nil
	}
	f.provider.MutateFunc = func(_ context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
		f.mutations = append(f.mutations, request)
		if request.ExpectedRevision != nil && *request.ExpectedRevision != *f.stored.SourceRevision {
			// A provider's sentence may echo what it was sent. The host never shows it.
			return resourcev2.Record{}, resourcev2.NewError("CONFLICT", "token "+applySecretNew+" is stale")
		}
		record := f.stored
		record.Reference = request.Reference
		record.Body = request.Input
		return record, nil
	}
	registerMockPlugin(ctrl, "p1", f.provider)
	address := admittedGetRequest(t, ctrl, "p1", "conn-1", "pods", "pod-1").Request.Reference.Address
	f.stored = canonicalTestRecord(address.Provider, address.Authority, address.Type, address.ID)
	f.stored.Reference.Incarnation = new("uid-1")
	f.stored.SourceRevision = new("r1")
	f.stored.Body = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
		"name":     {Kind: "string", String: "pod-1"},
		"replicas": {Kind: "int64", Int: "1"},
		"token":    {Kind: "string", String: applySecret},
	}}
	return f
}

// restore is the object stored again: another record at another revision, which shares nothing with the one read before.
func (f *applyFixture) restore(revision string, change func(map[string]resourcev2.Value)) {
	body := maps.Clone(f.stored.Body.Map)
	change(body)
	f.stored.SourceRevision, f.stored.Body = &revision, obj(body)
}

func (f *applyFixture) request(t *testing.T, revision string, body map[string]resourcev2.Value) actions.ApplyRequest {
	t.Helper()
	get := admittedGetRequest(t, f.ctrl, "p1", "conn-1", "pods", "pod-1")
	reference := get.Request.Reference
	reference.Incarnation = new("uid-1")
	object := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
		"name":     {Kind: "string", String: "pod-1"},
		"replicas": {Kind: "int64", Int: "3"},
		"token":    {Kind: "string", String: applySecret},
	}}
	for key, value := range body {
		object.Map[key] = value
	}
	return actions.ApplyRequest{Route: get.Request.Route, Reference: reference, Input: resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
		"object": object, "expectedRevision": {Kind: "string", String: revision},
	}}}
}

func (f *applyFixture) preview(t *testing.T, input actions.ApplyRequest) (sdkaction.Preview, error) {
	t.Helper()
	preview, err := f.previewApply(t, input)
	return preview.Preview, err
}

func (f *applyFixture) previewApply(t *testing.T, input actions.ApplyRequest) (actions.ApplyPreview, error) {
	t.Helper()
	return f.ctrl.PreviewApply(applyWindow(t), "p1", resourcev2.ActionRequest{
		Route: input.Route, Reference: input.Reference, Action: actions.ApplyActionID, Input: input.Input,
	})
}

func applyWindow(t *testing.T) context.Context {
	t.Helper()
	return invocation.NewScope(invocation.KindWindow).Context(t.Context())
}

// requireNoSecret scans everything an apply leaves behind or answers with.
func requireNoSecret(t *testing.T, f *applyFixture, parts ...any) {
	t.Helper()
	parts = append(parts, f.asked, f.activity.Snapshot(), f.logs.Records())
	for len(f.history.starts) > 0 {
		// A recorded start holds no input value, which has no JSON form: it is read as text.
		parts = append(parts, fmt.Sprintf("%+v", <-f.history.starts))
	}
	for _, part := range parts {
		encoded, err := json.Marshal(part)
		require.NoError(t, err)
		for _, secret := range []string{applySecret, applySecretNew} {
			require.NotContains(t, string(encoded), secret)
			require.NotContains(t, fmt.Sprintf("%+v", part), secret)
		}
	}
}

// The run asks with the change list, writes once with the fence, and leaves one activity operation and one ActionRun under the apply digest.
func TestApplyAsksWithTheChangeListAndWritesOnce(t *testing.T) {
	f := newApplyFixture(t)
	input := f.request(t, "r1", nil)
	record, err := f.ctrl.RunApply(applyWindow(t), "p1", input)
	require.NoError(t, err)

	require.Len(t, f.asked, 1)
	question := f.asked[0]
	require.Equal(t, "exact", question.Stage)
	require.Equal(t, string(sdkaction.EffectWrite), question.Effect)
	require.NotNil(t, question.Context)
	require.True(t, question.Context.Unchecked)
	require.NotNil(t, question.Context.PreviewedAt)
	require.Equal(t, []access.Change{{Path: "/replicas", Op: "replace", Before: "1", After: "3"}}, question.Context.Changes)
	require.Zero(t, question.Context.OmittedChanges)
	require.Contains(t, question.ArgumentsJSON, `"sha256":"`)

	require.Len(t, f.mutations, 1)
	write := f.mutations[0]
	require.Equal(t, "update", write.Operation)
	require.Equal(t, new("r1"), write.ExpectedRevision)
	require.Equal(t, input.Input.Map["object"], write.Input)

	require.Equal(t, "Apply resource", record.Presentation.Title)
	records := f.activity.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, string(sdkaction.OutcomeSucceeded), records[0].Task.State)
	require.Len(t, f.history.starts, 1)
	require.Equal(t, actions.ApplyActionID, (<-f.history.starts).Request.Action)
	require.Len(t, f.history.outcomes, 1)
	require.Equal(t, sdkaction.OutcomeSucceeded, (<-f.history.outcomes).outcome)
	requireNoSecret(t, f, record)
}

// Changing a credential lists the change with both values withheld, in the preview and the question; nothing an apply leaves behind holds either value.
func TestApplyOfACredentialShowsNeitherValue(t *testing.T) {
	f := newApplyFixture(t)
	input := f.request(t, "r1", map[string]resourcev2.Value{"token": {Kind: "string", String: applySecretNew}})
	preview, err := f.preview(t, input)
	require.NoError(t, err)
	require.Contains(t, preview.Changes, sdkaction.Change{Path: "/token", Op: sdkaction.ChangeReplace})
	record, err := f.ctrl.RunApply(applyWindow(t), "p1", input)
	require.NoError(t, err)
	require.Contains(t, f.asked[0].Context.Changes, access.Change{Path: "/token", Op: "replace"})
	requireNoSecret(t, f, preview, record)
}

// A field the type's schema marks write-only or sensitive is withheld like a credential-named one.
func TestApplyWithholdsWhatTheSchemaMarksPrivate(t *testing.T) {
	f := newApplyFixture(t)
	f.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
		return inlineSchemaBinding(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{` +
			`"apiKey":{"type":"string","writeOnly":true},"note":{"type":"object","x-sensitive":true},"replicas":{"type":"integer"}}}`), nil
	}
	f.stored.Body.Map["apiKey"] = resourcev2.Value{Kind: "string", String: applySecret}
	f.stored.Body.Map["note"] = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"text": {Kind: "string", String: applySecret}}}
	input := f.request(t, "r1", map[string]resourcev2.Value{
		"apiKey": {Kind: "string", String: applySecretNew},
		"note":   {Kind: "map", Map: map[string]resourcev2.Value{"text": {Kind: "string", String: applySecretNew}}},
	})
	preview, err := f.preview(t, input)
	require.NoError(t, err)
	require.Equal(t, []sdkaction.Change{
		{Path: "/apiKey", Op: sdkaction.ChangeReplace},
		{Path: "/note", Op: sdkaction.ChangeReplace},
		{Path: "/replicas", Op: sdkaction.ChangeReplace, Before: "1", After: "3"},
	}, preview.Changes)
	requireNoSecret(t, f, preview)
}

// A write-only value is as withheld inside a list item or a map's value as it is as a field of its own: in the preview,
// in the question, and in what an apply leaves behind.
func TestApplyWithholdsWriteOnlyValuesInsideListsAndMaps(t *testing.T) {
	f := newApplyFixture(t)
	f.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
		return inlineSchemaBinding(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"replicas":{"type":"integer"},` +
			`"accounts":{"type":"array","items":{"type":"object","properties":{"name":{"type":"string"},"code":{"type":"string","writeOnly":true}}}},` +
			`"byName":{"type":"object","additionalProperties":{"type":"object","properties":{"phrase":{"type":"string","writeOnly":true}}}}}}`), nil
	}
	body := func(code, name string) (resourcev2.Value, resourcev2.Value) {
		text := func(s string) resourcev2.Value { return resourcev2.Value{Kind: "string", String: s} }
		account := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"name": text(name), "code": text(code)}}
		entry := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"phrase": text(code)}}
		return resourcev2.Value{Kind: "list", List: []resourcev2.Value{account}}, resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"ops": entry}}
	}
	f.stored.Body.Map["accounts"], f.stored.Body.Map["byName"] = body(applySecret, "before")
	accounts, byName := body(applySecretNew, "after")
	input := f.request(t, "r1", map[string]resourcev2.Value{"accounts": accounts, "byName": byName})

	preview, err := f.preview(t, input)
	require.NoError(t, err)
	require.Contains(t, preview.Changes, sdkaction.Change{Path: "/byName/ops/phrase", Op: sdkaction.ChangeReplace})
	require.Contains(t, preview.Changes, sdkaction.Change{Path: "/accounts/0/code", Op: sdkaction.ChangeReplace})
	requireNoSecret(t, f, preview)
}

// A credential the host's name rules know is withheld with no schema to say so: both rules, the projections' and the logs', apply to every member.
func TestApplyWithholdsCredentialNamesWithNoSchema(t *testing.T) {
	f := newApplyFixture(t)
	for _, name := range []string{"apiKey", "accessKey"} {
		f.stored.Body.Map[name] = resourcev2.Value{Kind: "string", String: applySecret}
	}
	input := f.request(t, "r1", map[string]resourcev2.Value{
		"apiKey":    {Kind: "string", String: applySecretNew},
		"accessKey": {Kind: "string", String: applySecretNew},
	})
	preview, err := f.preview(t, input)
	require.NoError(t, err)
	require.Equal(t, []sdkaction.Change{
		{Path: "/accessKey", Op: sdkaction.ChangeReplace},
		{Path: "/apiKey", Op: sdkaction.ChangeReplace},
		{Path: "/replicas", Op: sdkaction.ChangeReplace, Before: "1", After: "3"},
	}, preview.Changes)
	requireNoSecret(t, f, preview)
}

// The stored object says what a value inside a list is: the name beside it, or the flag before it.
func TestApplyWithholdsOneValueInsideAListThatTheObjectNamesASecret(t *testing.T) {
	object := func(secret, region string) map[string]resourcev2.Value {
		text := func(value string) resourcev2.Value { return resourcev2.Value{Kind: "string", String: value} }
		pair := func(name, value string) resourcev2.Value {
			return resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"name": text(name), "value": text(value)}}
		}
		return map[string]resourcev2.Value{
			"env":  {Kind: "list", List: []resourcev2.Value{pair("DB_PASSWORD", secret), pair("REGION", region)}},
			"args": {Kind: "list", List: []resourcev2.Value{text("--password"), text(secret)}},
		}
	}
	f := newApplyFixture(t)
	maps.Copy(f.stored.Body.Map, object(applySecret, "north"))

	preview, err := f.preview(t, f.request(t, "r1", object(applySecretNew, "south")))

	require.NoError(t, err)
	require.Contains(t, preview.Changes, sdkaction.Change{Path: "/replicas", Op: sdkaction.ChangeReplace, Before: "1", After: "3"})
	requireNoSecret(t, f, preview)
}

// The schema's privacy is the catalog's scope: a pattern property marked write-only is withheld, and a document whose keywords the scope does not
// model shows no value at all, while its rows still say what changed.
func TestApplyReadsPrivacyFromTheCatalogScope(t *testing.T) {
	for name, tc := range map[string]struct {
		document string
		want     []sdkaction.Change
	}{
		"pattern property": {
			`{"type":"object","properties":{"replicas":{"type":"integer"}},"patternProperties":{"^pin$":{"type":"string","writeOnly":true}}}`,
			[]sdkaction.Change{{Path: "/pin", Op: sdkaction.ChangeReplace}, {Path: "/replicas", Op: sdkaction.ChangeReplace}},
		},
		"unmodelled keyword": {
			`{"type":"object","properties":{"replicas":{"type":"integer"},"pin":{"not":{"type":"integer"}}}}`,
			[]sdkaction.Change{{Path: "/pin", Op: sdkaction.ChangeReplace}, {Path: "/replicas", Op: sdkaction.ChangeReplace}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			f.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
				return inlineSchemaBinding(`{"$schema":"https://json-schema.org/draft/2020-12/schema",` + tc.document[1:]), nil
			}
			f.stored.Body.Map["pin"] = resourcev2.Value{Kind: "string", String: applySecret}
			preview, err := f.preview(t, f.request(t, "r1", map[string]resourcev2.Value{"pin": {Kind: "string", String: applySecretNew}}))
			require.NoError(t, err)
			require.Equal(t, tc.want, preview.Changes)
			requireNoSecret(t, f, preview)
		})
	}
}

// A change to what the question showed closes it: nothing is sent, and the person is told to review again.
func TestApplyWritesNothingWhereWhatThePersonSawNoLongerHolds(t *testing.T) {
	for name, move := range map[string]func(map[string]resourcev2.Value){
		"the field changed":            func(body map[string]resourcev2.Value) { body["replicas"] = resourcev2.Value{Kind: "int64", Int: "7"} },
		"the field holds the edit now": func(body map[string]resourcev2.Value) { body["replicas"] = resourcev2.Value{Kind: "int64", Int: "3"} },
		"the field is gone":            func(body map[string]resourcev2.Value) { delete(body, "replicas") },
	} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			f.onAsk = func() {
				f.restore("r2", move)
			}
			_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
			problem := requireAppError(t, err)
			require.Equal(t, "CONFLICT", problem.Code)
			require.Equal(t, "The object changed. Review again.", problem.Detail)
			require.True(t, problem.NotDispatched)
			require.Empty(t, f.mutations)
			require.Len(t, f.asked, 1)
			requireNoSecret(t, f, problem.Error(), problem)
		})
	}
}

// A change that leaves what the question showed as it was, as a cluster's status update does, does not lose the person's yes: the listed changes are put
// onto the object as it is now and written at its revision, so that the change made meanwhile stays.
func TestApplyWritesOntoTheNewestVersionWhereWhatThePersonSawStillHolds(t *testing.T) {
	f := newApplyFixture(t)
	f.onAsk = func() {
		f.restore("r2", func(body map[string]resourcev2.Value) { body["ready"] = num("2") })
	}
	_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
	require.NoError(t, err)
	require.Len(t, f.asked, 1)
	require.Len(t, f.mutations, 1)
	require.Equal(t, new("r2"), f.mutations[0].ExpectedRevision)
	require.Equal(t, resourcev2.Value{Kind: "int64", Int: "3"}, f.mutations[0].Input.Map["replicas"])
	require.Equal(t, resourcev2.Value{Kind: "int64", Int: "2"}, f.mutations[0].Input.Map["ready"])
	requireNoSecret(t, f)
}

// A cluster can write between the second read and the write itself. The plugin then writes nothing and answers a conflict: the whole comparison is made again
// on the newest version, a few times over.
func TestApplySettlesAgainWhenTheObjectMovesUnderTheWrite(t *testing.T) {
	for name, test := range map[string]struct {
		moves, writes int
		last          map[string]resourcev2.Value
		detail        string
	}{
		"once":                           {moves: 1, writes: 2, last: nil, detail: ""},
		"three times":                    {moves: 3, writes: 4, last: nil, detail: ""},
		"more often than it is retried":  {moves: 4, writes: 4, last: nil, detail: "The resource changed since it was read."},
		"then where the question looked": {moves: 1, writes: 1, last: map[string]resourcev2.Value{"replicas": num("7")}, detail: "The object changed. Review again."},
	} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			write := f.provider.MutateFunc
			moves, revision := test.moves, 1
			f.provider.MutateFunc = func(ctx context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
				if moves > 0 {
					moves--
					revision++
					f.restore(fmt.Sprintf("r%d", revision), func(body map[string]resourcev2.Value) {
						body["ready"] = num(strconv.Itoa(revision))
						maps.Copy(body, test.last)
					})
				}
				return write(ctx, request)
			}
			_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
			require.Len(t, f.asked, 1)
			require.Len(t, f.mutations, test.writes)
			if test.detail != "" {
				problem := requireAppError(t, err)
				require.Equal(t, "CONFLICT", problem.Code)
				require.Equal(t, test.detail, problem.Detail)
				// Where the comparison stopped it, the last write the plugin answered wrote nothing and no other was sent.
				require.Equal(t, test.last != nil, problem.NotDispatched)
				requireNoSecret(t, f, problem.Error(), problem)
				return
			}
			require.NoError(t, err)
			require.Equal(t, new(fmt.Sprintf("r%d", revision)), f.mutations[test.writes-1].ExpectedRevision)
			require.Equal(t, num(strconv.Itoa(revision)), f.mutations[test.writes-1].Input.Map["ready"])
		})
	}
}

// A conflict of an object that stands at the revision that was sent is not one of the version, and is answered as it is.
func TestApplyDoesNotSendAgainAConflictOfAnObjectThatDidNotMove(t *testing.T) {
	f := newApplyFixture(t)
	f.provider.MutateFunc = func(_ context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
		f.mutations = append(f.mutations, request)
		return resourcev2.Record{}, resourcev2.NewError("CONFLICT", "another owner")
	}
	_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
	require.Equal(t, "CONFLICT", requireAppError(t, err).Code)
	require.Len(t, f.mutations, 1)
}

// A conflict or a denial that the plugin marks as of an unknown outcome says nothing of the write: it is not sent again, and it is not told as refused.
func TestApplyBelievesAnUnknownOutcomeOverItsClass(t *testing.T) {
	for _, code := range []string{"CONFLICT", "FORBIDDEN"} {
		f := newApplyFixture(t)
		f.provider.MutateFunc = func(_ context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
			f.mutations = append(f.mutations, request)
			// The object moved under the write, which would settle a conflict again.
			f.restore("r2", func(body map[string]resourcev2.Value) { body["ready"] = num("2") })
			return resourcev2.Record{}, actions.MarkOutcomeUnknown(resourcev2.NewError(code, "another owner"))
		}
		_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
		problem := requireAppError(t, err)
		require.Len(t, f.mutations, 1, code)
		require.False(t, problem.NotDispatched, code)
		require.Equal(t, "PROVIDER_ERROR", problem.Code, "neither that another wrote first, nor that it was refused: "+code)
		require.True(t, actions.OutcomeUnknown(err), code)
	}
}

// A connection that died while the person was asked does not hold the yes: the second read has the bound of a dry run.
func TestApplyDoesNotWaitForEverForTheSecondRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newApplyFixture(t)
		read := f.provider.GetFunc
		f.provider.GetFunc = func(ctx context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
			if f.gets > 0 {
				<-ctx.Done()
				return resourcev2.Record{}, ctx.Err()
			}
			return read(ctx, request)
		}
		_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
		problem := requireAppError(t, err)
		require.True(t, problem.NotDispatched)
		require.Equal(t, "The resource could not be read, so nothing was saved.", problem.Detail)
		require.Empty(t, f.mutations)
	})
}

// based is a request as a window sends it: beside the edit, the object as it was read, so that the host can tell the edit from what changed since.
func (f *applyFixture) based(t *testing.T, revision string, body map[string]resourcev2.Value) actions.ApplyRequest {
	t.Helper()
	input := f.request(t, revision, body)
	input.Input.Map["base"] = obj(maps.Clone(f.stored.Body.Map))
	return input
}

// A cluster writes status at any moment, also between a person's click and the host's read. The question is then about the object as it is now.
func TestApplyAsksOfTheObjectAsItIsNowWhereTheEditStillHolds(t *testing.T) {
	f := newApplyFixture(t)
	input := f.based(t, "r1", nil)
	f.restore("r2", func(body map[string]resourcev2.Value) { body["ready"] = num("2") })

	preview, err := f.preview(t, input)
	require.NoError(t, err)
	require.Len(t, preview.Changes, 1)
	require.Equal(t, "/replicas", preview.Changes[0].Path)

	_, err = f.ctrl.RunApply(applyWindow(t), "p1", input)
	require.NoError(t, err)
	require.Len(t, f.asked, 1)
	require.Equal(t, []access.Change{{Path: "/replicas", Op: "replace", Before: "1", After: "3"}}, f.asked[0].Context.Changes)
	require.Len(t, f.mutations, 1)
	require.Equal(t, new("r2"), f.mutations[0].ExpectedRevision)
	require.Equal(t, num("3"), f.mutations[0].Input.Map["replicas"])
	require.Equal(t, num("2"), f.mutations[0].Input.Map["ready"])
	requireNoSecret(t, f, preview)
}

// Where what the person edited has changed, or nothing says what they read, there is no question to ask.
func TestApplyAsksNothingWhereTheEditNoLongerHolds(t *testing.T) {
	for name, input := range map[string]func(t *testing.T, f *applyFixture) actions.ApplyRequest{
		"the edited field changed": func(t *testing.T, f *applyFixture) actions.ApplyRequest {
			input := f.based(t, "r1", nil)
			f.restore("r2", func(body map[string]resourcev2.Value) { body["replicas"] = num("7") })
			return input
		},
		"nothing says what was read": func(t *testing.T, f *applyFixture) actions.ApplyRequest {
			input := f.request(t, "r1", nil)
			f.restore("r2", func(body map[string]resourcev2.Value) { body["ready"] = num("2") })
			return input
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			_, err := f.ctrl.RunApply(applyWindow(t), "p1", input(t, f))
			problem := requireAppError(t, err)
			require.Equal(t, "CONFLICT", problem.Code)
			require.Equal(t, "The object changed. Review again.", problem.Detail)
			require.True(t, problem.NotDispatched)
			require.Empty(t, f.asked)
			require.Empty(t, f.mutations)
		})
	}
}

// What a window says was read is only what its edit is told from: the question lists the object as the host reads it against what is written.
func TestAFalseBaseHidesNothingThatIsWritten(t *testing.T) {
	// It says the edited place was read as the edit has it, so that place is nobody's edit: it keeps the stored value, and is not listed.
	f := newApplyFixture(t)
	input := f.based(t, "r1", map[string]resourcev2.Value{"extra": str("new")})
	input.Input.Map["base"].Map["replicas"] = num("3")
	f.restore("r2", func(map[string]resourcev2.Value) {})
	_, err := f.ctrl.RunApply(applyWindow(t), "p1", input)
	require.NoError(t, err)
	require.Equal(t, []access.Change{{Path: "/extra", Op: "add", After: `"new"`}}, f.asked[0].Context.Changes)
	require.Equal(t, num("1"), f.mutations[0].Input.Map["replicas"])

	// It says the place held what nothing holds: the edit no longer holds, and nobody is asked.
	f = newApplyFixture(t)
	input = f.based(t, "r1", nil)
	input.Input.Map["base"].Map["replicas"] = num("7")
	f.restore("r2", func(map[string]resourcev2.Value) {})
	_, err = f.ctrl.RunApply(applyWindow(t), "p1", input)
	require.Equal(t, "The object changed. Review again.", requireAppError(t, err).Detail)
	require.Empty(t, f.asked)
	require.Empty(t, f.mutations)
}

// The object can move under the dry run too, several times a second: the question opens on the version the server answered about.
func TestApplyAsksTheServerAgainWhenTheObjectMovesUnderTheDryRun(t *testing.T) {
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{dryRun: true})
	input := f.based(t, "r1", nil)
	moves := 2
	provider.stores = func(sent resourcev2.MutationRequest) (resourcev2.Value, error) {
		if moves == 0 {
			return sent.Input, nil
		}
		moves--
		f.restore(fmt.Sprintf("r%d", 3-moves), func(body map[string]resourcev2.Value) { body["ready"] = num(strconv.Itoa(3 - moves)) })
		return resourcev2.Value{}, resourcev2.NewError("CONFLICT", "stale")
	}
	_, err := f.ctrl.RunApply(applyWindow(t), "p1", input)
	require.NoError(t, err)
	require.Len(t, f.asked, 1)
	require.Len(t, f.mutations, 1)
	require.Equal(t, new("r3"), f.mutations[0].ExpectedRevision)
	require.Equal(t, num("3"), f.mutations[0].Input.Map["ready"])
}

// A review is the same dry run, asked before the question: an object that moves under it is reviewed as it then is.
func TestApplyReviewsAgainWhenTheObjectMovesUnderTheDryRun(t *testing.T) {
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{dryRun: true})
	input := f.based(t, "r1", nil)
	moves := 2
	provider.stores = func(sent resourcev2.MutationRequest) (resourcev2.Value, error) {
		if moves == 0 {
			return sent.Input, nil
		}
		moves--
		f.restore(fmt.Sprintf("r%d", 3-moves), func(body map[string]resourcev2.Value) { body["ready"] = num(strconv.Itoa(3 - moves)) })
		return resourcev2.Value{}, resourcev2.NewError("CONFLICT", "stale")
	}
	preview, err := f.preview(t, input)
	require.NoError(t, err)
	require.Len(t, preview.Changes, 1)
	require.Equal(t, "/replicas", preview.Changes[0].Path)
	require.Len(t, provider.dryRuns, 3)
	require.Equal(t, new("r3"), provider.dryRuns[2].ExpectedRevision)
	require.Equal(t, num("3"), provider.dryRuns[2].Input.Map["ready"])
}

// A read that fails sends nothing, and says so in a class that no caller reads as a write that may have been made.
func TestApplySaysNothingWasSavedWhereTheObjectCannotBeRead(t *testing.T) {
	for name, after := range map[string]int{"before the question": 0, "after the yes": 1} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			read := f.provider.GetFunc
			f.provider.GetFunc = func(ctx context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
				if f.gets >= after {
					return resourcev2.Record{}, resourcev2.NewError("TIMEOUT", "dial tcp: i/o timeout")
				}
				return read(ctx, request)
			}
			_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
			problem := requireAppError(t, err)
			require.Equal(t, "INVALID_REQUEST", problem.Code)
			require.Equal(t, "The resource could not be read, so nothing was saved.", problem.Detail)
			require.True(t, problem.NotDispatched)
			require.Len(t, f.asked, after)
			require.Empty(t, f.mutations)
		})
	}
}

// What fails after the object was read is not said to be a read.
func TestApplySaysOnlyThatNothingWasSavedWhereTheSecondDryRunFails(t *testing.T) {
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{dryRun: true})
	asked := false
	provider.stores = func(sent resourcev2.MutationRequest) (resourcev2.Value, error) {
		if asked {
			return resourcev2.Value{}, resourcev2.NewError("TIMEOUT", "the server is slow")
		}
		return sent.Input, nil
	}
	f.onAsk = func() {
		asked = true
		f.restore("r2", func(body map[string]resourcev2.Value) { body["ready"] = num("2") })
	}
	_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
	problem := requireAppError(t, err)
	require.Equal(t, "INVALID_REQUEST", problem.Code)
	require.Equal(t, "Nothing was saved.", problem.Detail)
	require.True(t, problem.NotDispatched)
	require.Empty(t, f.mutations)
}

// The plugin's server is asked again about the newest version, and the yes holds only where it would store what the question showed.
func TestApplyAsksTheServerAgainForTheNewestVersion(t *testing.T) {
	for name, defaulted := range map[string]bool{"it stores the same": false, "it stores something else now": true} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			provider := f.withModes(t, applyModes{patch: true, dryRun: true})
			moved := false
			provider.stores = func(resourcev2.MutationRequest) (resourcev2.Value, error) {
				body := obj(maps.Clone(f.stored.Body.Map))
				body.Map["replicas"] = num("3")
				if moved && defaulted {
					body.Map["paused"] = resourcev2.Value{Kind: "bool", Bool: true}
				}
				return body, nil
			}
			f.onAsk = func() {
				moved = true
				f.restore("r2", func(body map[string]resourcev2.Value) { body["ready"] = num("2") })
			}
			_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
			require.Len(t, provider.dryRuns, 2)
			require.Equal(t, new("r2"), provider.dryRuns[1].ExpectedRevision)
			if defaulted {
				require.Equal(t, "The object changed. Review again.", requireAppError(t, err).Detail)
				require.Empty(t, provider.patches)
				return
			}
			require.NoError(t, err)
			require.Len(t, provider.patches, 1)
			require.Equal(t, new("r2"), provider.patches[0].ExpectedRevision)
			require.Equal(t, []resourcev2.FieldChange{{Path: resourcev2.FieldPath{"replicas"}, Value: new(num("3")), Expected: new(num("1"))}}, provider.patches[0].Patch)
		})
	}
}

// A stale revision is refused before the person is asked, and nothing is written.
func TestApplyRefusesAStaleRevisionAndWritesNothing(t *testing.T) {
	f := newApplyFixture(t)
	f.stored.SourceRevision = new("r2")
	_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
	problem := requireAppError(t, err)
	require.Equal(t, "CONFLICT", problem.Code)
	require.True(t, problem.NotDispatched)
	require.Empty(t, f.mutations)
	require.Empty(t, f.asked)
	requireNoSecret(t, f, problem.Error())
}

// The base of an apply is the whole stored record of the object the person saw. A projection of it, one with no revision to fence the write, and an
// object re-created under the same name are refused before anyone is asked.
func TestApplyRefusesABaseItCannotFence(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*resourcev2.Record)
		code   string
	}{
		"projected": {func(record *resourcev2.Record) {
			record.Coverage = resourcev2.Coverage{Kind: "partial", Paths: []string{}, Reason: "projection"}
		}, "UNSUPPORTED"},
		"no revision": {func(record *resourcev2.Record) { record.SourceRevision = nil }, "UNSUPPORTED"},
		"re-created":  {func(record *resourcev2.Record) { record.Reference.Incarnation = new("uid-2") }, "RESET_REQUIRED"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			tc.change(&f.stored)
			_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
			problem := requireAppError(t, err)
			require.Equal(t, tc.code, problem.Code)
			require.True(t, problem.NotDispatched)
			require.Empty(t, f.mutations)
			require.Empty(t, f.asked)
		})
	}
}

// A provider's refusal of the write reaches the window and the logs as the host's own sentence for its class, never as the provider's.
func TestApplyAnswersAProviderRefusalInTheHostsWords(t *testing.T) {
	f := newApplyFixture(t)
	f.provider.MutateFunc = func(_ context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
		f.mutations = append(f.mutations, request)
		return resourcev2.Record{}, resourcev2.NewError("INVALID_REQUEST", "field token="+applySecret+" is invalid")
	}
	record, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
	problem := requireAppError(t, err)
	require.Equal(t, "INVALID_REQUEST", problem.Code)
	require.Len(t, f.mutations, 1)
	requireNoSecret(t, f, problem.Error(), problem, record)
}

// After the write was sent, an answer that does not say how it ended is not told as refused: a rate limit with no proof, and a reply the host cannot read.
func TestApplyDoesNotTellAnUnsettledWriteAsRefused(t *testing.T) {
	const untold = "It is not known whether the change was made. "
	limited := resourcev2.NewError("RESOURCE_LIMIT", "too many requests")
	for name, c := range map[string]struct {
		answer       error
		code, detail string
	}{
		"a rate limit":                {limited, "RESOURCE_LIMIT", untold + "A limit was reached."},
		"a catalog that moved":        {resourcev2.NewError("RESET_REQUIRED", "moved"), "RESET_REQUIRED", untold + "The resource or its connection changed since it was read."},
		"an outage":                   {resourcev2.NewError("UNAVAILABLE", "gone"), "UNAVAILABLE", untold + "The source is unavailable."},
		"a proven rate limit":         {resourcev2.WriteRefused(limited), "RESOURCE_LIMIT", "A limit was reached."},
		"a reply that cannot be read": {nil, "PROVIDER_ERROR", untold + "The provider could not complete the operation."},
	} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			f.provider.MutateFunc = func(_ context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
				f.mutations = append(f.mutations, request)
				var none resourcev2.Record
				return none, c.answer
			}
			_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
			require.Len(t, f.mutations, 1)
			problem := requireAppError(t, err)
			require.Equal(t, c.code, problem.Code)
			require.Equal(t, c.detail, problem.Detail)
		})
	}
}

// A connection retired while the host reads the catalog for the last time, after the person said yes, stops the write.
func TestApplyStopsWhenTheConnectionRetiresDuringTheFinalCatalogRead(t *testing.T) {
	f := newApplyFixture(t)
	approved, retired := false, false
	f.onAsk = func() { approved = true }
	catalog := f.provider.currentCatalog()
	f.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		if approved && !retired {
			retired = true
			require.NoError(t, f.ctrl.invalidateProfileRoutes("p1", []string{"conn-1"}))
		}
		return catalog(ctx, request)
	})
	_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
	require.True(t, retired)
	problem := requireAppError(t, err)
	require.True(t, problem.NotDispatched)
	require.Empty(t, f.mutations)
}

func TestDeclinedApplyWritesNothingAndRecordsTheDecline(t *testing.T) {
	f := newApplyFixture(t)
	f.approve = false
	record, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
	problem := requireAppError(t, err)
	require.Equal(t, "DECLINED", problem.Code)
	require.True(t, problem.NotDispatched)
	require.Len(t, f.asked, 1)
	require.Empty(t, f.mutations)
	require.NotEmpty(t, record.ID)
	records := f.activity.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, string(sdkaction.OutcomeDenied), records[0].Task.State)
}

// An edit says which representation it was made in. The stored object read in another one, at the same revision, is refused before anything is compared,
// asked or written: the edit would mean something else there.
func TestApplyRefusesAnObjectReadInAnotherRepresentation(t *testing.T) {
	f := newApplyFixture(t)
	pinned := func(revision string) actions.ApplyRequest {
		input := f.request(t, "r1", nil)
		input.Input.Map["representation"] = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
			"id":       {Kind: "string", String: f.stored.Representation.ID},
			"revision": {Kind: "string", String: revision},
		}}
		return input
	}
	other := pinned(f.stored.Representation.Revision + "-before")

	_, err := f.preview(t, other)
	require.Equal(t, "CONFLICT", requireAppError(t, err).Code)
	_, err = f.ctrl.RunApply(applyWindow(t), "p1", other)
	problem := requireAppError(t, err)
	require.Equal(t, "CONFLICT", problem.Code)
	require.Equal(t, "The resource is now read in another form than the one this edit was made in.", problem.Detail)
	require.True(t, problem.NotDispatched)
	require.Empty(t, f.asked)
	require.Empty(t, f.mutations)

	_, err = f.ctrl.RunApply(applyWindow(t), "p1", pinned(f.stored.Representation.Revision))
	require.NoError(t, err)
	require.Len(t, f.mutations, 1)
}

// The preview of an apply to a plugin with no dry run is the host's own diff, marked unchecked. It asks no one, records nothing and writes nothing.
func TestApplyPreviewIsTheLocalDiffAndWritesNothing(t *testing.T) {
	f := newApplyFixture(t)
	input := f.request(t, "r1", nil)
	preview, err := f.preview(t, input)
	require.NoError(t, err)
	require.Equal(t, []sdkaction.Change{{Path: "/replicas", Op: sdkaction.ChangeReplace, Before: "1", After: "3"}}, preview.Changes)
	require.Equal(t, []string{actions.ApplyNoPreviewWarning, actions.ApplyUncheckedWarning}, preview.Warnings)
	require.Empty(t, preview.Blockers)
	require.Empty(t, f.mutations)
	require.Empty(t, f.asked)
	require.Empty(t, f.activity.Snapshot().Records)

	f.stored.SourceRevision = new("r2")
	_, err = f.preview(t, input)
	require.Equal(t, "CONFLICT", requireAppError(t, err).Code)
}
