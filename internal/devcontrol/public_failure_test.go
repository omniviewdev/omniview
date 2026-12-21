//go:build devcontrol

package devcontrol

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/backend/extensiondiagnostics"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/internal/devcontract"
)

func TestAuthenticatedInspectionReportsHostBuildNotCallerEnvironment(t *testing.T) {
	s, _, _ := fixtureServer(t)
	s.adapters.Inspect = func(context.Context) (devcontract.InstanceDescriptor, error) {
		return devcontract.InstanceDescriptor{WorkspaceID: testWorkspace, Commit: "host-revision"}, nil
	}
	wantUI, otherUI := "current", "next"
	if nextShell {
		wantUI, otherUI = otherUI, wantUI
	}
	t.Setenv("OMNIVIEW_UI", otherUI)
	response := send(t, s, "instance.inspect", EmptyParams{}, nil)
	var inspection InstanceInspection
	if json.Unmarshal(response.Result, &inspection) != nil || inspection.WorkspaceID != testWorkspace || inspection.Commit != "host-revision" || inspection.HostUI != wantUI || (inspection.HostMode != "native" && inspection.HostMode != "browser") {
		t.Fatalf("wrong host provenance: %s", response.Result)
	}
}

func TestBulkSettingsReportsOnlyRejectedIdentifiersBeforeCommit(t *testing.T) {
	s, provider, _ := fixtureServer(t)
	values := map[string]any{"limits.count": 8, "limits.z": "PRIVATE_VALUE", "limits.a": 42, "token=PRIVATE_KEY": true}
	accepted := send(t, s, "settings.bulk", map[string]any{"scope": "host", "values": values}, nil)
	failed := waitOperation(t, s, accepted)
	retained := send(t, s, "operation.get", OperationParams{OperationID: accepted.OperationID}, nil)
	if failed.Error == nil || failed.Error.Code != "setting_not_found" || !reflect.DeepEqual(failed.Error, retained.Error) || failed.Error.Details["rejectedCount"] != float64(3) || !reflect.DeepEqual(failed.Error.Details["rejectedIDs"], []any{"limits.a", "limits.z"}) {
		t.Fatalf("rejected IDs: %+v, retained: %+v", failed.Error, retained.Error)
	}
	data, _ := json.Marshal(failed)
	if strings.Contains(string(data), "PRIVATE_") || strings.Contains(string(data), "unsafe-output") || !strings.Contains(failed.Error.Message, "limits.a, limits.z") {
		t.Fatalf("unsafe or incomplete rejection: %s", data)
	}
	if count, err := provider.GetInt("limits.count"); err != nil || count != 3 {
		t.Fatalf("partial commit: %d %v", count, err)
	}
}

func TestSelectionRefusalsSurviveInstallWrapperAndRetention(t *testing.T) {
	s, _, _ := fixtureServer(t)
	for _, tc := range []struct {
		reason devcontract.PluginSelectionReason
		code   string
		hint   string
		exit   int
	}{
		{devcontract.PluginNotSelected, "plugin_not_selected", "workspace edit --add-plugin", 5},
		{devcontract.PluginSourceMismatch, "source_mismatch", "workspace inspect", 5},
		{devcontract.PluginInstalledMode, "installed_mode", "separate consumer workspace", 4},
	} {
		cause := &devcontract.PluginSelectionError{ID: "selected-plugin", Reason: tc.reason}
		err := apperror.Wrap(cause, apperror.TypePluginInstallFailed, 500, "PRIVATE_DIAGNOSTIC")
		accepted := s.accept(devcontract.Request{RequestID: "link"}, func(context.Context) (any, error) { return nil, err })
		failed := waitOperation(t, s, accepted)
		retained := send(t, s, "operation.get", OperationParams{OperationID: accepted.OperationID}, nil)
		if failed.Error == nil || !reflect.DeepEqual(failed.Error, retained.Error) || failed.Error.Details["reason"] != tc.code || failed.Error.Details["pluginID"] != cause.ID || !strings.Contains(failed.Error.Message, tc.hint) || errorExit(failed.Error.Code) != tc.exit {
			t.Fatalf("lost %s: %+v", tc.code, failed.Error)
		}
		data, _ := json.Marshal(retained)
		if strings.Contains(string(data), "PRIVATE_DIAGNOSTIC") || strings.Contains(string(data), "unsafe-output") {
			t.Fatalf("private wrapper exposed: %s", data)
		}
	}
	if got := safeError(errors.New("plugin not found PRIVATE_DIAGNOSTIC")); got.Code != "operation_failed" || got.Exit != 5 || strings.Contains(got.Message, "PRIVATE") {
		t.Fatalf("untyped failure misclassified: %+v", got)
	}
	if got := safeError(apperror.PluginNotFound("fixture")); got.Code != "not_found" || errorExit(got.Code) != 3 {
		t.Fatalf("missing plugin: %+v", got)
	}
}

type emptyExtensionRegistry struct{ extensionQueryFunc }

func (emptyExtensionRegistry) Windows(context.Context) ([]extensiondiagnostics.RuntimeInfo, error) {
	return []extensiondiagnostics.RuntimeInfo{}, nil
}

func TestExtensionsDistinguishEmptyRegistryAndWrongWindow(t *testing.T) {
	s, _, _ := fixtureServer(t)
	miss := extensionQueryFunc(func(context.Context, string, string, extensiondiagnostics.Options) (json.RawMessage, error) {
		return nil, extensiondiagnostics.ErrUnavailable
	})
	s.adapters.Extensions = emptyExtensionRegistry{miss}
	windows := send(t, s, "extensions.windows", EmptyParams{}, nil)
	inspect := send(t, s, "extensions.inspect", EmptyParams{}, nil)
	if nextShell {
		for _, r := range []devcontract.Response{windows, inspect} {
			if r.Error == nil || r.Error.Code != "extensions_unsupported" || !strings.Contains(r.Error.Message, "Problems") {
				t.Fatalf("missing next UI guidance: %+v", r)
			}
		}
	} else if windows.Error != nil || string(windows.Result) != "[]" || inspect.Error == nil || !strings.Contains(inspect.Error.Message, "no current-shell") {
		t.Fatalf("empty registry: %+v %+v", windows, inspect)
	}
	s.adapters.Extensions = miss
	inspect = send(t, s, "extensions.inspect", EmptyParams{}, nil)
	if nextShell {
		if inspect.Error == nil || inspect.Error.Code != "extensions_unsupported" {
			t.Fatalf("document lease cannot provide extension lookup: %+v", inspect)
		}
	} else if inspect.Error == nil || !strings.Contains(inspect.Error.Message, "requested window is not registered") {
		t.Fatalf("wrong window: %+v", inspect)
	}
}
