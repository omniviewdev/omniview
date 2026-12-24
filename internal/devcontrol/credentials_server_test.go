//go:build devcontrol

package devcontrol

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsession"
	"github.com/omniviewdev/omniview/internal/ownservers"
)

// recordingCredentials is a credential service that answers with fixed metadata and keeps what it was asked, by operation.
type recordingCredentials struct {
	mu       sync.Mutex
	received map[string]any
	failure  error
}

func (f *recordingCredentials) take(operation string, params any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.received == nil {
		f.received = map[string]any{}
	}
	f.received[operation] = params
	return f.failure
}

func (f *recordingCredentials) asked(operation string) any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.received[operation]
}

func (f *recordingCredentials) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.received)
}

func fixtureInfo() CredentialInfo {
	return CredentialInfo{ID: "c1", Type: "core.bearer/v1", Label: "kind reader", Revision: 1, Status: "ready"}
}

func (f *recordingCredentials) StoreStatus(context.Context) (any, error) {
	return CredentialStoreStatus{Usable: true, Reason: "", Recovery: "none"}, f.take("status", nil)
}

func (f *recordingCredentials) Declarations(_ context.Context, p CredentialPluginParams) (any, error) {
	return CredentialDeclarations{Plugin: p.PluginID, Reason: "", MaxLabelBytes: 256, Types: nil, Slots: nil}, f.take("declarations", p)
}

func (f *recordingCredentials) List(context.Context) (any, error) {
	return []CredentialInfo{fixtureInfo()}, f.take("list", nil)
}

func (f *recordingCredentials) Types(context.Context) (any, error) {
	return []CredentialTypeDeclaration{{ID: "core.bearer/v1", Fields: []CredentialFieldDeclaration{}}}, f.take("types", nil)
}

func (f *recordingCredentials) Uses(_ context.Context, p CredentialUsesParams) (any, error) {
	return []CredentialUse{{Kind: "binding", Plugin: "p", Connection: "k-1", Slot: "access", Recipe: "", Status: "ready"}}, f.take("uses", p)
}

func (f *recordingCredentials) Revocations(context.Context) (any, error) {
	return []CredentialRevocation{{
		ID: "op-1", IssuerPlugin: "p", Issuer: "i", Consumer: "c", CredentialID: "issue-1", Label: "l", Type: "t", State: "owed", Cause: "withdrawn",
		Reason: "unreachable", Attempts: 1, Created: time.Time{}, Ended: time.Time{}, Last: time.Time{}, Next: time.Time{}, Settled: time.Time{},
		NotAfter: time.Time{},
	}}, f.take("revocations", EmptyParams{})
}

func (f *recordingCredentials) Create(_ context.Context, p CredentialCreateParams) (any, error) {
	return fixtureInfo(), f.take("create", p)
}

func (f *recordingCredentials) Replace(_ context.Context, p CredentialReplaceParams) (any, error) {
	return fixtureInfo(), f.take("replace", p)
}

func (f *recordingCredentials) Rename(_ context.Context, p CredentialRenameParams) (any, error) {
	return fixtureInfo(), f.take("rename", p)
}

func (f *recordingCredentials) Delete(_ context.Context, p CredentialDeleteParams) (any, error) {
	return nil, f.take("delete", p)
}

func (f *recordingCredentials) Bindings(_ context.Context, p CredentialBindingsParams) (any, error) {
	return []CredentialBinding{}, f.take("bindings", p)
}

func (f *recordingCredentials) Bind(_ context.Context, p CredentialBindParams) (any, error) {
	return CredentialBindingResult{Result: "restarted", StoppedMeanwhile: false, Restart: nil}, f.take("bind", p)
}

func (f *recordingCredentials) Unbind(_ context.Context, p CredentialUnbindParams) (any, error) {
	return CredentialBindingResult{Result: "next-start", StoppedMeanwhile: false, Restart: nil}, f.take("unbind", p)
}

func (f *recordingCredentials) Reset(_ context.Context, p CredentialResetParams) (any, error) {
	return CredentialStoreStatus{Usable: true, Reason: "", Recovery: "none"}, f.take("reset", p)
}

func credentialServer(t *testing.T, credentials Credentials) *Server {
	t.Helper()
	s := newServer(context.Background(), Config{
		Descriptor: devcontract.InstanceDescriptor{WorkspaceID: testWorkspace, Generation: "host-generation", Kind: "development"},
		Adapters:   Adapters{Credentials: credentials},
	}, []byte("test-token-with-more-than-thirty-two-bytes"))
	s.host = "127.0.0.1:45678"
	t.Cleanup(s.cancel)
	return s
}

