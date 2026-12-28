//go:build devcontrol

package devcontrol

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/backend/extensiondiagnostics"
	"github.com/omniviewdev/omniview/internal/devcontract"
)

type documentQueryFunc func(ctx context.Context, window, query string) (json.RawMessage, error)

func (f documentQueryFunc) Query(ctx context.Context, window, query string) (json.RawMessage, error) {
	return f(ctx, window, query)
}

func (f documentQueryFunc) Windows(context.Context) ([]extensiondiagnostics.RuntimeInfo, error) {
	return []extensiondiagnostics.RuntimeInfo{{WindowName: "browser-3"}}, nil
}

func TestDocumentsUnavailableAndCancellation(t *testing.T) {
	s, _, _ := fixtureServer(t)
	for _, operation := range []string{"documents.windows", "documents.inspect"} {
		var params any = EmptyParams{}
		if operation == "documents.inspect" {
			params = DocumentParams{WindowName: "browser-3"}
		}
		response := send(t, s, operation, params, nil)
		if response.Error == nil || response.Error.Code != "document_unavailable" {
			t.Fatalf("%s without a window: %+v", operation, response)
		}
	}
	s.adapters.Documents = documentQueryFunc(func(ctx context.Context, _, _ string) (json.RawMessage, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	response := send(t, s, "documents.inspect", map[string]any{"windowName": "browser-3", "timeoutMS": 1}, nil)
	if response.Error == nil || response.Error.Code != "timeout" {
		t.Fatalf("timeout: %+v", response)
	}
	s.cancel()
	response = send(t, s, "documents.inspect", map[string]any{"windowName": "browser-3"}, nil)
	if response.Status != "failed" {
		t.Fatalf("host shutdown did not cancel query: %+v", response)
	}
}

func TestDocumentDispatchRequiresExactWindowAndBoundedMarker(t *testing.T) {
	s, _, _ := fixtureServer(t)
	broker := extensiondiagnostics.NewBroker()
	defer broker.Close()
	s.adapters.Documents = broker
	broker.Start(func(r extensiondiagnostics.Request) error {
		if r.Operation != "document" || r.WindowName != "browser-9" || r.Options.Query != "probe" {
			t.Fatalf("wrong request: %+v", r)
		}
		return broker.Respond(r.RequestID, r.WindowName, `{"schemaVersion":1,"windowName":"browser-9","capturedAt":"2026-12-20T12:00:00Z","markerMounted":false}`, "")
	})
	registration, err := broker.RegisterRuntime("browser-9", nil)
	if err != nil {
		t.Fatal(err)
	}
	params := map[string]any{"windowName": "browser-9", "query": "probe"}
	response := send(t, s, "documents.inspect", params, nil)
	if response.Status != "succeeded" || !strings.Contains(string(response.Result), `"markerMounted":false`) {
		t.Fatalf("missing negative acknowledgement: %+v", response)
	}
	for _, invalid := range []map[string]any{
		{}, {"windowName": "main", "includeSensitive": true}, {"windowName": "browser-9", "query": strings.Repeat("a", 513)},
		{"windowName": "browser-9", "timeoutMS": -1}, {"windowName": "browser-9", "timeoutMS": 30001},
	} {
		response = send(t, s, "documents.inspect", invalid, nil)
		if response.Error == nil || response.Error.Code != "invalid_params" {
			t.Fatalf("invalid document request accepted: %+v", response)
		}
	}
	broker.UnregisterRuntime("browser-9", registration.Token)
	response = send(t, s, "documents.windows", EmptyParams{}, nil)
	if response.Status != "succeeded" || string(response.Result) != "[]" {
		t.Fatalf("disconnected document reported: %+v", response)
	}
}

func TestDocumentWindowsAuthenticatedDiscovery(t *testing.T) {
	s, _, _ := fixtureServer(t)
	s.adapters.Documents = documentQueryFunc(nil)
	response := send(t, s, "documents.windows", EmptyParams{}, nil)
	var windows []extensiondiagnostics.RuntimeInfo
	if response.Status != "succeeded" || json.Unmarshal(response.Result, &windows) != nil || len(windows) != 1 || windows[0].WindowName != "browser-3" {
		t.Fatalf("runtime discovery: %+v", response)
	}
	response = send(t, s, "documents.windows", map[string]any{"script": "eval"}, nil)
	if response.Error == nil || response.Error.Code != "invalid_params" {
		t.Fatalf("discovery accepted arbitrary parameters: %+v", response)
	}
	response = send(t, s, "documents.windows", EmptyParams{}, func(request *http.Request, _ *devcontract.Request) {
		request.Header.Set("Authorization", "Bearer wrong")
	})
	if response.Error == nil || response.Error.Code != "unauthorized" {
		t.Fatalf("unauthorized runtime discovery: %+v", response)
	}
}
