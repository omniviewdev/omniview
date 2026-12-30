package telemetryutil

import (
	"strings"

	"go.opentelemetry.io/otel/attribute"
)

// Span attribute keys that stand in for identifiers. Spans leave the machine when
// traces are exported, and nothing between a span and the exporter filters local-class
// attributes yet, so a raw connection id (a kubeconfig context, a cluster or account
// name), a resource id, a namespace or a request path never goes on a span. These
// attributes say what kind of thing an operation touched, never which one.
const (
	// AttrConnectionPresent is true when the operation was scoped to a connection.
	AttrConnectionPresent = "omniview.connection.present"
	// AttrResourceKindClass is the bounded class of the resource type (see KindClass).
	AttrResourceKindClass = "omniview.resource.kind_class"
)

// Values of AttrResourceKindClass.
const (
	KindClassCore  = "core"
	KindClassApps  = "apps"
	KindClassBatch = "batch"
	KindClassK8s   = "k8s"
	KindClassCRD   = "crd"
	KindClassOther = "other"
)

// ConnectionID is the span attribute for a connection. It is the one place that
// decides what a span says about a connection, and it says only whether there was
// one: the id names the user's cluster, context or account, so it is local data and
// stays in the local logs. When a pseudonymous reference (omniview.connection.ref)
// can be derived before export, this is where it goes.
func ConnectionID(id string) attribute.KeyValue {
	return attribute.Bool(AttrConnectionPresent, id != "")
}

// KindClass is the span attribute for a resource type key such as "core::v1::Pod" or
// "apps::v1::Deployment". It keeps the group's class (core, apps, batch, a *.k8s.io
// group, any other dotted group as crd) and drops the kind, which for a custom
// resource can name the user's company or product.
func KindClass(resourceKey string) attribute.KeyValue {
	return attribute.String(AttrResourceKindClass, kindClass(resourceKey))
}

func kindClass(resourceKey string) string {
	group, _, found := strings.Cut(resourceKey, "::")
	if !found {
		return KindClassOther
	}
	switch {
	case group == "core":
		return KindClassCore
	case group == "apps":
		return KindClassApps
	case group == "batch":
		return KindClassBatch
	case strings.HasSuffix(group, ".k8s.io"):
		return KindClassK8s
	case strings.Contains(group, "."):
		return KindClassCRD
	default:
		return KindClassOther
	}
}