// credentialClient is a real client of a server of the credential service that listens on a loopback port of its own.
func credentialClient(t *testing.T, credentials Credentials) *Client {
	t.Helper()
	s := credentialServer(t, credentials)
	server := httptest.NewUnstartedServer(http.HandlerFunc(s.serveHTTP))
	s.host = server.Listener.Addr().String()
	server.Start()
	t.Cleanup(server.Close)
	client, err := NewClient(s.Endpoint(), s.token, testWorkspace, "host-generation")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}

func TestCredentialOperationsReachTheServiceWithTheirParameters(t *testing.T) {
	for _, tt := range []struct {
		operation string
		params    map[string]any
		change    bool
		asked     string
		want      any
	}{
		{"credentials.status", map[string]any{}, false, "status", nil},
		{"credentials.declarations", map[string]any{"pluginID": "p"}, false, "declarations", CredentialPluginParams{PluginID: "p"}},
		{"credentials.list", map[string]any{}, false, "list", nil},
		{"credentials.types", map[string]any{}, false, "types", nil},
		{"credentials.uses", map[string]any{"credentialID": "c1"}, false, "uses", CredentialUsesParams{CredentialID: "c1"}},
		{"credentials.bindings", map[string]any{"pluginID": "p", "connectionID": "file/k-1"}, false, "bindings", CredentialBindingsParams{PluginID: "p", ConnectionID: "file/k-1"}},
		{"credentials.create", map[string]any{"type": "t", "label": "l", "material": map[string]string{"token": materialCanary}}, true, "create",
			CredentialCreateParams{Type: "t", Label: "l", Material: CredentialMaterial{"token": materialCanary}}},
		{"credentials.replace", map[string]any{"credentialID": "c1", "material": map[string]string{"token": materialCanary}}, true, "replace",
			CredentialReplaceParams{CredentialID: "c1", Material: CredentialMaterial{"token": materialCanary}}},
		{"credentials.rename", map[string]any{"credentialID": "c1", "label": "new"}, true, "rename",
			CredentialRenameParams{CredentialID: "c1", Label: "new"}},
		{"credentials.delete", map[string]any{"credentialID": "c1"}, true, "delete", CredentialDeleteParams{CredentialID: "c1"}},
		{"credentials.bind", map[string]any{"pluginID": "p", "connectionID": "k-1", "slot": "access", "credentialID": "c1", "apply": "now"}, true, "bind",
			CredentialBindParams{PluginID: "p", ConnectionID: "k-1", Slot: "access", CredentialID: "c1", Apply: "now"}},
		{"credentials.unbind", map[string]any{"pluginID": "p", "connectionID": "k-1", "slot": "access", "apply": "next-start"}, true, "unbind",
			CredentialUnbindParams{PluginID: "p", ConnectionID: "k-1", Slot: "access", Apply: "next-start"}},
		{"credentials.reset", map[string]any{"erase": CredentialEraseEverything}, true, "reset", CredentialResetParams{Erase: CredentialEraseEverything}},
	} {
		t.Run(tt.operation, func(t *testing.T) {
			service := &recordingCredentials{}
			s := credentialServer(t, service)
			response := send(t, s, tt.operation, tt.params, nil)
			switch {
			case tt.change && (response.Status != "accepted" || response.OperationID == "" || len(response.Result) != 0):
				t.Fatalf("a change is an accepted operation: %+v", response)
			case !tt.change && (response.Status != "succeeded" || response.OperationID != "" || len(response.Result) == 0):
				t.Fatalf("a read answers at once: %+v", response)
			}
			if tt.change {
				if response = waitOperation(t, s, response); response.Status != "succeeded" || response.Error != nil {
					t.Fatalf("the operation did not succeed: %+v", response)
				}
			}
			if got := service.asked(tt.asked); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("the service was asked %+v, want %+v", got, tt.want)
			}
		})
	}
}

// What the service answers is encoded as it is: the result of a read, and of the operation of a change, is the service's own answer.
func TestCredentialResultsAreTheAnswersOfTheService(t *testing.T) {
	s := credentialServer(t, &recordingCredentials{})
	read := send(t, s, "credentials.list", map[string]any{}, nil)
	var infos []CredentialInfo
	if err := json.Unmarshal(read.Result, &infos); err != nil || len(infos) != 1 || infos[0] != fixtureInfo() {
		t.Fatalf("list result %s: %v", read.Result, err)
	}
	change := waitOperation(t, s, send(t, s, "credentials.bind", map[string]any{"pluginID": "p", "connectionID": "k", "slot": "s", "credentialID": "c", "apply": "now"}, nil))
	var result CredentialBindingResult
	if err := json.Unmarshal(change.Result, &result); err != nil || result.Result != "restarted" {
		t.Fatalf("bind result %s: %v", change.Result, err)
	}
}

