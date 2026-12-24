//go:build devcontrol

package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devcontrol"
	"github.com/omniviewdev/omniview/internal/devsession"
	"github.com/omniviewdev/omniview/internal/instance"
)

const (
	hostCanary    = "host-canary-5d2b80e4a7c1"
	hostWorkspace = "f14566c4-5130-4e3f-aa09-3e49c63b29a7"
)

// credentialManager is the part of the plugin manager that the credential service asks, with nothing behind it that could keep a
// credential: the service has no store here, which is how the service of a build with no keychain answers, and every method that is not
// written here is the nil interface's, which fails the test that reaches it.
type credentialManager struct {
	plugin.Manager
	mu           sync.Mutex
	declarations plugin.CredentialDeclarations
	outcome      plugin.BindingOutcome
	bindErr      error
	resetErr     error
	resets       int
	// unrevoked and unrevokedUntil are what a reset says that it could not revoke, and unrevocable and unrevocableUntil what it says of the leases
	// that could never be revoked.
	unrevoked        int
	unrevokedUntil   time.Time
	unrevocable      int
	unrevocableUntil time.Time
	applied          []plugin.BindingApply
	// bindings is what the manager lists for any plugin. A plugin that has a binding that names a credential has a grant of it on record, so
	// that a bind of it is not put to a person, which this host has no one to ask: the tests that bind say which they have.
	bindings []plugin.CredentialBinding
}

func (m *credentialManager) StoredCredentials() *plugin.StoredCredentials { return nil }

func (m *credentialManager) IssuedCredentials() *plugin.IssuedCredentials { return nil }

func (m *credentialManager) CredentialDeclarations(string) plugin.CredentialDeclarations {
	return m.declarations
}

func (m *credentialManager) CredentialBindings(context.Context, string, string) ([]plugin.CredentialBinding, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.bindings, nil
}

func (m *credentialManager) CheckCredentialBinding(context.Context, string, string, credentialhost.CredentialID) error {
	return nil
}

func (m *credentialManager) SetCredentialBinding(
	_ context.Context, _, _, _ string, _ credentialhost.CredentialID, apply plugin.BindingApply,
) (plugin.BindingOutcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.applied = append(m.applied, apply)
	return m.outcome, m.bindErr
}

func (m *credentialManager) ClearCredentialBinding(_ context.Context, _, _, _ string, apply plugin.BindingApply) (plugin.BindingOutcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.applied = append(m.applied, apply)
	return m.outcome, m.bindErr
}

func (m *credentialManager) ResetCredentialStore(context.Context) (plugin.CredentialStoreReset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resets++
	return plugin.CredentialStoreReset{Began: true, Unrevoked: m.unrevoked, UnrevokedUntil: m.unrevokedUntil, Unrevocable: m.unrevocable, UnrevocableUntil: m.unrevocableUntil}, m.resetErr
}

type recordingEmitter struct {
	mu     sync.Mutex
	events []string
}

func (e *recordingEmitter) Emit(event string, _ ...any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.events = append(e.events, event)
}

func (e *recordingEmitter) told() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.events...)
}

