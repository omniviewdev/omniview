package telemetry

import (
	"math"
	"strings"
	"sync"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/registry"
)

// A plugin page records under plugin.<id>.<name>. The host registry declares none of these
// names; the plugin's manifest does (its telemetry.ui block, validated when the plugin loaded),
// so IngestFrontend checks such a record against the declarations of the loaded plugin it names
// and not against the registry. Plugin records stay in the local store: the upload policy drops
// every span, event and metric name the registry does not declare.

// pluginNamePrefix starts the name of every record a plugin page makes.
const pluginNamePrefix = "plugin."

// pluginUnitDefault is the unit of a plugin metric that declares none.
const pluginUnitDefault = "1"

// pluginDefaultBounds are a plugin histogram's bounds when its manifest gives none, by unit
// (ui-next/telemetry/pluginAttribution.ts DEFAULT_BOUNDS). The page sends the bounds it used and
// the host accepts only these or the declared ones.
//
//nolint:gochecknoglobals // fixed tables, never written
var pluginDefaultBounds = map[string][]float64{
	"ms": {1, 2, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000, 30000},
	"s":  {0.001, 0.002, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30},
	"By": {256, 1024, 4096, 16384, 65536, 262144, 1048576, 4194304, 16777216, 67108864},
	"%":  {1, 5, 10, 25, 50, 75, 90, 95, 99, 100},
	"1":  {1, 2, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000},
}

// pluginAttrDecl is one declared attribute: an enum's members, an int's range, or a bool.
type pluginAttrDecl struct {
	typ      config.UIAttributeType
	values   map[string]struct{}
	min, max int64
}

// pluginDecl is a declared span or event, or the shared part of a declared metric.
type pluginDecl struct {
	attrs map[string]pluginAttrDecl
}

// pluginMetricDecl is a declared metric. bounds are a histogram's, declared or the unit's default.
type pluginMetricDecl struct {
	pluginDecl
	instrument string
	unit       string
	bounds     []float64
}

// pluginDecls is what one loaded plugin declares, by name relative to plugin.<id>.
type pluginDecls struct {
	spans   map[string]*pluginDecl
	events  map[string]*pluginDecl
	metrics map[string]*pluginMetricDecl
}

// compilePluginDecls turns a validated telemetry.ui block into lookup tables. An entry that
// cannot be used (an int attribute without its range) is left out, so recording under it is
// undeclared.
func compilePluginDecls(ui *config.UITelemetrySpec) *pluginDecls {
	d := &pluginDecls{
		spans:   make(map[string]*pluginDecl, len(ui.Spans)),
		events:  make(map[string]*pluginDecl, len(ui.Events)),
		metrics: make(map[string]*pluginMetricDecl, len(ui.Metrics)),
	}
	for i := range ui.Spans {
		if decl, ok := compilePluginAttrs(ui.Spans[i].Attributes); ok {
			d.spans[ui.Spans[i].Name] = decl
		}
	}
	for i := range ui.Events {
		if decl, ok := compilePluginAttrs(ui.Events[i].Attributes); ok {
			d.events[ui.Events[i].Name] = decl
		}
	}
	for i := range ui.Metrics {
		m := &ui.Metrics[i]
		decl, ok := compilePluginAttrs(m.Attributes)
		if !ok {
			continue
		}
		unit := m.Unit
		if unit == "" {
			unit = pluginUnitDefault
		}
		out := &pluginMetricDecl{pluginDecl: *decl, instrument: string(m.Instrument), unit: unit, bounds: nil}
		if m.Instrument == config.UIInstrumentHistogram {
			out.bounds = m.Bounds
			if len(out.bounds) == 0 {
				out.bounds = pluginDefaultBounds[unit]
				if out.bounds == nil {
					// An {annotation} unit counts things, like 1.
					out.bounds = pluginDefaultBounds[pluginUnitDefault]
				}
			}
		}
		d.metrics[m.Name] = out
	}
	return d
}

