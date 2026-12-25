package plugin

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/credentialstore"
)

// serviceSentinel is what a test enters as material and then looks for everywhere.
const serviceSentinel = "service-sentinel-7d41c9e0b3"

// materialOf is the material of the fields, as the frontend sends it: decoded from the JSON of an object of text values.
func materialOf(t *testing.T, fields map[string]string) CredentialMaterial {
	t.Helper()
	data, err := json.Marshal(fields)
	require.NoError(t, err)
	var material CredentialMaterial
	require.NoError(t, json.Unmarshal(data, &material))
	return material
}

// reasonsDeclared is the value of every constant of the named type in the package's own sources (not its tests).
func reasonsDeclared(t *testing.T, typeName string) []string {
	t.Helper()
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	var values []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		require.NoError(t, parseErr)
		values = append(values, constantsOfType(t, file, typeName)...)
	}
	return values
}

// constantsOfType is the string value of every constant of the type that the file declares.
func constantsOfType(t *testing.T, file *ast.File, typeName string) []string {
	t.Helper()
	var values []string
	for _, decl := range file.Decls {
		gen, isGen := decl.(*ast.GenDecl)
		if !isGen || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			if literal, found := constantOfType(spec, typeName); found {
				unquoted, err := strconv.Unquote(literal)
				require.NoError(t, err)
				values = append(values, unquoted)
			}
		}
	}
	return values
}

// constantOfType is the literal of the constant that the spec declares, when it is a constant of the type with a string literal.
func constantOfType(spec ast.Spec, typeName string) (string, bool) {
	value, isValue := spec.(*ast.ValueSpec)
	if !isValue || value.Type == nil || len(value.Values) != 1 {
		return "", false
	}
	if ident, isIdent := value.Type.(*ast.Ident); !isIdent || ident.Name != typeName {
		return "", false
	}
	literal, isLiteral := value.Values[0].(*ast.BasicLit)
	if !isLiteral || literal.Kind != token.STRING {
		return "", false
	}
	return literal.Value, true
}

// A reason that the credential API gains is a refusal that a user can meet, and one that has no words is one that is told as a failure
// that says nothing. The table of words and the reasons of the API are the same set.
func TestEveryReasonOfTheCredentialAPIHasWords(t *testing.T) {
	var stored, binding []string
	for reason := range storedReasonWords() {
		stored = append(stored, string(reason))
	}
	for reason := range bindingReasonWords() {
		binding = append(binding, string(reason))
	}
	require.NotEmpty(t, reasonsDeclared(t, "StoredReason"), "the scan finds the reasons")
	require.ElementsMatch(t, reasonsDeclared(t, "StoredReason"), stored, "every StoredReason has a row, and every row a StoredReason")
	require.NotEmpty(t, reasonsDeclared(t, "BindingReason"), "the scan finds the reasons")
	require.ElementsMatch(t, reasonsDeclared(t, "BindingReason"), binding, "every BindingReason has a row, and every row a BindingReason")
}

func asAppError(t *testing.T, err error) *apperror.AppError {
	t.Helper()
	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	return app
}