// The parameters of an operation are held to its schema, and what the schema does not say is refused before the service is asked.
func TestCredentialParametersAreHeldToTheirSchemas(t *testing.T) {
	material := map[string]any{"token": materialCanary}
	for _, tt := range []struct {
		name      string
		operation string
		params    any
	}{
		{"an unknown field of a read", "credentials.list", map[string]any{"extra": 1}},
		{"a plugin of a list, which is the host's", "credentials.list", map[string]any{"pluginID": "p"}},
		{"a plugin of a credential, which is the host's", "credentials.create", map[string]any{"pluginID": "p", "type": "t", "label": "l", "material": material}},
		{"a plugin of the uses of a credential", "credentials.uses", map[string]any{"pluginID": "p", "credentialID": "c"}},
		{"an unknown field of a change", "credentials.delete", map[string]any{"credentialID": "c", "force": true}},
		{"a field that the operation does not have", "credentials.rename", map[string]any{"credentialID": "c", "label": "l", "material": material}},
		{"material that is not an object", "credentials.create", map[string]any{"type": "t", "label": "l", "material": materialCanary}},
		{"material that is not text", "credentials.create", map[string]any{"type": "t", "label": "l", "material": map[string]any{"token": []string{materialCanary}}}},
		{"material that is a number", "credentials.replace", map[string]any{"credentialID": "c", "material": map[string]any{"token": 7}}},
		{"material and a field of another operation", "credentials.create", map[string]any{"type": "t", "label": "l", "material": material, "apply": "now"}},
		{"parameters that are null", "credentials.bind", nil},
		{"an erase that is not text", "credentials.reset", map[string]any{"erase": 1}},
		{"a status with parameters", "credentials.status", map[string]any{"pluginID": "p"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			service := &recordingCredentials{}
			s := credentialServer(t, service)
			response := send(t, s, tt.operation, tt.params, nil)
			encoded, _ := json.Marshal(response)
			if response.Error == nil || response.Error.Code != "invalid_params" || response.OperationID != "" || service.calls() != 0 {
				t.Fatalf("accepted: %s (service asked %d times)", encoded, service.calls())
			}
			if strings.Contains(string(encoded), materialCanary) {
				t.Fatalf("the refusal shows the parameters: %s", encoded)
			}
		})
	}
}

func TestCredentialOperationsWithoutAServiceAreRefused(t *testing.T) {
	client := credentialClient(t, nil)
	for _, operation := range []string{"credentials.status", "credentials.list", "credentials.create", "credentials.reset"} {
		response, err := client.Call(context.Background(), operation, map[string]any{})
		if devcontract.ExitCode(err) != 3 || response.Error == nil || response.Error.Code != "credentials_unavailable" || response.OperationID != "" {
			t.Fatalf("%s: %+v %v", operation, response, err)
		}
	}
}

// A refusal of the service reaches the client with the service's own code and sentence, and exits with the class of its code. The refusal
// is all that the operation keeps of it: no text of what was behind it.
func TestACredentialRefusalKeepsItsCodeItsSentenceAndItsExit(t *testing.T) {
	for _, tt := range []struct {
		code, sentence string
		exit           int
	}{
		{"CREDENTIAL_TYPE_INVALID", "No running plugin takes that kind of credential. Choose one of the types that Omniview lists.", 2},
		{"CREDENTIAL_NOT_FOUND", "That credential no longer exists. Reload the list.", 3},
		{"CREDENTIAL_KEYCHAIN_LOCKED", "The system keychain is locked, so credentials cannot be read or saved. Unlock it, then try again.", 5},
		{"CREDENTIAL_TIMEOUT", "The credential operation took too long. Try again.", 7},
	} {
		t.Run(tt.code, func(t *testing.T) {
			service := &recordingCredentials{failure: fmt.Errorf("while serving: %w", &CredentialError{Code: tt.code, Message: tt.sentence})}
			client := credentialClient(t, service)
			read, err := client.Call(context.Background(), "credentials.list", EmptyParams{})
			if devcontract.ExitCode(err) != tt.exit || read.Error == nil || read.Error.Code != tt.code || read.Error.Message != tt.sentence {
				t.Fatalf("read: %+v %v", read, err)
			}
			accepted, err := client.Call(context.Background(), "credentials.delete", CredentialDeleteParams{CredentialID: "c"})
			if err != nil {
				t.Fatal(err)
			}
			done, err := client.Wait(context.Background(), accepted.OperationID, 2*time.Second)
			if devcontract.ExitCode(err) != tt.exit || done.Status != "failed" || done.Error == nil || done.Error.Code != tt.code || done.Error.Message != tt.sentence {
				t.Fatalf("change: %+v %v", done, err)
			}
			kept, err := client.Call(context.Background(), "operation.get", OperationParams{OperationID: accepted.OperationID, IncludeOutput: true})
			if err == nil || kept.Error == nil || kept.Error.Details["unsafeDiagnostic"] != tt.sentence {
				t.Fatalf("what the operation keeps of the refusal: %+v %v", kept, err)
			}
		})
	}
}

