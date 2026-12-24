package signals

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
)

// tracerName is the scope of the hub's spans.
const tracerName = "omniview.signals"

// startOp starts a span of the hub's operation and returns the finisher that records its outcome (success, canceled or failure) and a bounded classification of the
// error, as [telemetryutil.StartOp] does. Call it as "defer end(&err)" with a named error result. The tracer is asked of the global provider at each call, so a provider
// that is set after the hub is built is the one it uses. An attribute is a plugin id, a connection id or a count, never text of a provider.
func startOp(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, func(*error)) {
	return telemetryutil.StartOp(ctx, otel.Tracer(tracerName), name, attrs...)
}
