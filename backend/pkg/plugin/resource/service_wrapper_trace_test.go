package resource

import (
	"context"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// getSpy records the ctx the wrapper hands the controller's Get.
type getSpy struct {
	Controller

	got context.Context
}

func (s *getSpy) Get(ctx context.Context, _ string, _ HostGetRequest) (viewdata.HostRecord, error) {
	s.got = ctx
	return viewdata.HostRecord{Record: resourcev2.Record{Body: resourcev2.Value{Kind: "null"}}}, nil
}

// Plan 04 §2.2: a bound resource method's ctx carries the binding.handle span the bindingtrace
// middleware put in the runtime request's context (Wails passes the request context to a bound
// method whose first parameter is a context.Context). The wrapper's realm scoping must keep it,
// so the controller's spans and its plugin gRPC call are children of the page's binding.call.
func TestServiceWrapperKeepsTheBindingSpan(t *testing.T) {
	tp := sdktrace.NewTracerProvider()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	ctx, span := tp.Tracer("test").Start(context.Background(), "binding.handle")
	defer span.End()

	for name, realm := range map[string]invocation.ContextScope{
		"no realm":   nil,
		"host realm": invocation.NewScope(invocation.KindHost),
	} {
		spy := &getSpy{Controller: nil, got: nil}
		w := &ServiceWrapper{Ctrl: spy, Realm: realm, MutationWindows: invocation.AuthenticatedWindows{}}
		var req HostGetRequest
		if _, err := w.Get(ctx, "plugin-a", req); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := trace.SpanContextFromContext(spy.got); got.SpanID() != span.SpanContext().SpanID() {
			t.Fatalf("%s: controller ctx carries span %v, want binding.handle %v", name, got.SpanID(), span.SpanContext().SpanID())
		}
	}
}
