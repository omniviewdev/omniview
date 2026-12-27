package devworkspace

import (
	"context"
	"encoding/json"
	"time"

	"github.com/omniviewdev/omniview/backend/extensiondiagnostics"
	"github.com/omniviewdev/omniview/internal/devcontrol"
)

const (
	documentTimeoutMS     = 250
	documentProbeTimeout  = 2 * time.Second
	documentUnobserved    = "unobserved"
	workspaceDocumentRole = "workspace"
	pluginTimeoutFailure  = "timeout"
)

// DocumentObservation reports the mounted diagnostics bridge's own plugin
// service, not a claim that a specific backend artifact rendered successfully.
type DocumentObservation struct {
	Window        string                   `json:"window"`
	Generation    string                   `json:"generation"`
	Shell         string                   `json:"shell"`
	Role          string                   `json:"role"`
	TimeOrigin    float64                  `json:"timeOrigin"`
	MarkerMounted *bool                    `json:"markerMounted,omitempty"`
	RegisteredAt  time.Time                `json:"registeredAt"`
	CapturedAt    time.Time                `json:"capturedAt"`
	Plugins       map[string]PluginUIState `json:"plugins"`
	FailedStage   string                   `json:"failedStage,omitempty"`
}

type PluginUIState struct {
	Phase       string `json:"phase"`
	LoadedAt    int64  `json:"loadedAt,omitempty"`
	Generation  string `json:"generation,omitempty"`
	FailureKind string `json:"failureKind,omitempty"`
}

// documentShell is what a document of the window names itself.
const documentShell = "next"

// InspectUI is explicitly requested by a human or tool. Startup, status polling
// and the Vite health endpoint must never wait for a document to respond.
func (m *Manager) InspectUI(ctx context.Context, name string) (Status, error) {
	status, err := m.Status(ctx, name)
	if err != nil {
		return status, err
	}
	m.observeUI(ctx, &status, "")
	if len(status.Health.Documents) > 0 {
		current, statusErr := m.status(ctx, name)
		if statusErr != nil || !sameDocumentTarget(status, current) {
			status.Health.UI, status.Health.Documents = documentUnobserved, nil
			return status, statusErr
		}
	}
	return status, ctx.Err()
}

// The host may be replaced without changing workspace generation. The same
// host may also release another build while the documents are responding.
func sameDocumentTarget(before, after Status) bool {
	return before.observedOwner != nil && after.observedOwner != nil && *before.observedOwner == *after.observedOwner &&
		before.Generation != "" && before.Generation == after.Generation && before.Manifest.WorkspaceID == after.Manifest.WorkspaceID &&
		before.Instance != nil && after.Instance != nil && before.Instance.Process == after.Instance.Process &&
		before.Instance.InstanceID == after.Instance.InstanceID && before.Services["vite"] == after.Services["vite"] &&
		!before.Health.PublicationHeld && !after.Health.PublicationHeld && before.Health.Publication == after.Health.Publication
}

func (m *Manager) observeUI(ctx context.Context, status *Status, marker string) {
	status.Health.UI, status.Health.Documents = documentUnobserved, nil
	if status.observedOwner == nil || status.Instance == nil || status.Health.PublicationHeld {
		return
	}
	probe, cancel := context.WithTimeout(ctx, documentProbeTimeout)
	defer cancel()
	client, host, connectErr := ConnectWorkspaceControl(probe, status.Workspace, m.options.Home, status.Generation)
	if connectErr != nil {
		return
	}
	defer client.Close()
	if host.Process != status.Instance.Process || host.InstanceID != status.Instance.InstanceID {
		return
	}
	var documents []DocumentObservation
	// Reserve time for the final lease check even if several tabs are suspended.
	deadline, _ := probe.Deadline()
	capture, stopCapture := context.WithDeadline(probe, deadline.Add(-250*time.Millisecond))
	defer stopCapture()
	for _, entry := range documentWindows(probe, client, status) {
		if capture.Err() != nil || entry.WindowName == "" || entry.RegisteredAt.IsZero() {
			break
		}
		response, err := client.Call(capture, "documents.inspect", devcontrol.ExtensionParams{
			WindowName: entry.WindowName, TimeoutMS: documentTimeoutMS, Options: extensiondiagnostics.Options{Query: marker, IncludeSensitive: false, PluginID: "", PointID: "", IssuesOnly: false, ResourceKey: ""},
		})
		if err != nil {
			continue
		}
		if document, ok := observedDocument(entry, response.Result, status); ok &&
			(marker != "") == (document.MarkerMounted != nil) {
			documents = append(documents, document)
		}
	}
	if len(documents) == 0 {
		return
	}
	// A document can disconnect or be replaced during another tab's capture.
	// Never retain acknowledgements across a registration or host replacement.
	live := documentWindows(probe, client, status)
	if probe.Err() != nil {
		return
	}
	status.Health.Documents = currentDocuments(documents, live)
	if len(status.Health.Documents) != 0 {
		status.Health.UI = "document-observed"
	}
}

