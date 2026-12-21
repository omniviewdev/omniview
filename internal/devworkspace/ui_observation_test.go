package devworkspace

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/extensiondiagnostics"
	"github.com/omniviewdev/omniview/internal/devcontract"
)

func TestObservedDocumentSeparatesImportFailureFromMissingAndUnselectedPlugins(t *testing.T) {
	t.Parallel()
	status := Status{Generation: "g", Instance: &devcontract.InstanceDescriptor{Generation: "g", InstanceID: "host"}}
	status.Manifest.Plugins = []devcontract.Plugin{{ID: "visible"}, {ID: "broken"}, {ID: "missing"}}
	entry := extensiondiagnostics.RuntimeInfo{WindowName: "browser-2", RegisteredAt: time.Unix(1, 0)}
	data := []byte(`{"schemaVersion":1,"shell":"current","role":"workspace","instanceID":"host","generation":"g","timeOrigin":123,"capturedAt":"2026-12-20T12:00:00Z","windowName":"browser-2","plugins":[{"id":"visible","phase":"ready","loadedAt":123},{"id":"broken","phase":"error","error":"private exception"},{"id":"other","phase":"ready"}]}`)
	doc, ok := observedDocument(entry, data, &status)
	if !ok || doc.FailedStage != "plugin:broken:ui" || doc.Plugins["visible"].LoadedAt != 123 || doc.Plugins["broken"].Phase != "error" || doc.Plugins["missing"].Phase != "unobserved" {
		t.Fatalf("document phases lost: %+v", doc)
	}
	encoded, err := json.Marshal(doc)
	if err != nil || strings.Contains(string(encoded), "private exception") || strings.Contains(string(encoded), "other") {
		t.Fatalf("diagnostic details escaped selected observations: %s, %v", encoded, err)
	}
	reloaded := entry
	reloaded.RegisteredAt = entry.RegisteredAt.Add(time.Millisecond)
	if len(currentDocuments([]DocumentObservation{doc}, []extensiondiagnostics.RuntimeInfo{reloaded})) != 0 {
		t.Fatal("reloaded document retained stale acknowledgements")
	}
	if len(currentDocuments([]DocumentObservation{doc}, nil)) != 0 {
		t.Fatal("disconnected document retained stale acknowledgements")
	}
	entry.WindowName = "browser-3"
	if _, ok := observedDocument(entry, data, &status); ok {
		t.Fatal("other document inherited an import result")
	}
}

func TestObservedDocumentRequiresMatchingBootAndDistinguishesMissingMarker(t *testing.T) {
	t.Parallel()
	status := Status{Generation: "g", Instance: &devcontract.InstanceDescriptor{Generation: "g", InstanceID: "host"}}
	status.Manifest.Plugins = []devcontract.Plugin{{ID: "broken"}}
	entry := extensiondiagnostics.RuntimeInfo{WindowName: "main", RegisteredAt: time.Unix(1, 0)}
	data := []byte(`{"schemaVersion":1,"shell":"next","role":"workspace","instanceID":"host","generation":"g","timeOrigin":123,"capturedAt":"2026-12-20T12:00:00Z","windowName":"main","markerMounted":false,"plugins":[{"id":"broken","phase":"error","generation":"p2","failureKind":"missing","loadedAt":20}]}`)
	doc, ok := observedDocument(entry, data, &status)
	if !ok || doc.MarkerMounted == nil || *doc.MarkerMounted || doc.FailedStage != "plugin:broken:ui" ||
		doc.Plugins["broken"] != (PluginUIState{Phase: "error", Generation: "p2", FailureKind: "missing"}) {
		t.Fatalf("native failed import or negative marker lost: %+v", doc)
	}
	for _, field := range []string{`"generation":"g"`, `"instanceID":"host"`, `"timeOrigin":123`} {
		changed := strings.Replace(string(data), field, `"old":true`, 1)
		if _, ok := observedDocument(entry, []byte(changed), &status); ok {
			t.Fatalf("accepted document without matching %s", field)
		}
	}
}

func TestDocumentCaptureRejectsHostAndPublicationReplacement(t *testing.T) {
	t.Parallel()
	status := Status{Generation: "g", observedOwner: &devcontract.ProcessIdentity{PID: 11}, Instance: &devcontract.InstanceDescriptor{InstanceID: "a"}}
	if !sameDocumentTarget(status, status) {
		t.Fatal("unchanged host rejected")
	}
	for _, change := range []func(*Status){
		func(s *Status) { s.observedOwner = &devcontract.ProcessIdentity{PID: 12} },
		func(s *Status) { s.Generation = "new" },
		func(s *Status) { s.Instance = &devcontract.InstanceDescriptor{InstanceID: "b"} },
		func(s *Status) { s.Health.PublicationHeld = true },
		func(s *Status) { s.Health.Publication++ },
		func(s *Status) { s.Services = map[string]ServiceStatus{"vite": {Ready: true}} },
	} {
		after := status
		change(&after)
		if sameDocumentTarget(status, after) {
			t.Fatalf("accepted changed document target: %+v", after)
		}
	}
}