// A failure that is not a refusal of the service is told as every other operation's is: with no text of its own.
func TestAFailureOfTheCredentialServiceThatIsNotARefusalIsToldWithoutItsText(t *testing.T) {
	service := &recordingCredentials{failure: errors.New("exploded with " + materialCanary)}
	client := credentialClient(t, service)
	read, err := client.Call(context.Background(), "credentials.list", EmptyParams{})
	encoded, _ := json.Marshal(read)
	if devcontract.ExitCode(err) != 5 || read.Error == nil || read.Error.Code != "operation_failed" || strings.Contains(string(encoded), materialCanary) {
		t.Fatalf("read: %s %v", encoded, err)
	}
	accepted, err := client.Call(context.Background(), "credentials.delete", CredentialDeleteParams{CredentialID: "c"})
	if err != nil {
		t.Fatal(err)
	}
	done, _ := client.Wait(context.Background(), accepted.OperationID, 2*time.Second)
	encoded, _ = json.Marshal(done)
	if done.Error == nil || done.Error.Code != "operation_failed" || strings.Contains(string(encoded), materialCanary) {
		t.Fatalf("change: %s", encoded)
	}
}

// lockedBuffer is a log that the goroutines of a server write to at once.
type lockedBuffer struct {
	mu   sync.Mutex
	data bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.data.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.data.String()
}

// captureLogs gathers everything that the process logs, through slog at its lowest level and through the standard logger, which is where
// the HTTP server of the route writes what it logs of its own.
func captureLogs(t *testing.T) *lockedBuffer {
	t.Helper()
	logs := &lockedBuffer{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.Level(-1 << 10)})))
	log.SetOutput(logs)
	log.SetFlags(0)
	t.Cleanup(func() {
		slog.SetDefault(previous)
		log.SetOutput(os.Stderr)
		log.SetFlags(log.LstdFlags)
	})
	return logs
}

type credentialRoute struct {
	server    *Server
	client    *Client
	discovery *devsession.DiscoveryStore
}