func documentWindows(probe context.Context, client *devcontrol.Client, status *Status) []extensiondiagnostics.RuntimeInfo {
	response, err := client.Call(probe, "documents.windows", devcontrol.EmptyParams{})
	if response.Error != nil && response.Error.Code == "unknown_operation" {
		status.Health.UI = "unsupported"
	}
	var entries []extensiondiagnostics.RuntimeInfo
	if err != nil || json.Unmarshal(response.Result, &entries) != nil || len(entries) > extensiondiagnostics.MaxRuntimes {
		return nil
	}
	return entries
}

func currentDocuments(documents []DocumentObservation, live []extensiondiagnostics.RuntimeInfo) []DocumentObservation {
	current := documents[:0]
	for _, document := range documents {
		for _, entry := range live {
			if entry.WindowName == document.Window && entry.RegisteredAt.Equal(document.RegisteredAt) {
				current = append(current, document)
				break
			}
		}
	}
	return current
}

func observedPlugin(plugin PluginUIState) (PluginUIState, bool) {
	switch plugin.Phase {
	case "idle", "loading", buildReadyPhase, buildFailurePhase, "retrying", "unloading":
		if plugin.Phase != buildReadyPhase {
			plugin.LoadedAt = 0
		}
		switch plugin.FailureKind {
		case "missing", "incompatible", "broken", pluginTimeoutFailure, "contract", "development", "unloaded":
		default:
			plugin.FailureKind = ""
		}
		if plugin.Phase != buildFailurePhase {
			plugin.FailureKind = ""
		}
		return plugin, true
	}
	var invalid PluginUIState
	return invalid, false
}

func observedDocument(entry extensiondiagnostics.RuntimeInfo, data []byte, status *Status) (DocumentObservation, bool) {
	var invalid DocumentObservation
	w := status.Workspace
	var snapshot struct {
		SchemaVersion int       `json:"schemaVersion"`
		WindowName    string    `json:"windowName"`
		InstanceID    string    `json:"instanceID"`
		Generation    string    `json:"generation"`
		CapturedAt    time.Time `json:"capturedAt"`
		TimeOrigin    float64   `json:"timeOrigin"`
		Shell         string    `json:"shell"`
		Role          string    `json:"role"`
		Inventory     string    `json:"inventory"`
		MarkerMounted *bool     `json:"markerMounted"`
		Plugins       []struct {
			ID string `json:"id"`
			PluginUIState
		} `json:"plugins"`
	}
	if json.Unmarshal(data, &snapshot) != nil || snapshot.SchemaVersion != 1 || snapshot.WindowName != entry.WindowName || snapshot.CapturedAt.IsZero() || snapshot.Plugins == nil {
		return invalid, false
	}
	if snapshot.InstanceID == "" || status.Instance == nil || snapshot.InstanceID != status.Instance.InstanceID ||
		snapshot.Generation == "" || snapshot.Generation != status.Generation || snapshot.Generation != status.Instance.Generation {
		return invalid, false
	}
	if snapshot.TimeOrigin <= 0 || snapshot.Shell != documentShell {
		return invalid, false
	}
	switch snapshot.Role {
	case workspaceDocumentRole, "settings", "panel", "report", "identity-error":
	default:
		return invalid, false
	}
	plugins := make(map[string]PluginUIState, len(w.Manifest.Plugins))
	for _, selection := range w.Manifest.Plugins {
		plugins[selection.ID] = PluginUIState{Phase: documentUnobserved, LoadedAt: 0, Generation: "", FailureKind: ""}
	}
	for _, plugin := range snapshot.Plugins {
		if _, ok := plugins[plugin.ID]; !ok {
			continue
		}
		if state, ok := observedPlugin(plugin.PluginUIState); ok {
			plugins[plugin.ID] = state
		}
	}
	document := DocumentObservation{FailedStage: "",
		Window: entry.WindowName, RegisteredAt: entry.RegisteredAt, CapturedAt: snapshot.CapturedAt, Plugins: plugins,
		Shell: snapshot.Shell, Role: snapshot.Role, TimeOrigin: snapshot.TimeOrigin, MarkerMounted: snapshot.MarkerMounted, Generation: snapshot.Generation,
	}
	if snapshot.Role == "identity-error" {
		document.FailedStage = "window:identity"
		return document, true
	}
	if snapshot.Inventory == "failed" {
		document.FailedStage = "plugin:inventory"
		return document, true
	}
	for _, selected := range w.Manifest.Plugins {
		if plugins[selected.ID].Phase == buildFailurePhase {
			document.FailedStage = "plugin:" + selected.ID + ":ui"
			break
		}
	}
	return document, true
}
