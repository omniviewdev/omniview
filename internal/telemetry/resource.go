package telemetry

import (
	"sync"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"github.com/omniviewdev/omniview/internal/perfemulate"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/machineclass"
)

// machine is the detection and whether `task run:lowend` emulated it.
//
//nolint:gochecknoglobals // one detection per process, shared by the resource and diagnostics
var machine = sync.OnceValues(perfemulate.Detect)

// Machine is this machine's class (plans/06 section 2.2), detected once per process: logical
// CPUs, memory, OS version and power, scored into a perf tier. A development build started by
// `task run:lowend` reports the emulated machine (internal/perfemulate).
func Machine() machineclass.Info {
	info, _ := machine()
	return info
}

// MachineEmulated reports whether Machine is an emulated machine.
func MachineEmulated() bool {
	_, emulated := machine()
	return emulated
}

// machineEmulatedKey marks a resource whose machine class is emulated. It is local-only: a
// telemetry from an emulated run never reaches the fleet's numbers (plans/06 section 2.8).
const machineEmulatedKey = attribute.Key("omniview.machine.emulated")

const (
	clientIDResourceKey = attribute.Key("omniview.client.id")
	maxClientIDLength   = 64
)

// IsValidClientID accepts an optional, bounded identifier safe for telemetry labels.
func IsValidClientID(id string) bool {
	if len(id) > maxClientIDLength {
		return false
	}
	for _, c := range id {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '-', c == '.':
		default:
			return false
		}
	}
	return true
}

func clientIDFromResource(res *resource.Resource) string {
	if res == nil {
		return ""
	}
	value, ok := res.Set().Value(clientIDResourceKey)
	if !ok || value.Type() != attribute.STRING {
		return ""
	}
	return value.AsString()
}

func resourceWithClientID(res *resource.Resource, id string) *resource.Resource {
	attrs := make([]attribute.KeyValue, 0, len(res.Attributes())+1)
	for _, kv := range res.Attributes() {
		if kv.Key != clientIDResourceKey {
			attrs = append(attrs, kv)
		}
	}
	if id != "" {
		attrs = append(attrs, clientIDResourceKey.String(id))
	}
	return resource.NewWithAttributes(res.SchemaURL(), attrs...)
}

// NewResource creates a shared OTel Resource that identifies this Omniview instance and its
// machine class. Its service.instance.id is the process's session id ([identity.SessionID]).
func NewResource(version, gitCommit, buildDate string, isDev bool) (*resource.Resource, error) {
	return resource.Merge(resource.Default(), hostResource(version, gitCommit, buildDate, isDev))
}

// hostResource contains only host-owned build, session and machine-class fields.
// Do not merge installation IDs or OTEL_RESOURCE_ATTRIBUTES into local metric segments.
func hostResource(version, gitCommit, buildDate string, isDev bool, extra ...attribute.KeyValue) *resource.Resource {
	attrs := []attribute.KeyValue{
		semconv.ServiceName("omniview"),
		semconv.ServiceVersion(version),
		attribute.String("omniview.git_commit", gitCommit),
		attribute.String("omniview.build_date", buildDate),
		attribute.Bool("omniview.development", isDev),
		attribute.String("service.instance.id", identity.SessionID()),
	}
	// os.type, os.version, host.arch, the CPU and memory classes, the perf tier and the
	// webview engine.
	attrs = append(attrs, Machine().Attributes()...)
	if MachineEmulated() {
		attrs = append(attrs, machineEmulatedKey.Bool(true))
	}
	return resource.NewWithAttributes(semconv.SchemaURL, append(attrs, extra...)...)
}