// Every refusal of the API is told as an apperror with its own stable code, a title, and a sentence that ends the way a sentence does
// and holds no placeholder, whichever of the errors of the API carries the reason, and however it was wrapped on the way. No sentence
// tells a person to do what nothing does: the host has no restore of the credential store and nothing for the data folder, so none
// tells a person to restore, back up or fix the store, or to touch the folder. Where it has a way out the sentence says it, and exactly
// the states that a reset ends tell a person to reset the store (TestExactlyTheStatesThatOnlyAResetEndsTellAPersonToResetTheStore).
// A plugin that is not running with credential support may be one that is stopped and one whose version declares none, and starting
// it helps only the first: no sentence tells a person to start it.
func TestEveryReasonIsToldWithItsOwnCodeAndASentence(t *testing.T) {
	// Only the sentences of the states that a reset ends may name it: no other refusal tells a person to reset the store.
	mayNameTheReset := map[string]bool{
		"CREDENTIAL_KEY_MISSING": true, "CREDENTIAL_KEYCHAIN_MISMATCH": true, "CREDENTIAL_STORE_DAMAGED": true,
		"CREDENTIAL_STORE_UNSUPPORTED_VERSION": true, "CREDENTIAL_ERASURE_OWED": true, "CREDENTIAL_ERASURE_LIST_UNREADABLE": true,
		"CREDENTIAL_STORE_LEGACY_RECORDS": true,
	}
	codes := map[string]string{}
	remember := func(code, reason string) {
		t.Helper()
		if other, dup := codes[code]; dup {
			t.Fatalf("code %s is the code of %s and of %s", code, other, reason)
		}
		codes[code] = reason
	}
	check := func(err error, want credentialText, field string) {
		t.Helper()
		app := asAppError(t, frontendError(fmt.Errorf("while serving the call: %w", err)))
		require.Equal(t, want.code, app.Code)
		require.Equal(t, want.kind, app.Type)
		require.Equal(t, want.status, app.Status)
		require.Equal(t, want.title, app.Title)
		require.Equal(t, want.sentence(field), app.Detail)
		require.NotEmpty(t, app.Title)
		require.True(t, strings.HasSuffix(app.Detail, "."), "the detail of %s is a sentence: %q", want.code, app.Detail)
		require.NotContains(t, app.Detail, "%", "no placeholder is left in %s", want.code)
		require.Equal(t, field, app.Instance, "the instance of %s is the field that it names", want.code)
		for _, word := range []string{"reset", "restore", "data folder", "fix the", "back up", "backup", "start the plugin"} {
			if word == "reset" && mayNameTheReset[want.code] {
				continue
			}
			require.NotContains(t, strings.ToLower(app.Detail), word, "the sentence of %s tells a person to do what does not always help", want.code)
		}
		require.ErrorIs(t, app, err, "the failure is still there for a caller of the host")
	}
	for reason, want := range storedReasonWords() {
		remember(want.code, string(reason))
		check(&CredentialsUnavailableError{Reason: reason}, want, "")
		check(&CredentialInvalidError{Reason: reason, Field: ""}, want, "")
		if want.named != "" {
			check(&CredentialInvalidError{Reason: reason, Field: "token"}, want, "token")
			require.Contains(t, want.sentence("token"), `"token"`)
		}
	}
	for reason, want := range bindingReasonWords() {
		remember(want.code, string(reason))
		check(&CredentialBindingError{Reason: reason}, want, "")
	}
	for sentinel, code := range map[error]string{
		ErrCredentialNotFound:       "CREDENTIAL_NOT_FOUND",
		ErrCredentialPluginNotBound: "CREDENTIAL_PLUGIN_NOT_BOUND",
		ErrCredentialLimit:          "CREDENTIAL_STORE_FULL",
		ErrRemovalListUnusable:      apperror.CodeCredentialRemovalListUnusable,
		context.DeadlineExceeded:    "CREDENTIAL_TIMEOUT",
	} {
		remember(code, sentinel.Error())
		check(sentinel, otherWords(code), "")
	}
	for sentinel, code := range map[error]string{
		ErrCredentialGrantDenied:          "CREDENTIAL_GRANT_DENIED",
		ErrCredentialGrantNoWindow:        "CREDENTIAL_GRANT_NO_WINDOW",
		ErrCredentialGrantUnanswered:      "CREDENTIAL_GRANT_UNANSWERED",
		ErrCredentialGrantBusy:            "CREDENTIAL_GRANT_BUSY",
		ErrCredentialGrantRefusedRecently: "CREDENTIAL_GRANT_REFUSED_RECENTLY",
		ErrCredentialGrantTargetUnknown:   "CREDENTIAL_GRANT_TARGET_UNKNOWN",
		ErrCredentialGrantTargetUnread:    "CREDENTIAL_GRANT_TARGET_UNREAD",
		ErrCredentialGrantTargetChanged:   "CREDENTIAL_GRANT_TARGET_CHANGED",
	} {
		remember(code, sentinel.Error())
		check(sentinel, otherWords(code), "")
	}
	remember("CREDENTIAL_BINDING_APPLY_INVALID", "the choice of when a binding applies")
	require.Equal(t, "CREDENTIAL_OPERATION_FAILED", otherWords("").code)
}