// startCredentialRoute starts the real control server over the adapter of the service, and returns a real client of it.
func startCredentialRoute(t *testing.T, service *plugin.CredentialService) *devcontrol.Client {
	t.Helper()
	store, err := devsession.OpenDiscoveryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const generation = "credential-route-generation"
	process, err := devsession.CaptureProcess(os.Getpid(), devsession.ProcessOwner{WorkspaceID: hostWorkspace, Generation: generation, Role: "host", Source: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	descriptor := devcontract.InstanceDescriptor{
		SchemaVersion: devcontract.SchemaVersion, WorkspaceID: hostWorkspace, InstanceID: "7da9b9de-d833-4075-b3a7-1e74c7051390",
		Generation: generation, Kind: "development", StateRoot: t.TempDir(), Process: process,
	}
	server, err := devcontrol.Start(context.Background(), devcontrol.Config{Descriptor: descriptor, Discovery: store, Adapters: devcontrol.Adapters{
		Inspect:     func(context.Context) (devcontract.InstanceDescriptor, error) { return descriptor, nil },
		Plugins:     struct{ devcontrol.Plugins }{},
		Dev:         struct{ devcontrol.Dev }{},
		Settings:    struct{ devcontrol.Settings }{},
		Credentials: NewCredentials(service),
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close(context.Background()) })
	discovery, err := store.Read(context.Background(), hostWorkspace, generation)
	if err != nil {
		t.Fatal(err)
	}
	token, err := os.ReadFile(discovery.TokenFile)
	if err != nil {
		t.Fatal(err)
	}
	client, err := devcontrol.NewClient(server.Endpoint(), token, hostWorkspace, generation)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}

// call makes one operation through the route and waits for it when it is a change: the answer and the error, as a command is given them.
func call(t *testing.T, client *devcontrol.Client, operation string, params any) (devcontract.Response, error) {
	t.Helper()
	response, err := client.Call(context.Background(), operation, params)
	if err != nil || response.OperationID == "" {
		return response, err
	}
	return client.Wait(context.Background(), response.OperationID, 5*time.Second)
}

func appError(t *testing.T, err error) *apperror.AppError {
	t.Helper()
	var app *apperror.AppError
	if !errors.As(err, &app) {
		t.Fatalf("not a refusal of the service: %v", err)
	}
	return app
}

func strictDecode(t *testing.T, data json.RawMessage, into any) {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		t.Fatalf("the answer has a field that the client does not read, or none of the type: %s: %v", data, err)
	}
}

func newCredentialFixture(t *testing.T) (*credentialManager, *recordingEmitter, *plugin.CredentialService, *devcontrol.Client) {
	t.Helper()
	manager := &credentialManager{}
	emitter := &recordingEmitter{}
	service := plugin.NewCredentialService(manager, emitter, nil, nil)
	return manager, emitter, service, startCredentialRoute(t, service)
}

// What control asks of the service it asks of the very service that the page asks, and a refusal reaches the client as the service tells it:
// the code and the sentence are the service's own, whatever the operation, and the exit status is made of the code.
func TestARefusalOfTheServiceReachesTheClientInTheServicesWords(t *testing.T) {
	_, _, service, client := newCredentialFixture(t)
	ctx := context.Background()
	material, err := serviceMaterial(devcontrol.CredentialMaterial{"token": hostCanary})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		operation string
		params    any
		direct    func() error
		exit      int
	}{
		{"credentials.list", devcontrol.EmptyParams{}, func() error { _, e := service.ListCredentials(ctx); return e }, 5},
		{"credentials.uses", devcontrol.CredentialUsesParams{CredentialID: "c"}, func() error { _, e := service.ListCredentialUses(ctx, "c"); return e }, 5},
		{"credentials.create", devcontrol.CredentialCreateParams{Type: "t", Label: "l", Material: devcontrol.CredentialMaterial{"token": hostCanary}},
			func() error {
				_, e := service.CreateCredential(ctx, plugin.CreateCredentialRequest{Type: "t", Label: "l", Material: material})
				return e
			}, 5},
		{"credentials.replace", devcontrol.CredentialReplaceParams{CredentialID: "c", Material: devcontrol.CredentialMaterial{"token": hostCanary}},
			func() error { _, e := service.ReplaceCredentialMaterial(ctx, "c", material); return e }, 5},
		{"credentials.rename", devcontrol.CredentialRenameParams{CredentialID: "c", Label: "l"},
			func() error { _, e := service.RenameCredential(ctx, "c", "l"); return e }, 5},
		{"credentials.delete", devcontrol.CredentialDeleteParams{CredentialID: "c"}, func() error { return service.DeleteCredential(ctx, "c") }, 5},
		{"credentials.bind", devcontrol.CredentialBindParams{PluginID: "p", ConnectionID: "k", Slot: "s", CredentialID: "c", Apply: "later"},
			func() error { _, e := service.SetCredentialBinding(ctx, "p", "k", "s", "c", "later"); return e }, 2},
		{"credentials.unbind", devcontrol.CredentialUnbindParams{PluginID: "p", ConnectionID: "k", Slot: "s", Apply: ""},
			func() error { _, e := service.ClearCredentialBinding(ctx, "p", "k", "s", ""); return e }, 2},
		{"credentials.reset", devcontrol.CredentialResetParams{Erase: "everything"},
			func() error { _, e := service.ResetCredentialStore(ctx, "everything"); return e }, 2},
	} {
		t.Run(tt.operation, func(t *testing.T) {
			want := appError(t, tt.direct())
			response, callErr := call(t, client, tt.operation, tt.params)
			if response.Error == nil || response.Error.Code != want.Code || response.Error.Message != want.Detail || devcontract.ExitCode(callErr) != tt.exit {
				t.Fatalf("the route answered %+v (exit %d), the service %s: %s", response.Error, devcontract.ExitCode(callErr), want.Code, want.Detail)
			}
			if want.Code == "" || want.Detail == "" || strings.Contains(response.Error.Message, hostCanary) {
				t.Fatalf("a refusal has a code and a sentence, and the sentence holds nothing that was entered: %+v", response.Error)
			}
		})
	}
}

// The classes of refusal that a stub of the manager can produce each exit with the status of their class.
func TestRefusalsOfTheBindingsExitWithTheStatusOfTheirClass(t *testing.T) {
	manager, _, _, client := newCredentialFixture(t)
	manager.bindings = []plugin.CredentialBinding{{Plugin: "p", Connection: "k", Slot: "s", Credential: "c", Damaged: false}}
	for _, tt := range []struct {
		err  error
		code string
		exit int
	}{
		{plugin.ErrCredentialPluginNotBound, "CREDENTIAL_PLUGIN_NOT_BOUND", 3},
		{plugin.ErrCredentialNotFound, "CREDENTIAL_NOT_FOUND", 3},
		{&plugin.CredentialBindingError{Reason: plugin.BindingReasonSlot}, "CREDENTIAL_BINDING_SLOT_UNKNOWN", 2},
		{&plugin.CredentialBindingError{Reason: plugin.BindingReasonType}, "CREDENTIAL_BINDING_TYPE_MISMATCH", 2},
		{context.DeadlineExceeded, "CREDENTIAL_TIMEOUT", 7},
		{errors.New("an unclassified failure: " + hostCanary), "CREDENTIAL_OPERATION_FAILED", 5},
	} {
		manager.bindErr = tt.err
		response, err := call(t, client, "credentials.bind", devcontrol.CredentialBindParams{PluginID: "p", ConnectionID: "k", Slot: "s", CredentialID: "c", Apply: "now"})
		if response.Error == nil || response.Error.Code != tt.code || devcontract.ExitCode(err) != tt.exit || strings.Contains(response.Error.Message, hostCanary) {
			t.Errorf("%v: %+v exit %d, want %s exit %d", tt.err, response.Error, devcontract.ExitCode(err), tt.code, tt.exit)
		}
	}
}

func TestTheAnswersOfTheServiceAreReadByTheClient(t *testing.T) {
	manager, emitter, service, client := newCredentialFixture(t)
	status, err := call(t, client, "credentials.status", devcontrol.EmptyParams{})
	var gotStatus devcontrol.CredentialStoreStatus
	if err != nil {
		t.Fatal(err)
	}
	strictDecode(t, status.Result, &gotStatus)
	if direct := service.GetCredentialStoreStatus(context.Background()); gotStatus.Usable != direct.Usable || gotStatus.Reason != string(direct.Reason) || gotStatus.Recovery != string(direct.Recovery) || gotStatus.Reason == "" {
		t.Fatalf("status %+v, the service says %+v", gotStatus, direct)
	}

	manager.declarations = plugin.CredentialDeclarations{
		Plugin: "p", Reason: plugin.DeclarationsKnown, MaxLabelBytes: 256,
		Types: []plugin.CredentialTypeDeclaration{{ID: "core.bearer/v1", Fields: []plugin.CredentialFieldDeclaration{
			{Name: "token", Secret: true, Required: true, Format: "bearer-token", Multiline: false, MaxBytes: 8192},
		}}},
		Slots: []plugin.CredentialSlotDeclaration{{Name: "access", Accepts: []string{"core.bearer/v1"}}},
	}
	declared, err := call(t, client, "credentials.declarations", devcontrol.CredentialPluginParams{PluginID: "p"})
	var gotDeclarations devcontrol.CredentialDeclarations
	if err != nil {
		t.Fatal(err)
	}
	strictDecode(t, declared.Result, &gotDeclarations)
	if !reflect.DeepEqual(gotDeclarations, devcontrol.CredentialDeclarations{
		Plugin: "p", Reason: "", MaxLabelBytes: 256,
		Types: []devcontrol.CredentialTypeDeclaration{{ID: "core.bearer/v1", Fields: []devcontrol.CredentialFieldDeclaration{
			{Name: "token", Secret: true, Required: true, Format: "bearer-token", Multiline: false, MaxBytes: 8192},
		}}},
		Slots: []devcontrol.CredentialSlotDeclaration{{Name: "access", Accepts: []string{"core.bearer/v1"}}},
	}) {
		t.Fatalf("declarations %+v", gotDeclarations)
	}

	bindings, err := call(t, client, "credentials.bindings", devcontrol.CredentialBindingsParams{PluginID: "p", ConnectionID: ""})
	var gotBindings []devcontrol.CredentialBinding
	if err != nil {
		t.Fatal(err)
	}
	strictDecode(t, bindings.Result, &gotBindings)
	if gotBindings == nil || len(gotBindings) != 0 {
		t.Fatalf("a plugin with no bindings has an empty list: %s", bindings.Result)
	}

	manager.bindings = []plugin.CredentialBinding{{Plugin: "p", Connection: "k", Slot: "access", Credential: "c", Damaged: false}}
	manager.outcome = plugin.BindingOutcome{
		Applied: plugin.BindingRestarted, StoppedMeanwhile: false,
		Restart: apperror.New(apperror.TypeInternal, 500, "Start failed", "The connection could not be started."),
	}
	bound, err := call(t, client, "credentials.bind", devcontrol.CredentialBindParams{PluginID: "p", ConnectionID: "k", Slot: "access", CredentialID: "c", Apply: devcontrol.CredentialApplyNow})
	var gotResult devcontrol.CredentialBindingResult
	if err != nil {
		t.Fatal(err)
	}
	strictDecode(t, bound.Result, &gotResult)
	if gotResult.Result != "restarted" || gotResult.Restart == nil || gotResult.Restart.Detail != "The connection could not be started." {
		t.Fatalf("bind result %+v", gotResult)
	}
	manager.outcome = plugin.BindingOutcome{Applied: plugin.BindingSavedForNextStart, StoppedMeanwhile: true, Restart: nil}
	cleared, err := call(t, client, "credentials.unbind", devcontrol.CredentialUnbindParams{PluginID: "p", ConnectionID: "k", Slot: "access", Apply: devcontrol.CredentialApplyNextStart})
	if err != nil {
		t.Fatal(err)
	}
	var gotCleared devcontrol.CredentialBindingResult
	strictDecode(t, cleared.Result, &gotCleared)
	if gotCleared.Result != "next-start" || !gotCleared.StoppedMeanwhile || gotCleared.Restart != nil {
		t.Fatalf("unbind result %+v", gotCleared)
	}
	// The apply words reach the manager as the words that the page sends, and the open windows are told, as they are of the page's changes.
	if !reflect.DeepEqual(manager.applied, []plugin.BindingApply{plugin.BindingApplyNow, plugin.BindingApplyAtNextStart}) {
		t.Fatalf("applied %v", manager.applied)
	}
	if told := emitter.told(); !reflect.DeepEqual(told, []string{plugin.EventCredentialBindingChanged, plugin.EventCredentialBindingChanged}) {
		t.Fatalf("events %v", told)
	}
}

// The reset is the service's, with its confirmation: asked for by another name than its own it erases nothing and says why, in its words.
func TestTheResetIsTheServicesWithItsConfirmation(t *testing.T) {
	manager, emitter, _, client := newCredentialFixture(t)
	refused, err := call(t, client, "credentials.reset", devcontrol.CredentialResetParams{Erase: "yes"})
	if devcontract.ExitCode(err) != 2 || refused.Error == nil || refused.Error.Code != "CREDENTIAL_RESET_NOT_CONFIRMED" || manager.resets != 0 || len(emitter.told()) != 0 {
		t.Fatalf("an unconfirmed reset: %+v %v (resets %d, events %v)", refused.Error, err, manager.resets, emitter.told())
	}
	done, err := call(t, client, "credentials.reset", devcontrol.CredentialResetParams{Erase: devcontrol.CredentialEraseEverything})
	if err != nil {
		t.Fatal(err)
	}
	var status devcontrol.CredentialStoreStatus
	strictDecode(t, done.Result, &status)
	if manager.resets != 1 || !reflect.DeepEqual(emitter.told(), []string{plugin.EventCredentialStoreReset}) {
		t.Fatalf("a confirmed reset: resets %d, events %v", manager.resets, emitter.told())
	}
}

// What the reset could not revoke is told as the service tells it, in the answer of the reset and in no other: a client that reads the status
// afterwards is told nothing of it.
func TestTheResetTellsWhatItCouldNotRevokeInItsAnswerAlone(t *testing.T) {
	manager, _, _, client := newCredentialFixture(t)
	until := time.Date(2031, time.April, 5, 6, 7, 8, 0, time.UTC)
	later := until.Add(time.Hour)
	manager.unrevoked, manager.unrevokedUntil = 2, until
	manager.unrevocable, manager.unrevocableUntil = 3, later

	done, err := call(t, client, "credentials.reset", devcontrol.CredentialResetParams{Erase: devcontrol.CredentialEraseEverything})
	if err != nil {
		t.Fatal(err)
	}
	var status devcontrol.CredentialStoreStatus
	strictDecode(t, done.Result, &status)
	if status.Unrevoked != 2 || status.UnrevokedUntil == nil || !status.UnrevokedUntil.Equal(until) ||
		status.Unrevocable != 3 || status.UnrevocableUntil == nil || !status.UnrevocableUntil.Equal(later) {
		t.Fatalf("the answer of the reset: %+v", status)
	}
	read, err := call(t, client, "credentials.status", devcontrol.EmptyParams{})
	if err != nil {
		t.Fatal(err)
	}
	var after devcontrol.CredentialStoreStatus
	strictDecode(t, read.Result, &after)
	if after.Unrevoked != 0 || after.UnrevokedUntil != nil || after.Unrevocable != 0 || after.UnrevocableUntil != nil {
		t.Fatalf("the status that is read afterwards: %+v", after)
	}
}

// The words that control and the service must share are the same words: the name that confirms a reset and the two ways to apply a binding.
func TestTheWordsOfControlAreTheWordsOfTheService(t *testing.T) {
	if devcontrol.CredentialEraseEverything != string(plugin.CredentialStoreEraseEverything) {
		t.Fatalf("the reset is confirmed by %q, which is not %q", devcontrol.CredentialEraseEverything, plugin.CredentialStoreEraseEverything)
	}
	if devcontrol.CredentialApplyNow != string(plugin.BindingApplyModeNow) || devcontrol.CredentialApplyNextStart != string(plugin.BindingApplyModeNextStart) {
		t.Fatal("the words that say when a binding applies are not the service's")
	}
}

// jsonFields is the fields of a struct that its JSON form has, by name.
func jsonFields(t reflect.Type) map[string]reflect.Type {
	fields := map[string]reflect.Type{}
	for i := range t.NumField() {
		field := t.Field(i)
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "" || name == "-" {
			continue
		}
		fields[name] = field.Type
	}
	return fields
}

// shapeProblem says how a type that the client reads is not what the service writes: a field that the service has no JSON name for, or has of
// another kind. The client may read fewer fields than the service writes, and not other ones.
func shapeProblem(path string, client, service reflect.Type) string {
	for client.Kind() == reflect.Pointer {
		client = client.Elem()
	}
	for service.Kind() == reflect.Pointer {
		service = service.Elem()
	}
	if client.Kind() != service.Kind() || (client.Kind() == reflect.Struct && (client.PkgPath() == "time") != (service.PkgPath() == "time")) {
		return fmt.Sprintf("%s: the client reads a %s, the service writes a %s", path, client, service)
	}
	if client.Kind() == reflect.Slice {
		return shapeProblem(path+"[]", client.Elem(), service.Elem())
	}
	if client.Kind() != reflect.Struct || client.PkgPath() == "time" {
		return ""
	}
	written := jsonFields(service)
	for name, field := range jsonFields(client) {
		other, ok := written[name]
		if !ok {
			return fmt.Sprintf("%s.%s: the service writes no such field", path, name)
		}
		if problem := shapeProblem(path+"."+name, field, other); problem != "" {
			return problem
		}
	}
	return ""
}

// The client reads the answers of the service as types of its own, because it cannot import the service's. Each of them holds fields that
// the service writes, as it writes them: a field that the service renames or changes is a field that the client no longer reads.
func TestEveryAnswerTheClientReadsHasTheShapeThatTheServiceWrites(t *testing.T) {
	for _, pair := range []struct{ client, service reflect.Type }{
		{reflect.TypeFor[devcontrol.CredentialStoreStatus](), reflect.TypeFor[plugin.CredentialStoreStatus]()},
		{reflect.TypeFor[devcontrol.CredentialInfo](), reflect.TypeFor[plugin.CredentialInfo]()},
		{reflect.TypeFor[devcontrol.CredentialDeclarations](), reflect.TypeFor[plugin.CredentialDeclarations]()},
		{reflect.TypeFor[devcontrol.CredentialBinding](), reflect.TypeFor[plugin.CredentialBindingView]()},
		{reflect.TypeFor[devcontrol.CredentialBindingResult](), reflect.TypeFor[plugin.CredentialBindingResult]()},
		{reflect.TypeFor[devcontrol.CredentialUse](), reflect.TypeFor[plugin.CredentialUse]()},
		{reflect.TypeFor[devcontrol.CredentialTypeDeclaration](), reflect.TypeFor[plugin.CredentialTypeDeclaration]()},
		{reflect.TypeFor[devcontrol.CredentialConsumerLease](), reflect.TypeFor[plugin.IssuedConsumerLease]()},
	} {
		if problem := shapeProblem(pair.client.Name(), pair.client, pair.service); problem != "" {
			t.Errorf("%s", problem)
		}
	}
	// The check sees what it is for.
	if shapeProblem("x", reflect.TypeFor[struct {
		Gone int `json:"gone"`
	}](), reflect.TypeFor[devcontrol.CredentialInfo]()) == "" {
		t.Fatal("a field that the service does not write was not found")
	}
}

// The host-wide reads are the service's own: a host with no store and no plugin that runs has no type that a credential can be entered of, which is
// an empty list on the wire, and says so as the service does.
func TestTheHostWideTypesAreTheServicesOwnAnswer(t *testing.T) {
	_, _, service, client := newCredentialFixture(t)
	response, err := call(t, client, "credentials.types", devcontrol.EmptyParams{})
	if err != nil {
		t.Fatal(err)
	}
	var got []devcontrol.CredentialTypeDeclaration
	strictDecode(t, response.Result, &got)
	if got == nil || len(got) != 0 || len(service.ListCredentialTypes()) != 0 {
		t.Fatalf("types %s, the service says %+v", response.Result, service.ListCredentialTypes())
	}
}

// The material is handed to the service in the form that only its own decoder makes, with every field of it, and shows itself nowhere.
func TestMaterialIsHandedToTheServiceWholeAndRendersAsAFixedWord(t *testing.T) {
	material, err := serviceMaterial(devcontrol.CredentialMaterial{"token": hostCanary, "username": "reader"})
	if err != nil {
		t.Fatal(err)
	}
	values := reflect.ValueOf(material).FieldByName("values")
	if values.Len() != 2 || values.MapIndex(reflect.ValueOf("token")).String() != hostCanary || values.MapIndex(reflect.ValueOf("username")).String() != "reader" {
		t.Fatal("the service is not given the fields that were sent")
	}
	encoded, err := json.Marshal(material)
	if err != nil || string(encoded) != `"[REDACTED]"` || strings.Contains(fmt.Sprintf("%v %+v %#v", material, material, material), hostCanary) {
		t.Fatalf("the material shows itself: %s %v", encoded, err)
	}
	if _, err = serviceMaterial(nil); err != nil {
		t.Fatalf("material with no field: %v", err)
	}
}

func TestARefusalIsTheCodeAndTheSentenceAndNothingBehindThem(t *testing.T) {
	cause := errors.New("the text of a failure: " + hostCanary)
	refused := refusal(fmt.Errorf("while serving: %w", &apperror.AppError{
		Err: cause, Type: apperror.TypeValidation, Title: "Title", Status: 422, Detail: "A sentence.", Code: "CREDENTIAL_X",
	}))
	var told *devcontrol.CredentialError
	if !errors.As(refused, &told) || told.Code != "CREDENTIAL_X" || told.Message != "A sentence." || errors.Unwrap(refused) != nil || errors.Is(refused, cause) {
		t.Fatalf("refusal %#v", refused)
	}
	if refusal(nil) != nil {
		t.Fatal("no failure is no refusal")
	}
	if !errors.Is(refusal(apperror.Cancelled()), context.Canceled) {
		t.Fatal("a caller that gave up is told as every operation's is")
	}
	plain := errors.New("not a refusal")
	if !errors.Is(refusal(plain), plain) {
		t.Fatal("an error that is not the service's is left as it is")
	}
}

// Development control is registered only for a development instance: a production instance gets no service, no listener and no token, from the
// first line of the registration, and so nothing that reaches the credential service.
func TestARegistrationForAnInstanceThatIsNotADevelopmentInstanceDoesNothing(t *testing.T) {
	for _, kind := range []string{"production", "", "staging"} {
		profile := instance.Profile{Descriptor: devcontract.InstanceDescriptor{Kind: kind}}
		ready, err := Register(nil, profile, nil, nil, nil, nil, nil, nil, nil, nil)
		if ready != nil || err != nil {
			t.Fatalf("kind %q: ready %v, error %v", kind, ready != nil, err)
		}
	}
}