// startCredentialRoute starts the real control server, with its private discovery and its token, for an instance of the kind.
func startCredentialRoute(t *testing.T, kind string, credentials Credentials) (credentialRoute, error) {
	t.Helper()
	var route credentialRoute
	store, err := devsession.OpenDiscoveryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	route.discovery = store
	const generation = "credential-generation"
	process, err := devsession.CaptureProcess(os.Getpid(), devsession.ProcessOwner{WorkspaceID: testWorkspace, Generation: generation, Role: "host", Source: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	descriptor := devcontract.InstanceDescriptor{
		SchemaVersion: devcontract.SchemaVersion, WorkspaceID: testWorkspace, InstanceID: "7da9b9de-d833-4075-b3a7-1e74c7051389",
		Generation: generation, Kind: kind, StateRoot: t.TempDir(), Process: process,
	}
	route.server, err = Start(context.Background(), Config{Descriptor: descriptor, Discovery: store, Adapters: Adapters{
		Inspect:     func(context.Context) (devcontract.InstanceDescriptor, error) { return descriptor, nil },
		Plugins:     fixturePlugins{},
		Dev:         fixtureDev{},
		Settings:    struct{ Settings }{},
		Credentials: credentials,
	}})
	if err != nil {
		return route, err
	}
	t.Cleanup(func() { _ = route.server.Close(context.Background()) })
	discovery, err := store.Read(context.Background(), testWorkspace, generation)
	if err != nil {
		t.Fatal(err)
	}
	token, err := os.ReadFile(discovery.TokenFile)
	if err != nil {
		t.Fatal(err)
	}
	if route.client, err = NewClient(route.server.Endpoint(), token, testWorkspace, generation); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(route.client.Close)
	return route, nil
}

// The material that a command sends reaches the service, and reaches nothing else: not a response, not the diagnostics that a failed
// operation keeps, not a log of any level of the process, and not the log of the HTTP server that carries it.
func TestMaterialIsInNoResponseDiagnosticOrLogOfTheRoute(t *testing.T) {
	logs := captureLogs(t)
	service := &recordingCredentials{}
	route, err := startCredentialRoute(t, "development", service)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var seen []string
	note := func(label string, response devcontract.Response, err error) {
		encoded, _ := json.Marshal(response)
		seen = append(seen, label+": "+string(encoded))
		if err != nil {
			seen = append(seen, label+" error: "+err.Error())
		}
	}
	material := CredentialMaterial{"token": materialCanary}
	for _, call := range []struct {
		operation string
		params    any
	}{
		{"credentials.create", CredentialCreateParams{Type: "t", Label: "l", Material: material}},
		{"credentials.replace", CredentialReplaceParams{CredentialID: "c1", Material: material}},
		{"credentials.create", map[string]any{"pluginID": "p", "type": "t", "label": "l", "material": material, "extra": true}},
		{"credentials.replace", map[string]any{"pluginID": "p", "credentialID": "c1", "material": map[string]any{"token": []string{materialCanary}}}},
	} {
		accepted, callErr := route.client.Call(ctx, call.operation, call.params)
		note(call.operation, accepted, callErr)
		if accepted.OperationID != "" {
			done, waitErr := route.client.Wait(ctx, accepted.OperationID, 2*time.Second)
			note(call.operation+" done", done, waitErr)
		}
	}
	service.mu.Lock()
	service.failure = &CredentialError{Code: "CREDENTIAL_FIELD_MISSING", Message: `The field "token" is required. Enter a value for it.`}
	service.mu.Unlock()
	for _, call := range []struct {
		operation string
		params    any
	}{
		{"credentials.create", CredentialCreateParams{Type: "t", Label: "l", Material: material}},
		{"credentials.replace", CredentialReplaceParams{CredentialID: "c1", Material: material}},
	} {
		accepted, callErr := route.client.Call(ctx, call.operation, call.params)
		note(call.operation, accepted, callErr)
		done, waitErr := route.client.Wait(ctx, accepted.OperationID, 2*time.Second)
		note(call.operation+" done", done, waitErr)
		kept, getErr := route.client.Call(ctx, "operation.get", OperationParams{OperationID: accepted.OperationID, IncludeOutput: true})
		note(call.operation+" diagnostics", kept, getErr)
	}
	for _, shown := range append(seen, logs.String()) {
		if strings.Contains(shown, materialCanary) {
			t.Fatalf("the material is shown: %s", shown)
		}
	}
	// The scan is only worth anything if the material did arrive, and arrived whole.
	for _, key := range []string{"create", "replace"} {
		var got CredentialMaterial
		switch params := service.asked(key).(type) {
		case CredentialCreateParams:
			got = params.Material
		case CredentialReplaceParams:
			got = params.Material
		}
		if got["token"] != materialCanary || len(got) != 1 {
			t.Fatalf("the service did not receive the material of %s", key)
		}
		if shown := fmt.Sprintf("%v %+v %#v", service.asked(key), service.asked(key), service.asked(key)); strings.Contains(shown, materialCanary) {
			t.Fatalf("a rendering of what the service received shows the material: %s", shown)
		}
	}
}

// Development control starts only for a development instance. A production instance gets no listener, no token, no discovery and no
// route, whatever adapters it is given, so that nothing reaches the credential service that way.
func TestControlDoesNotStartForAnInstanceThatIsNotADevelopmentInstance(t *testing.T) {
	before := ownservers.Addresses()
	service := &recordingCredentials{}
	route, err := startCredentialRoute(t, "production", service)
	if err == nil || devcontract.ExitCode(err) != 2 || route.server != nil {
		t.Fatalf("a production instance started control: %+v %v", route, err)
	}
	var refusal *devcontract.Error
	if !errors.As(err, &refusal) || refusal.Code != "invalid_configuration" {
		t.Fatalf("refusal %v", err)
	}
	if _, readErr := route.discovery.Read(context.Background(), testWorkspace, "credential-generation"); !errors.Is(readErr, os.ErrNotExist) {
		t.Fatalf("a refused start published a discovery: %v", readErr)
	}
	if !slices.Equal(before, ownservers.Addresses()) || service.calls() != 0 {
		t.Fatalf("a refused start left a listener, or reached the service: %v", ownservers.Addresses())
	}
}