// A failure that no table row knows, and the context of a caller that gave up, say nothing of what went wrong: not the text of the
// failure, and not a path in it.
func TestAFailureThatHasNoWordsIsToldInFixedWords(t *testing.T) {
	cause := errors.New("open /Users/someone/Library/omniview/credentials.store: " + serviceSentinel)
	app := asAppError(t, frontendError(cause))
	require.Equal(t, "CREDENTIAL_OPERATION_FAILED", app.Code)
	require.Equal(t, apperror.TypeInternal, app.Type)
	encoded := app.Error()
	require.NotContains(t, encoded, serviceSentinel)
	require.NotContains(t, encoded, "/Users/")
	require.ErrorIs(t, app, cause)

	cancelled := asAppError(t, frontendError(context.Canceled))
	require.Equal(t, apperror.Cancelled().Type, cancelled.Type)
	require.NoError(t, frontendError(nil))
}

// scriptedManager is a manager that answers a change of a binding with what a test says, and has no credential records.
type scriptedManager struct {
	Manager
	outcome BindingOutcome
	err     error
	called  int
}

func (m *scriptedManager) StoredCredentials() *StoredCredentials { return nil }

func (m *scriptedManager) IssuedCredentials() *IssuedCredentials { return nil }

func (m *scriptedManager) CredentialBindings(context.Context, string, string) ([]CredentialBinding, error) {
	return nil, nil
}

func (m *scriptedManager) CheckCredentialBinding(context.Context, string, string, credentialhost.CredentialID) error {
	return nil
}

func (m *scriptedManager) SetCredentialBinding(
	context.Context, string, string, string, credentialhost.CredentialID, BindingApply,
) (BindingOutcome, error) {
	m.called++
	return m.outcome, m.err
}

func (m *scriptedManager) ClearCredentialBinding(context.Context, string, string, string, BindingApply) (BindingOutcome, error) {
	m.called++
	return m.outcome, m.err
}

// What a change of a binding comes to is told as one of four results, with the failure of the restart when there is one, and the
// windows are told of every change that was made and of none that was not.
func TestWhatAChangeOfABindingComesToIsToldToTheUserAndTheWindows(t *testing.T) {
	restartCause := errors.New("start failed: " + serviceSentinel)
	restart := apperror.WrapWithDetail(restartCause, apperror.TypeInternal, 500, "Start failed", "The connection did not start.")
	for _, row := range []struct {
		name    string
		outcome BindingOutcome
		err     error
		result  CredentialBindingResult
		kind    string
		code    string
		told    bool
	}{
		{"nothing changed", BindingOutcome{Applied: BindingUnchanged}, nil, CredentialBindingResult{Result: BindingResultUnchanged}, "", "", false},
		{"saved for the next start", BindingOutcome{Applied: BindingSavedForNextStart}, nil, CredentialBindingResult{Result: BindingResultNextStart}, "", "", true},
		{
			"the connection stopped meanwhile", BindingOutcome{Applied: BindingSavedForNextStart, StoppedMeanwhile: true}, nil,
			CredentialBindingResult{Result: BindingResultNextStart, StoppedMeanwhile: true}, "", "", true,
		},
		{"restarted", BindingOutcome{Applied: BindingRestarted}, nil, CredentialBindingResult{Result: BindingResultRestarted}, "", "", true},
		{
			"saved, and the store owes its last steps", BindingOutcome{Applied: BindingSavedForNextStart}, ErrCredentialCommitIncomplete,
			CredentialBindingResult{Result: BindingResultNextStart}, "", "", true,
		},
		{
			"refused", BindingOutcome{}, &CredentialBindingError{Reason: BindingReasonSlot}, CredentialBindingResult{},
			apperror.TypeValidation, "CREDENTIAL_BINDING_SLOT_UNKNOWN", false,
		},
		{
			"refused, the plugin is not running with credential support", BindingOutcome{}, ErrCredentialPluginNotBound,
			CredentialBindingResult{}, apperror.TypePluginNotLoaded, "CREDENTIAL_PLUGIN_NOT_BOUND", false,
		},
		{
			"saved, and the caller gave up", BindingOutcome{Applied: BindingSavedForNextStart}, context.Canceled,
			CredentialBindingResult{Result: BindingResultNextStart}, apperror.TypeCancelled, "", true,
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			for _, cleared := range []bool{false, true} {
				manager := &scriptedManager{outcome: row.outcome, err: row.err}
				events := &testRecordingEmitter{}
				service := NewCredentialService(manager, events, nil, nil)
				service.grants = allGrants{}
				var result CredentialBindingResult
				var err error
				change := BindingChangeSet
				if cleared {
					change = BindingChangeCleared
					result, err = service.ClearCredentialBinding(t.Context(), "plugin", "conn", "api", BindingApplyModeNow)
				} else {
					result, err = service.SetCredentialBinding(t.Context(), "plugin", "conn", "api", "cred", BindingApplyModeNow)
				}
				require.Equal(t, 1, manager.called)
				if row.kind == "" {
					require.NoError(t, err)
				} else {
					failure := asAppError(t, err)
					require.Equal(t, row.kind, failure.Type)
					require.Equal(t, row.code, failure.Code)
				}
				require.Equal(t, row.result, result)
				seen := events.getEvents()
				if !row.told {
					require.Empty(t, seen)
					continue
				}
				require.Len(t, seen, 1)
				require.Equal(t, EventCredentialBindingChanged, seen[0].event)
				require.Equal(t, []any{CredentialBindingChangedPayload{PluginID: "plugin", ConnectionID: "conn", Slot: "api", Change: change}}, seen[0].data)
			}
		})
	}

	manager := &scriptedManager{outcome: BindingOutcome{Applied: BindingRestarted, Restart: restart}}
	service := NewCredentialService(manager, &testRecordingEmitter{}, nil, nil)
	service.grants = allGrants{}
	result, err := service.SetCredentialBinding(t.Context(), "plugin", "conn", "api", "cred", BindingApplyModeNow)
	require.NoError(t, err)
	require.Equal(t, BindingResultRestarted, result.Result)
	require.NotNil(t, result.Restart)
	require.Equal(t, "Start failed", result.Restart.Title)
	require.NoError(t, result.Restart.Err, "what is behind the failure of the restart does not go with it")
	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), serviceSentinel)
}

