package activity

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

type activityTestWindow struct {
	application.Window
	id uint
}

func (w activityTestWindow) ID() uint {
	return w.id
}

func frontendCaller(id uint) context.Context {
	return context.WithValue(context.Background(), application.WindowKey, activityTestWindow{id: id})
}

func TestFrontendRequiresNativeCallerAndOwnCapability(t *testing.T) {
	service, _ := testService(t)
	frontend := &FrontendService{Service: service, Realm: invocation.NewScope(invocation.KindWindow)}
	if _, err := frontend.Subscribe(context.Background()); err == nil {
		t.Fatal("caller without native window admitted")
	}
	first := frontendCaller(1)
	session, err := frontend.Subscribe(first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := frontend.BeginTask(frontendCaller(2), session.ID, encodeActivitySpec(t, taskSpec("spoof"))); err == nil {
		t.Fatal("another webview used producer capability")
	}
	request := taskSpec("spoof")
	request.Source = &sdk.Source{PluginID: "alpha"}
	if _, err := frontend.BeginTask(first, session.ID, encodeActivitySpec(t, request)); err == nil {
		t.Fatal("frontend claimed plugin provenance")
	}
}

func TestFrontendRejectsCancellationAndTypedTaskData(t *testing.T) {
	service, _ := testService(t)
	frontend := &FrontendService{Service: service, Realm: invocation.NewScope(invocation.KindWindow)}
	caller := frontendCaller(1)
	session, subscribeErr := frontend.Subscribe(caller)
	if subscribeErr != nil {
		t.Fatal(subscribeErr)
	}
	if _, err := frontend.BeginTask(caller, session.ID, `{"presentation":{"title":"work"},"cancellation":"stop"}`); err == nil {
		t.Fatal("frontend began cancellable producer work")
	}
	task, err := frontend.BeginTask(caller, session.ID, encodeActivitySpec(t, taskSpec("work")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = frontend.ReportTask(caller, session.ID, `{"id":"`+task.ID+`","presentation":{"title":"work"},"data":{"kind":"string","value":"untrusted"}}`); err == nil {
		t.Fatal("frontend stored typed progress")
	}
	if _, err = frontend.FinishTask(caller, session.ID, `{"id":"`+task.ID+`","state":"succeeded","data":{"kind":"string","value":"untrusted"}}`); err == nil {
		t.Fatal("frontend stored a typed result")
	}
	if service.Snapshot().Revision != task.Revision {
		t.Fatal("unsupported frontend reports changed activity")
	}
}

func TestFrontendLeaseDoesNotCrossDocumentsOrOwnNativeWork(t *testing.T) {
	service, _ := testService(t)
	frontend := &FrontendService{Service: service, Realm: invocation.NewScope(invocation.KindWindow)}
	caller := frontendCaller(1)
	oldDocument, err := frontend.Subscribe(caller)
	if err != nil {
		t.Fatal(err)
	}
	liveDocument, err := frontend.Subscribe(caller)
	if err != nil {
		t.Fatal(err)
	}
	lostTask, err := frontend.BeginTask(caller, oldDocument.ID, encodeActivitySpec(t, taskSpec("lost document")))
	if err != nil {
		t.Fatal(err)
	}
	liveTask, err := frontend.BeginTask(caller, liveDocument.ID, encodeActivitySpec(t, taskSpec("live document")))
	if err != nil {
		t.Fatal(err)
	}
	nativeTask, err := service.BeginOwnedTask("native:alpha", taskSpec("native work"), nil)
	if err != nil {
		t.Fatal(err)
	}
	frontend.mu.Lock()
	oldSession := frontend.sessions[oldDocument.ID]
	oldSession.lastHeartbeat = time.Now().Add(-2 * frontendProducerLease)
	frontend.sessions[oldDocument.ID] = oldSession
	frontend.mu.Unlock()
	if err := frontend.Heartbeat(caller, liveDocument.ID); err != nil {
		t.Fatal(err)
	}
	frontend.expireProducerSessions(time.Now())
	records := make(map[string]sdk.Record)
	for _, record := range service.Snapshot().Records {
		records[record.ID] = record.Record
	}
	if task := records[lostTask.ID].Task; task.State != "unknown" || task.UnknownReason != "observation-lost" {
		t.Fatal("live document renewed lost document producer")
	}
	if !active(records[liveTask.ID]) || !active(records[nativeTask.ID]) {
		t.Fatal("document lease retired another producer")
	}
	if err := frontend.Heartbeat(caller, oldDocument.ID); err == nil {
		t.Fatal("expired capability resurrected producer")
	}
}

func TestUnsubscribeDoesNotFinishReportOnlyTask(t *testing.T) {
	service, _ := testService(t)
	frontend := &FrontendService{Service: service, Realm: invocation.NewScope(invocation.KindWindow)}
	caller := frontendCaller(1)
	session, err := frontend.Subscribe(caller)
	if err != nil {
		t.Fatal(err)
	}
	record, err := frontend.BeginTask(caller, session.ID, encodeActivitySpec(t, taskSpec("observed work")))
	if err != nil {
		t.Fatal(err)
	}
	if err := frontend.Unsubscribe(caller, session.ID); err != nil {
		t.Fatal(err)
	}
	if err := frontend.Heartbeat(caller, session.ID); err != nil {
		t.Fatal(err)
	}
	if !active(service.Snapshot().Records[0].Record) {
		t.Fatal("view teardown finished producer task", record.ID)
	}
}

func encodeActivitySpec(t *testing.T, spec sdk.Spec) string {
	t.Helper()
	data, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestFrontendCapabilityNeverEntersPersistedOwner(t *testing.T) {
	service, root := testService(t)
	frontend := &FrontendService{Service: service, Realm: invocation.NewScope(invocation.KindWindow)}
	caller := frontendCaller(1)
	session, err := frontend.Subscribe(caller)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := frontend.BeginTask(caller, session.ID, encodeActivitySpec(t, taskSpec("work"))); err != nil {
		t.Fatal(err)
	}
	data, err := root.ReadFile("activity-history.json")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(session.ID)) {
		t.Fatal("live producer capability leaked into persisted history")
	}
}

type activityOtherKindWindow struct{ activityTestWindow }

func TestFrontendCapabilityIsBoundToWindowKindAndID(t *testing.T) {
	service, _ := testService(t)
	frontend := &FrontendService{Service: service, Realm: invocation.NewScope(invocation.KindWindow)}
	native := frontendCaller(1)
	other := context.WithValue(context.Background(), application.WindowKey, activityOtherKindWindow{activityTestWindow{id: 1}})
	session, err := frontend.Subscribe(native)
	if err != nil {
		t.Fatal(err)
	}
	for name, call := range map[string]func(context.Context) error{
		"heartbeat":   func(ctx context.Context) error { return frontend.Heartbeat(ctx, session.ID) },
		"attach":      func(ctx context.Context) error { _, err := frontend.Attach(ctx, session.ID); return err },
		"unsubscribe": func(ctx context.Context) error { return frontend.Unsubscribe(ctx, session.ID) },
	} {
		if err := call(other); err == nil {
			t.Fatalf("%s admitted a different window kind with the same ID", name)
		}
	}
	if err := frontend.Heartbeat(native, session.ID); err != nil {
		t.Fatalf("issuing window rejected: %v", err)
	}
	if _, err := frontend.Attach(native, session.ID); err != nil {
		t.Fatalf("issuing window attach rejected: %v", err)
	}
	if err := frontend.Unsubscribe(native, session.ID); err != nil {
		t.Fatalf("issuing window unsubscribe rejected: %v", err)
	}
}

// A server-mode page is one caller whichever window Wails resolved its call to: it makes a window for each connection of the page's events
// socket, and resolves a call that arrives before the socket is registered, or while it is down, to the first native window. A session
// issued to the document stays valid for the document through all of them, and for nothing else.
func TestFrontendSessionStaysWithItsDocumentAcrossWindows(t *testing.T) {
	service, _ := testService(t)
	frontend := &FrontendService{Service: service, Realm: invocation.NewScope(invocation.KindWindow)}
	document := func(window uint, page string) context.Context {
		return invocation.WithPage(frontendCaller(window), page)
	}
	session, err := frontend.Subscribe(document(1, "page"))
	if err != nil {
		t.Fatal(err)
	}
	uses := map[string]func(context.Context) error{
		"heartbeat": func(ctx context.Context) error { return frontend.Heartbeat(ctx, session.ID) },
		"attach":    func(ctx context.Context) error { _, attachErr := frontend.Attach(ctx, session.ID); return attachErr },
		"report": func(ctx context.Context) error {
			_, reportErr := frontend.BeginTask(ctx, session.ID, encodeActivitySpec(t, taskSpec("report")))
			return reportErr
		},
	}
	for name, use := range uses {
		for _, window := range []uint{1, 7, 9} {
			if useErr := use(document(window, "page")); useErr != nil {
				t.Fatalf("%s of the document through window %d: %v", name, window, useErr)
			}
		}
		if useErr := use(document(7, "another")); useErr == nil {
			t.Fatalf("%s admitted another document", name)
		}
		if useErr := use(frontendCaller(7)); useErr == nil {
			t.Fatalf("%s admitted a call that names no document through the window of this one", name)
		}
	}
	if unsubscribeErr := frontend.Unsubscribe(document(9, "page"), session.ID); unsubscribeErr != nil {
		t.Fatalf("the document's unsubscribe through its new window: %v", unsubscribeErr)
	}
}