func compilePluginAttrs(attrs []config.UIAttributeSpec) (*pluginDecl, bool) {
	out := &pluginDecl{attrs: make(map[string]pluginAttrDecl, len(attrs))}
	for i := range attrs {
		a := &attrs[i]
		decl := pluginAttrDecl{typ: a.Type, values: nil, min: 0, max: 0}
		switch a.Type {
		case config.UIAttributeEnum:
			decl.values = make(map[string]struct{}, len(a.Values))
			for _, v := range a.Values {
				decl.values[v] = struct{}{}
			}
		case config.UIAttributeInt:
			if a.Min == nil || a.Max == nil {
				return nil, false
			}
			decl.min, decl.max = *a.Min, *a.Max
		case config.UIAttributeBool:
		default:
			return nil, false
		}
		out.attrs[a.Key] = decl
	}
	return out, true
}

// pluginCache holds the compiled declarations of the plugins the host reports as loaded. An
// entry is valid while the host reports the same block: a reload reads the manifest again and
// reports a new one, and an unload reports none.
type pluginCache struct {
	// source is the host's view of what a running plugin declares; nil when none is wired.
	source func(id string) *config.UITelemetrySpec

	mu      sync.Mutex
	entries map[string]pluginCacheEntry
}

type pluginCacheEntry struct {
	spec  *config.UITelemetrySpec
	decls *pluginDecls
}

// lookup returns what the loaded plugin id declares, or nil when it is not loaded or declares
// nothing.
func (c *pluginCache) lookup(id string) *pluginDecls {
	c.mu.Lock()
	source := c.source
	c.mu.Unlock()
	if source == nil {
		return nil
	}
	spec := source(id)
	c.mu.Lock()
	defer c.mu.Unlock()
	if spec == nil {
		delete(c.entries, id)
		return nil
	}
	if e, ok := c.entries[id]; ok && e.spec == spec {
		return e.decls
	}
	if c.entries == nil {
		c.entries = map[string]pluginCacheEntry{}
	}
	decls := compilePluginDecls(spec)
	c.entries[id] = pluginCacheEntry{spec: spec, decls: decls}
	return decls
}

// WirePluginUITelemetry wires the host's view of what each running plugin's manifest declares
// under telemetry.ui. Until it is set, every plugin.* record is refused as undeclared.
func WirePluginUITelemetry(b *TelemetryBinding, source func(id string) *config.UITelemetrySpec) {
	b.plugins.mu.Lock()
	defer b.plugins.mu.Unlock()
	b.plugins.source = source
	b.plugins.entries = nil
}

// pluginTarget is the declaration a plugin record is checked against.
type pluginTarget struct {
	id   string
	decl *pluginDecl
	// metric is set for a metric record.
	metric *pluginMetricDecl
}

func (in *frontendBatch) loadedDeclarations(id string) *pluginDecls {
	if in.pluginDecls == nil || !frontendIDPattern.MatchString(id) {
		return nil
	}
	if decls, seen := in.pluginSeen[id]; seen {
		return decls
	}
	decls := in.pluginDecls(id)
	if in.pluginSeen == nil {
		in.pluginSeen = map[string]*pluginDecls{}
	}
	in.pluginSeen[id] = decls
	return decls
}

// A page can call the binding directly. Only a running provider's manifest
// can authorize an alias; never infer a category from the native type.
func (in *frontendBatch) declaredSourceKind(r *frontendRecord) bool {
	id, _ := r.Attrs["plugin_id"].(string)
	kind, _ := r.Attrs["omniview.resource.kind"].(string)
	decls := in.loadedDeclarations(id)
	if decls == nil || decls.spans["source_view.sync"] == nil {
		return false
	}
	_, ok := decls.spans["source_view.sync"].attrs["plugin.resource.kind"].values[kind]
	return ok
}