// A choice of when a binding applies that is not one of the two is refused before the manager is asked.
func TestAChoiceOfWhenABindingAppliesThatIsNotOneOfTheTwoIsRefused(t *testing.T) {
	manager := &scriptedManager{}
	service := NewCredentialService(manager, &testRecordingEmitter{}, &answeringApprover{answer: nil}, nil)
	for _, apply := range []BindingApplyMode{"", "later", "NOW"} {
		_, err := service.SetCredentialBinding(t.Context(), "plugin", "conn", "api", "cred", apply)
		require.Equal(t, "CREDENTIAL_BINDING_APPLY_INVALID", asAppError(t, err).Code)
		_, err = service.ClearCredentialBinding(t.Context(), "plugin", "conn", "api", apply)
		require.Equal(t, "CREDENTIAL_BINDING_APPLY_INVALID", asAppError(t, err).Code)
	}
	require.Zero(t, manager.called)
}

// The types that hold what a user entered print none of it, whatever prints them: every verb, JSON, and the structured logger, by value
// and by pointer, nested in the request and alone.
func TestTheTypesThatHoldMaterialPrintNoneOfIt(t *testing.T) {
	request := CreateCredentialRequest{Type: "plugin.token/v1", Label: "work", Material: materialOf(t, map[string]string{"token": serviceSentinel})}
	holders := map[string]any{
		"the request": request, "a pointer to the request": &request,
		"the material": request.Material, "a pointer to the material": &request.Material,
		"the request in a slice": []CreateCredentialRequest{request}, "the material in a map": map[string]CredentialMaterial{"m": request.Material},
	}
	hexed := hex.EncodeToString([]byte(serviceSentinel))
	for name, holder := range holders {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%T %v"} {
			rendered := fmt.Sprintf(verb, holder)
			require.NotContains(t, rendered, serviceSentinel, "%s under %s", name, verb)
			require.NotContains(t, strings.ToLower(rendered), hexed, "%s under %s", name, verb)
		}
		encoded, err := json.Marshal(holder)
		require.NoError(t, err)
		require.NotContains(t, string(encoded), serviceSentinel, "%s as JSON", name)
		var text, structured bytes.Buffer
		slog.New(slog.NewTextHandler(&text, nil)).Info("entered", "holder", holder)
		slog.New(slog.NewJSONHandler(&structured, nil)).Info("entered", slog.Any("holder", holder))
		require.NotContains(t, text.String(), serviceSentinel, "%s in the text logger", name)
		require.NotContains(t, structured.String(), serviceSentinel, "%s in the JSON logger", name)
	}

	var wrong CredentialMaterial
	err := json.Unmarshal([]byte(`{"token": `+serviceSentinel+`}`), &wrong)
	require.Error(t, err)
	require.NotContains(t, err.Error(), serviceSentinel, "material that is not an object of text says nothing of what it held")
	err = json.Unmarshal([]byte(`{"token": 7}`), &wrong)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "7")
}

// The windows are told of a status in the order in which the store was looked at: a read that was made earlier than one that was
// already told, and that gets to be told later, says nothing new. It is told to nobody, and it does not replace what was told.
func TestAStatusThatWasReadBeforeOneThatWasToldIsNeverToldAfterIt(t *testing.T) {
	events := &testRecordingEmitter{}
	service := NewCredentialService(&scriptedManager{}, events, &answeringApprover{answer: nil}, nil)
	usable := CredentialStoreStatus{Usable: true, Reason: "", Recovery: StoreRecoveryNone}
	locked := CredentialStoreStatus{Usable: false, Reason: StoredReasonCustodyLocked, Recovery: StoreRecoveryRetry}

	service.publishStatus(usable, 1) // The first read is not a change.
	service.publishStatus(locked, 3) // The store was looked at again, and the keychain was locked: that is told.
	service.publishStatus(usable, 2) // A read made between the two, which gets here last: it is older than what was told.
	service.publishStatus(locked, 4) // The same as what was told.

	require.Len(t, events.getEvents(), 1)
	require.Equal(t, EventCredentialStoreStatusChanged, events.getEvents()[0].event)
	require.Equal(t, []any{locked}, events.getEvents()[0].data)
	service.publishStatus(usable, 5)
	require.Equal(t, []any{usable}, events.getEvents()[1].data, "a later read is told as any change is")
}

// stateStore is a store that answers the state that it is in, and holds no record, which is all that a read of the status asks of it.
type stateStore struct {
	recordStore
	state credentialstore.State
}

func (s stateStore) State() credentialstore.State { return s.state }

func (stateStore) Advice() string { return "" }

func (s stateStore) ListWithDamaged(context.Context, string, credentialstore.Kind) ([]credentialstore.Summary, error) {
	return nil, nil
}

// The reads of the status are numbered in the order in which the store was looked at, which no caller can change: a read that waits for
// the records waits behind the one that has them, and gets the number after it, whatever else is under way.
func TestTheReadsOfTheStoreStatusAreNumberedInTheOrderInWhichTheStoreWasLookedAt(t *testing.T) {
	cf := newCredentialStoreFixtureFor(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var asked atomic.Int32
	records := recordsOver(cf.pm.stateRoot, func(context.Context) (recordStore, error) {
		if asked.Add(1) == 1 {
			close(entered)
			<-release
			return stateStore{state: credentialstore.LockedCustodyLocked}, nil
		}
		return stateStore{state: credentialstore.Ready}, nil
	}, cf.custody.Kind(), cf.pm.logger)

	type read struct {
		status CredentialStoreStatus
		number uint64
	}
	reading := func(into chan<- read) {
		status, number, ok := records.status(t.Context())
		if ok {
			into <- read{status: status, number: number}
		}
	}
	first, second := make(chan read, 1), make(chan read, 1)
	go reading(first)
	<-entered // The first read has the records, and is in the store.
	go reading(second)
	close(release)

	earlier, later := <-first, <-second
	require.Equal(t, uint64(1), earlier.number)
	require.Equal(t, StoredReasonCustodyLocked, earlier.status.Reason, "the first read is of the store as it was when the first looked")
	require.Equal(t, uint64(2), later.number)
	require.True(t, later.status.Usable, "and the second is of the store as it was after")
}