// pluginRecordTarget finds the declaration of a plugin.<id>.<name> record of the given kind in a
// loaded plugin's manifest. The id is the segment after plugin., which has no dot, so no
// two plugins' names collide. ok is false when the id is not loaded or does not declare the name.
func (in *frontendBatch) pluginRecordTarget(sig registry.Signal, name string) (pluginTarget, bool) {
	rest := strings.TrimPrefix(name, pluginNamePrefix)
	id, rel, found := strings.Cut(rest, ".")
	if !found || id == "" || rel == "" || in.pluginDecls == nil {
		return noPluginTarget, false
	}
	decls := in.loadedDeclarations(id)
	if decls == nil {
		return noPluginTarget, false
	}
	switch sig {
	case registry.SignalSpan:
		if d := decls.spans[rel]; d != nil {
			return pluginTarget{id: id, decl: d, metric: nil}, true
		}
	case registry.SignalEvent:
		if d := decls.events[rel]; d != nil {
			return pluginTarget{id: id, decl: d, metric: nil}, true
		}
	case registry.SignalMetric:
		if d := decls.metrics[rel]; d != nil {
			return pluginTarget{id: id, decl: &d.pluginDecl, metric: d}, true
		}
	case registry.SignalResource:
	}
	return noPluginTarget, false
}

// pluginAttributes checks a plugin record's attrs against the declaration: omniview.plugin.id must
// be the plugin's own id, every other key must be a declared plugin.* attribute, and its value
// must match (an enum member, an int in range, a bool). A record that fails any of these is
// refused whole. The page sends no local fields for a plugin record, so a local field is dropped.
func (in *frontendBatch) pluginAttributes(t pluginTarget, r *frontendRecord) ([]attribute.KeyValue, string) {
	if id, _ := r.Attrs[pluginIDKey].(string); id != t.id {
		return nil, rejectPlugin
	}
	out := make([]attribute.KeyValue, 0, len(r.Attrs))
	//telemetrylint:ignore variable-key the stamped plugin id key is the registry's contract key; the value is the loaded plugin's own id
	out = append(out, attribute.String(pluginIDKey, t.id))
	for key, v := range r.Attrs {
		if key == pluginIDKey {
			continue
		}
		decl, ok := t.decl.attrs[key]
		if !ok {
			return nil, rejectUndeclared
		}
		kv, reason := pluginAttribute(decl, key, v)
		if reason != "" {
			return nil, reason
		}
		out = append(out, kv)
	}
	in.rejects[rejectLocalFieldDrop] += len(r.Local)
	return out, ""
}

// pluginAttribute converts one value to the declared type, or says why it does not match.
func pluginAttribute(decl pluginAttrDecl, key string, v any) (attribute.KeyValue, string) {
	switch decl.typ {
	case config.UIAttributeEnum:
		s, ok := v.(string)
		if !ok {
			return noAttribute, rejectType
		}
		if _, member := decl.values[s]; !member {
			return noAttribute, rejectEnum
		}
		//telemetrylint:ignore variable-key the key is declared in the plugin's manifest and checked against its declaration
		return attribute.String(key, s), ""
	case config.UIAttributeInt:
		f, ok := v.(float64)
		if !ok || f != math.Trunc(f) || f < float64(decl.min) || f > float64(decl.max) {
			return noAttribute, rejectType
		}
		//telemetrylint:ignore variable-key the key is declared in the plugin's manifest and checked against its declaration
		return attribute.Int64(key, int64(f)), ""
	case config.UIAttributeBool:
		b, ok := v.(bool)
		if !ok {
			return noAttribute, rejectType
		}
		//telemetrylint:ignore variable-key the key is declared in the plugin's manifest and checked against its declaration
		return attribute.Bool(key, b), ""
	default:
		return noAttribute, rejectType
	}
}

// noPluginTarget is the zero target pluginRecordTarget returns with a refusal.
//
//nolint:gochecknoglobals // a zero value, never written
var noPluginTarget pluginTarget
