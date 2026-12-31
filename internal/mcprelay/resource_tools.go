package mcprelay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logsv2 "github.com/omniviewdev/omniview/backend/pkg/plugin/logsv2"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v1/logs"
	sdkmetric "github.com/omniviewdev/plugin-sdk/pkg/v1/metric"
	sdklogsv2 "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

type ResourceRoute struct {
	PluginID, PluginName string
	Route                resourcev2.AccessRoute
}

// ResourceBinding is retained host provenance, never decoded from tool arguments.
type ResourceBinding struct {
	PluginID   string
	Route      resourcev2.AccessRoute
	Type       string
	Operation  string
	Descriptor resourcev2.ResourceType
	// SharedName says that another type of the route's catalog is shown under the name of Descriptor.
	SharedName        bool
	Observation       resource.Observation
	Target            resourcev2.ReadTarget
	Verb              string
	Language          string
	Action            string
	TypeAction        bool
	Dimensions        []string
	Logs              ResourceLogsReader
	LogsV2            ResourceLogsV2Reader
	QuerySchema       *sdkaction.Schema
	ActionDescriptor  *sdkaction.Descriptor
	actionObservation actions.ActionObservation
	Metrics           ResourceMetricsReader
	Facts             ResourceFactsReader
	MetricDescriptors []sdkmetric.MetricDescriptor
	metricsLeftOut    metricsLeftOut
	// Types binds route-level lanes to every advertised readable type.
	Types map[string]RouteType
}

// RouteType is one catalog type admitted by a route-level lane.
type RouteType struct {
	Descriptor resourcev2.ResourceType
	Target     resourcev2.ReadTarget
}

// Host read lanes advertised beside the catalog operations.
const (
	opResourceCatalog   = "resource.Catalog"
	opGet               = "resource.Get"
	opResourceAction    = "resource.Action"
	opGetResourceEvents = "resource.GetResourceEvents"
	moreEvents          = "There are more events than these. Ask again with a larger limit."
	mostEvents          = "There may be more events than these, and one read gives no more."
	opGetHealth         = "resource.GetHealth"
	opMetricQuery       = "metric.Query"
	opLogsCreateSession = "logs.CreateSession"

	codeInvalidRequest = "INVALID_REQUEST"

	resourceDimensionField = "dimension"
	resourceScopeField     = "scope"
	resourceAuthorityField = "authority"
	resourceReferenceArg   = "reference"

	resourceCursorMaxLength = 128
	metricStepMaxSeconds    = 86400
	metricStepDivisions     = 100
	metricShapeCurrent      = "current"
	metricShapeTimeseries   = "timeseries"
)

// resourceIncarnationMaxLength is the most bytes an incarnation of a reference holds: the token that a plugin gives a resource it observed is a few dozen bytes, and a reference is repeated
// in every edge it is in.
const resourceIncarnationMaxLength = 1 << 10

func isReadLane(operation string) bool {
	switch operation {
	case opGetResourceEvents, opGetHealth, opMetricQuery:
		return true
	}
	return false
}

type resourceArguments struct {
	Reference        *resourcev2.ResourceReference `json:"reference,omitempty"`
	Scope            resourcev2.QueryScope         `json:"scope,omitempty"`
	Representation   string                        `json:"representation,omitempty"`
	Input            resourcev2.Value              `json:"input,omitempty"`
	Query            resourcev2.Value              `json:"query,omitempty"`
	ExpectedRevision *string                       `json:"expectedRevision,omitempty"`
	Limit            uint32                        `json:"limit,omitempty"`
	Cursor           *string                       `json:"cursor,omitempty"`
	TailLines        int64                         `json:"tailLines,omitempty"`
	Target           string                        `json:"target,omitempty"`
	ResourceData     *resourcev2.Value             `json:"resourceData,omitempty"`
	Dimension        string                        `json:"dimension,omitempty"`
	MetricIDs        []string                      `json:"metricIDs"`
	Shape            string                        `json:"shape"`
	StartTime        string                        `json:"startTime"`
	EndTime          string                        `json:"endTime"`
	StepSeconds      uint32                        `json:"stepSeconds"`
}

func (args resourceArguments) incarnation() string {
	if args.Reference != nil && args.Reference.Incarnation != nil {
		return *args.Reference.Incarnation
	}
	return ""
}

type catalogObserver interface {
	ObserveCatalog(context.Context, string, resourcev2.AccessRoute) (resourcev2.Catalog, resource.Observation, error)
	ResolveToolTarget(context.Context, string, resourcev2.AccessRoute, string) (resourcev2.ReadTarget, error)
	ObserveActions(context.Context, string, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, actions.ActionObservation, error)
	ListTypeActions(context.Context, string, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error)
}

// Resource names hash a length-delimited tuple, never concatenate user names.
func resourceToolName(parts ...string) string {
	encoded, _ := json.Marshal(parts)
	digest := sha256.Sum256(encoded)
	return "resource_" + hex.EncodeToString(digest[:])
}

func BuildResourceCatalog(ctx context.Context, service resource.Service, routes []ResourceRoute) ([]ToolInfo, error) {
	var readers ResourceReaders
	return BuildResourceCatalogWithReaders(ctx, service, routes, readers)
}

func BuildResourceCatalogWithReaders(
	ctx context.Context, service resource.Service, routes []ResourceRoute, readers ResourceReaders,
) ([]ToolInfo, error) {
	return buildResourceCatalog(ctx, service, routes, readers, resourceActionSelection{all: true, exactType: "", listing: false, listedType: "", notOffered: nil})
}

// In an invocation, action observation is restricted to the selected type.
// Scanning every type could evict that type's proof before consent or dispatch.
type resourceActionSelection struct {
	all       bool
	exactType string
	// listing is the catalog operation: its actions are read and no run is made of them, so they are listed with no
	// observation and record no evidence (Hub.ListTypeActions). listedType, when set, is the only type whose are listed.
	listing    bool
	listedType string
	// notOffered, when it is set, counts what is left out.
	notOffered *notOffered
}

// actionsOf says whether the actions of the type are read.
func (s resourceActionSelection) actionsOf(resourceType string) bool {
	if s.listing {
		return s.listedType == "" || s.listedType == resourceType
	}
	return s.all || s.exactType != ""
}

// readActions reads the actions of one type as the selection uses them. A listing has no observation: what is built of it
// can be listed and not run.
func (s resourceActionSelection) readActions(
	ctx context.Context, observer catalogObserver, route ResourceRoute, resourceType string,
) ([]sdkaction.Descriptor, actions.ActionObservation, error) {
	if s.listing {
		descriptors, err := observer.ListTypeActions(ctx, route.PluginID, route.Route, resourceType)
		return descriptors, actions.ActionObservation{}, err
	}
	return observer.ObserveActions(ctx, route.PluginID, route.Route, resourceType)
}

// notOffered counts what a catalog does not offer because an identifier of it, which a caller would send back, cannot be
// shown as it is (see [agentout.ShownAsIs]). It names none.
type notOffered struct {
	ResourceTypes  int `json:"resourceTypes,omitempty"`
	Actions        int `json:"actions,omitempty"`
	QueryLanguages int `json:"queryLanguages,omitempty"`
	// Metrics counts those of a type that has no metrics entry to say it, because none of them can be shown.
	Metrics int `json:"metrics,omitempty"`
}

// showableType says whether every identifier that the operations of a type list can be shown as it is.
func showableType(descriptor resourcev2.ResourceType, target resourcev2.ReadTarget) bool {
	return toolcatalog.ShowableType(&descriptor, target.Provider) && agentout.ShownAsIs(target.Authority, agentout.IdentifierBytes)
}

//nolint:cyclop,funlen,gocognit,gocyclo // One pass keeps observation provenance in one place.
func buildResourceCatalog(
	ctx context.Context, service resource.Service, routes []ResourceRoute, readers ResourceReaders, selection resourceActionSelection,
) ([]ToolInfo, error) {
	observer, ok := service.(catalogObserver)
	if !ok {
		return nil, nil
	}
	left := selection.notOffered
	if left == nil {
		left = new(notOffered)
	}
	var out []ToolInfo
	var failures []error
	for _, route := range routes {
		start := len(out)
		catalog, observation, err := observer.ObserveCatalog(ctx, route.PluginID, route.Route)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		retained := observation.DiscoveryContext(ctx)
		features, err := service.Features(ctx, route.PluginID)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		dimensions := map[string]bool{}
		routeTypes := map[string]RouteType{}
		sharedNames := actions.SharedTypeNames(catalog.Types)
		for _, descriptor := range catalog.Types {
			if selection.exactType != "" && descriptor.Type != selection.exactType {
				continue
			}
			representation := descriptor.ModelRepresentation
			if representation == "" {
				representation = descriptor.DefaultRepresentation
			}
			target, err := observer.ResolveToolTarget(retained, route.PluginID, route.Route, descriptor.Type)
			if err != nil {
				failures = append(failures, err)
				continue
			}
			target.Representation = representation
			if !showableType(descriptor, target) {
				left.ResourceTypes++
				continue
			}
			if rt, readable := routeType(descriptor, target); readable {
				routeTypes[descriptor.Type] = rt
			}
			if info, advertised := metricToolInfo(route, readers.Metrics, descriptor, observation, target, left); advertised {
				out = append(out, info)
			}
			if info, advertised := logsToolInfo(route, readers, descriptor, observation, target); advertised {
				out = append(out, info)
			}
			if features.Has(resourcev2.FeatureScopeValues) {
				for _, dimension := range descriptor.QueryDimensions {
					dimensions[dimension.Name] = true
				}
			}
			seen := map[resourcev2.Operation]bool{}
			for _, capability := range descriptor.Capabilities {
				if seen[capability.Operation] {
					continue
				}
				seen[capability.Operation] = true
				binding := ResourceBinding{PluginID: route.PluginID, Route: route.Route, Type: descriptor.Type, Descriptor: descriptor, Observation: observation, Target: target}
				binding.Facts, binding.SharedName = readers.Facts, sharedNames[descriptor.Type]
				binding.Target.Scope = capability.Scope
				switch capability.Operation {
				case resourcev2.OperationGet:
					binding.Operation = "resource.Get"
				case resourcev2.OperationEnumerate:
					binding.Operation = "resource.Enumerate"
				case resourcev2.OperationNativeQuery:
					binding.Operation = "resource.NativeQuery"
					for _, language := range descriptor.NativeQueries {
						if !agentout.ShownAsIs(language.Language, agentout.LabelBytes) || !toolcatalog.ShowableSchema(&language.InputSchema) {
							left.QueryLanguages++
							continue
						}
						next := binding
						next.Language = language.Language
						schema := language.InputSchema
						next.QuerySchema = &schema
						out = append(out, resourceToolInfo(route, next, string(capability.Operation)+"_"+language.Language))
					}
					continue
				case resourcev2.OperationCreate:
					binding.Operation = opResourceMutate
					binding.Verb = "create"
				case resourcev2.OperationMutationUpdate:
					binding.Operation = opResourceMutate
					binding.Verb = "update"
				case resourcev2.OperationDelete:
					binding.Operation = opResourceMutate
					binding.Verb = "delete"
				case resourcev2.OperationAction:
					if !selection.actionsOf(descriptor.Type) {
						continue
					}
					descriptors, observedActions, actionErr := selection.readActions(retained, observer, route, descriptor.Type)
					if actionErr != nil {
						// An undescribed lane has nothing to project. Keep other operations.
						if resourcev2.ErrorCode(actionErr) != codeUnsupported {
							failures = append(failures, actionErr)
						}
						continue
					}
					binding.actionObservation = observedActions
					var unshown int
					out, unshown = appendResourceActionTools(out, route, binding, descriptors)
					left.Actions += unshown
					continue
				default:
					continue
				}
				out = append(out, resourceToolInfo(route, binding, string(capability.Operation)))
			}
		}
		if features.Has(resourcev2.FeatureScopeValues) && len(dimensions) > 0 {
			names := make([]string, 0, len(dimensions))
			for name := range dimensions {
				names = append(names, name)
			}
			sort.Strings(names)
			binding := ResourceBinding{PluginID: route.PluginID, Route: route.Route, Observation: observation, Operation: "resource.ScopeValues", Dimensions: names}
			info := resourceToolInfo(route, binding, "scope_values")
			info.Description = "Provider scope-value discovery lane for declared route dimensions. A query dimension does not promise suggestions: unsupported dimensions return UNSUPPORTED. Empty success means an empty discovery result, not complete resource membership."
			out = append(out, info)
		}
		out = append(out, routeLaneTools(route, observation, features, routeTypes)...)
		if err := observation.ValidateDiscovery(ctx); err != nil {
			// Never publish a partial route assembled across catalog changes.
			out = out[:start]
			failures = append(failures, err)
		}
	}
	return out, errors.Join(failures...)
}

// routeType binds a readable catalog type for route-level lanes.
func routeType(descriptor resourcev2.ResourceType, target resourcev2.ReadTarget) (RouteType, bool) {
	for _, capability := range descriptor.Capabilities {
		if capability.Operation != resourcev2.OperationGet {
			continue
		}
		target.Representation = descriptor.DefaultRepresentation
		if target.Representation == "" && len(descriptor.Representations) > 0 {
			target.Representation = descriptor.Representations[0].ID
		}
		return RouteType{Descriptor: descriptor, Target: target}, true
	}
	var none RouteType
	return none, false
}

// routeLaneTools emits at most one events and one health tool per route.
func routeLaneTools(
	route ResourceRoute,
	observation resource.Observation,
	features resourcev2.FeatureSet,
	types map[string]RouteType,
) []ToolInfo {
	if len(types) == 0 {
		return nil
	}
	var lane ResourceBinding
	lane.PluginID, lane.Route, lane.Observation, lane.Types = route.PluginID, route.Route, observation, types
	var out []ToolInfo
	add := func(operation, label, description string) {
		next := lane
		next.Operation = operation
		info := resourceToolInfo(route, next, label)
		info.Title = titleName(route.PluginID, route.PluginName) + " " + label
		info.Description = description
		out = append(out, info)
	}
	if features.Has(resourcev2.FeatureHealth) {
		add(opGetResourceEvents, "events", "Recent native events for one resource of any type on this route. "+
			"Returns UNSUPPORTED for types without native event retrieval.")
		add(opGetHealth, "health", "Provider health assessment for one resource. "+
			"Returns UNSUPPORTED for types without a health assessor; null means not assessed.")
	}
	return out
}

// metricToolInfo advertises a metric tool when the route plugin handles the type.
func metricToolInfo(
	route ResourceRoute,
	reader ResourceMetricsReader,
	descriptor resourcev2.ResourceType,
	observation resource.Observation,
	target resourcev2.ReadTarget,
	left *notOffered,
) (ToolInfo, bool) {
	var none ToolInfo
	if reader == nil {
		return none, false
	}
	metrics, leftOut := metricHandler(reader, route.PluginID, descriptor.Type)
	if len(metrics) == 0 {
		left.Metrics += leftOut.unshowable
		return none, false
	}
	var binding ResourceBinding
	binding.PluginID, binding.Route = route.PluginID, route.Route
	binding.Type, binding.Descriptor = descriptor.Type, descriptor
	binding.Observation, binding.Target, binding.Operation = observation, target, opMetricQuery
	binding.Metrics, binding.MetricDescriptors, binding.metricsLeftOut = reader, metrics, leftOut
	info := resourceToolInfo(route, binding, "metrics")
	_, _, info.Description = metricSchema(binding)
	return info, true
}

// logsToolInfo advertises a logs tool when the route plugin has logs for the type, through the contract that serves them.
func logsToolInfo(
	route ResourceRoute,
	readers ResourceReaders,
	descriptor resourcev2.ResourceType,
	observation resource.Observation,
	target resourcev2.ReadTarget,
) (ToolInfo, bool) {
	var none ToolInfo
	var binding ResourceBinding
	binding.PluginID, binding.Route = route.PluginID, route.Route
	binding.Type, binding.Descriptor = descriptor.Type, descriptor
	binding.Observation, binding.Target, binding.Operation = observation, target, opLogsCreateSession
	if !binding.bindLogs(readers) {
		return none, false
	}
	return resourceToolInfo(route, binding, "logs"), true
}

// bindLogs binds the reader of the contract that serves the logs of the binding's type for its plugin, and says whether the type has logs at all. A plugin that the v2 controller holds is read through it and never through
// v1, so a type it does not support has no logs tool, as the new UI reports "logs unsupported" for it; every other plugin is read through v1.
func (binding *ResourceBinding) bindLogs(readers ResourceReaders) bool {
	if v2 := readers.LogsV2; v2 != nil && v2.HasPlugin(binding.PluginID) {
		supported := slices.ContainsFunc(v2.GetSupportedResources(binding.PluginID), func(r sdklogsv2.ResourceInfo) bool { return r.Resource == binding.Type })
		if supported {
			binding.LogsV2 = v2
		}
		return supported
	}
	handlers, ok := readers.Logs.(interface {
		GetSupportedResources(string) []sdklogs.Handler
	})
	if !ok || !slices.ContainsFunc(handlers.GetSupportedResources(binding.PluginID), func(h sdklogs.Handler) bool { return h.Resource == binding.Type }) {
		return false
	}
	binding.Logs = readers.Logs
	return true
}

// appendResourceActionTools adds the tools of the actions of a type, and says how many it did not offer because their id or
// their input cannot be shown as it is.
func appendResourceActionTools(out []ToolInfo, route ResourceRoute, binding ResourceBinding, descriptors []sdkaction.Descriptor) ([]ToolInfo, int) {
	binding.Operation = opResourceAction
	var unshown int
	for i := range descriptors {
		descriptor := &descriptors[i]
		if actions.MCPResourceActionEligible(descriptor) &&
			(!agentout.ShownAsIs(descriptor.ID, agentout.LabelBytes) || !toolcatalog.ShowableSchema(descriptor.ParamsSchema)) {
			unshown++
			continue
		}
		binding.ActionDescriptor = descriptor
		info := actionToolInfo(route, binding, "action_"+descriptor.ID)
		if info.Status == StatusOK {
			out = append(out, info)
		}
	}
	return out, unshown
}

// actionToolInfo adapts the native action projection to the relay's binding.
func actionToolInfo(route ResourceRoute, binding ResourceBinding, label string) ToolInfo {
	target := binding.Target
	target.Route, target.Type = route.Route, binding.Type
	projection, ok := actions.ProjectMCPResourceAction(binding.ActionDescriptor, &binding.Descriptor, &target)
	if !ok {
		var absent ToolInfo
		return absent
	}
	binding.ActionDescriptor = projection.Descriptor
	binding.Action = projection.Descriptor.ID
	binding.TypeAction = projection.Descriptor.Scope == sdkaction.ScopeType
	info := boundResourceTool(route, binding, label)
	info.Title, info.Description, info.InputSchema = projection.Title, projection.Description, projection.InputSchema
	info.applyHints(projection.MCPHints)
	return info
}

// The bounds of one metrics tool.
const (
	// maxMetrics is the most metrics that one metrics tool offers.
	maxMetrics = 128
	// maxMetricsRemembered is the most ids that are kept to tell a metric that is left out and registered twice from two.
	maxMetricsRemembered = 8 * maxMetrics
)

// metricsLeftOut counts the metrics of a type that its metrics tool does not list.
type metricsLeftOut struct {
	// overBound is how many there are beyond [maxMetrics].
	overBound int
	// unshowable is how many have an id that cannot be shown as it is (see [agentout.ShownAsIs]).
	unshowable int
}

// sentences say what was left out, by count and never by id.
func (left metricsLeftOut) sentences() string {
	var said string
	switch {
	case left.overBound == 1:
		said += " 1 more metric is not listed."
	case left.overBound > 1:
		said += fmt.Sprintf(" %d more metrics are not listed.", left.overBound)
	}
	switch {
	case left.unshowable == 1:
		said += " 1 metric has an id this tool cannot offer."
	case left.unshowable > 1:
		said += fmt.Sprintf(" %d metrics have ids this tool cannot offer.", left.unshowable)
	}
	return said
}

// finiteMetric says whether a metric offers a current or timeseries shape.
func finiteMetric(metric sdkmetric.MetricDescriptor) bool {
	return slices.ContainsFunc(metric.SupportedShapes, func(shape sdkmetric.MetricShape) bool { return metricShapeName(shape) != "" })
}

// metricsListing is the metrics of one tool while they are discovered.
type metricsListing struct {
	listed []sdkmetric.MetricDescriptor
	left   metricsLeftOut
	seen   map[string]bool
}

// add lists a metric of a finite shape, or counts it as left out. One that is registered twice is one metric.
func (l *metricsListing) add(metric sdkmetric.MetricDescriptor) {
	if l.seen[metric.ID] {
		return
	}
	finite := finiteMetric(metric)
	showable := finite && agentout.ShownAsIs(metric.ID, agentout.LabelBytes)
	listed := showable && len(l.listed) < maxMetrics
	if listed || len(l.seen) < maxMetricsRemembered {
		l.seen[metric.ID] = true
	}
	switch {
	case listed:
		l.listed = append(l.listed, metric)
	case !finite:
	case !showable:
		l.left.unshowable++
	default:
		l.left.overBound++
	}
}

// metricHandler returns the metrics that the route plugin's metrics tool of one type offers, at most [maxMetrics], and what
// it leaves out.
func metricHandler(reader ResourceMetricsReader, pluginID, resourceType string) ([]sdkmetric.MetricDescriptor, metricsLeftOut) {
	listing := metricsListing{listed: nil, left: metricsLeftOut{overBound: 0, unshowable: 0}, seen: map[string]bool{}}
	for _, provider := range reader.GetProvidersForResource(resourceType) {
		if provider.PluginID != pluginID {
			continue
		}
		for _, handler := range provider.Handlers {
			if handler.Resource != resourceType {
				continue
			}
			for _, metric := range handler.Metrics {
				listing.add(metric)
			}
		}
	}
	return listing.listed, listing.left
}

// listsMetrics refuses a call that names a metric this tool does not list, in words that name none.
func (binding *ResourceBinding) listsMetrics(ids []string) error {
	for _, id := range ids {
		if !slices.ContainsFunc(binding.MetricDescriptors, func(metric sdkmetric.MetricDescriptor) bool { return metric.ID == id }) {
			return resourcev2.NewError(codeInvalidRequest, "A requested metric is not listed by this tool. Use an id that metricIDs lists in its input schema.")
		}
	}
	return nil
}

func metricUnitName(unit sdkmetric.MetricUnit) string {
	switch unit {
	case sdkmetric.UnitNone:
		return "none"
	case sdkmetric.UnitBytes:
		return "bytes"
	case sdkmetric.UnitKB:
		return "KB"
	case sdkmetric.UnitMB:
		return "MB"
	case sdkmetric.UnitGB:
		return "GB"
	case sdkmetric.UnitPercentage:
		return "percent"
	case sdkmetric.UnitMillis:
		return "milliseconds"
	case sdkmetric.UnitSeconds:
		return "seconds"
	case sdkmetric.UnitCount:
		return "count"
	case sdkmetric.UnitOpsPerSec:
		return "ops/s"
	case sdkmetric.UnitBytesPerSec:
		return "bytes/s"
	case sdkmetric.UnitMillicores:
		return "millicores"
	case sdkmetric.UnitCores:
		return "cores"
	}
	return "unknown"
}

// metricShapeName names the finite shapes; aggregate is not offered to agents.
func metricShapeName(shape sdkmetric.MetricShape) string {
	switch shape {
	case sdkmetric.ShapeCurrent:
		return metricShapeCurrent
	case sdkmetric.ShapeTimeseries:
		return metricShapeTimeseries
	case sdkmetric.ShapeAggregate:
		return ""
	}
	return ""
}

func metricSchema(binding ResourceBinding) (map[string]any, []string, string) {
	ids := make([]string, 0, len(binding.MetricDescriptors))
	names := make([]string, 0, len(binding.MetricDescriptors))
	shapeSet := map[string]bool{}
	for _, metric := range binding.MetricDescriptors {
		ids = append(ids, metric.ID)
		names = append(names, fmt.Sprintf("%s (%s)", agentout.Inline(metric.Name, agentout.LabelBytes), metricUnitName(metric.Unit)))
		for _, shape := range metric.SupportedShapes {
			if name := metricShapeName(shape); name != "" {
				shapeSet[name] = true
			}
		}
	}
	shapes := make([]string, 0, len(shapeSet))
	for name := range shapeSet {
		shapes = append(shapes, name)
	}
	sort.Strings(shapes)
	properties := map[string]any{
		"metricIDs": map[string]any{
			actions.SchemaKeyType: actions.SchemaTypeArray, "minItems": 1, actions.SchemaKeyItems: map[string]any{actions.SchemaKeyType: actions.SchemaTypeString, actions.SchemaKeyEnum: ids},
		},
		"shape":       map[string]any{actions.SchemaKeyType: actions.SchemaTypeString, actions.SchemaKeyEnum: shapes},
		"startTime":   map[string]any{actions.SchemaKeyType: actions.SchemaTypeString, actions.SchemaKeyDescription: "RFC 3339; required for timeseries"},
		"endTime":     map[string]any{actions.SchemaKeyType: actions.SchemaTypeString, actions.SchemaKeyDescription: "RFC 3339; required for timeseries"},
		"stepSeconds": map[string]any{actions.SchemaKeyType: actions.SchemaTypeInteger, actions.SchemaKeyMinimum: 1, actions.SchemaKeyMaximum: metricStepMaxSeconds},
	}
	// No id is said here: a reply redacts prose, and the enum holds each id exactly.
	description := "Metrics for one " + agentout.Inline(binding.Descriptor.DisplayName, agentout.LabelBytes) +
		". Use the ids that metricIDs lists. Their names, in the same order: " + strings.Join(names, "; ") + "." + binding.metricsLeftOut.sentences()
	return properties, []string{"metricIDs", "shape"}, description
}

func boundResourceTool(route ResourceRoute, binding ResourceBinding, label string) ToolInfo {
	var info ToolInfo
	info.MCPName = resourceToolName(route.PluginID, route.Route.Connection, binding.Type, label)
	info.PluginID, info.PluginName, info.Name = route.PluginID, route.PluginName, label
	info.Scope, info.Status, info.Resource = ScopeConnection, StatusOK, &binding
	return info
}

func resourceToolInfo(route ResourceRoute, binding ResourceBinding, label string) ToolInfo {
	properties := map[string]any{actions.MCPConnectionID: map[string]any{actions.SchemaKeyType: actions.SchemaTypeString, actions.SchemaKeyEnum: []string{route.Route.Connection}}}
	required := []string{actions.MCPConnectionID}
	if binding.Operation == "resource.ScopeValues" {
		properties[resourceDimensionField] = map[string]any{actions.SchemaKeyType: actions.SchemaTypeString, actions.SchemaKeyEnum: binding.Dimensions}
		required = append(required, resourceDimensionField)
	}
	if binding.Types != nil {
		properties[resourceReferenceArg] = routeReferenceSchema(binding)
		required = append(required, resourceReferenceArg)
	} else if binding.requiresReference() {
		properties[resourceReferenceArg] = actions.MCPResourceReferenceSchema(&binding.Target, binding.Descriptor.IdentityDimensions)
		required = append(required, resourceReferenceArg)
	}
	switch binding.Operation {
	case opGetResourceEvents:
		properties["limit"] = map[string]any{actions.SchemaKeyType: actions.SchemaTypeInteger, actions.SchemaKeyMinimum: 1, actions.SchemaKeyMaximum: agentout.EventsMax}
	case opMetricQuery:
		metricProperties, metricRequired, _ := metricSchema(binding)
		maps.Copy(properties, metricProperties)
		required = append(required, metricRequired...)
	}
	if binding.Operation == "resource.Enumerate" || binding.Operation == "resource.NativeQuery" {
		properties[resourceScopeField] = actions.MCPResourceScopeSchema(binding.Descriptor.QueryDimensions)
	}
	if binding.Operation == "resource.Get" || binding.Operation == "resource.Enumerate" || binding.Operation == "resource.NativeQuery" {
		representations := make([]string, 0, len(binding.Descriptor.Representations))
		for _, representation := range binding.Descriptor.Representations {
			representations = append(representations, representation.ID)
		}
		properties["representation"] = map[string]any{actions.SchemaKeyType: actions.SchemaTypeString, actions.SchemaKeyEnum: representations}
		if binding.Target.Representation == "" {
			required = append(required, "representation")
		}
	}
	if binding.Operation == "resource.Enumerate" || binding.Operation == "resource.NativeQuery" {
		properties["limit"] = map[string]any{actions.SchemaKeyType: actions.SchemaTypeInteger, actions.SchemaKeyMinimum: 1, actions.SchemaKeyMaximum: agentout.ListMax}
		properties["cursor"] = map[string]any{actions.SchemaKeyType: actions.SchemaTypeString, "maxLength": resourceCursorMaxLength, actions.SchemaKeyDescription: "Opaque single-use continuation, valid for five minutes. Bound to this session, target, query, route, representation and advertised source observation."}
	}
	if binding.Operation == "resource.NativeQuery" {
		var schema map[string]any
		if binding.QuerySchema == nil {
			schema = actions.MCPTaggedValueSchema()
		} else {
			schema = actions.MCPTaggedSchema(binding.QuerySchema)
		}
		properties["query"] = schema
		required = append(required, "query")
	}
	if binding.Operation == opResourceMutate {
		properties["expectedRevision"] = map[string]any{actions.SchemaKeyType: actions.SchemaTypeString}
		properties["input"] = actions.MCPTaggedValueSchema()
		required = append(required, "input")
	}
	if binding.Operation == "logs.CreateSession" {
		properties["tailLines"] = map[string]any{actions.SchemaKeyType: actions.SchemaTypeInteger, actions.SchemaKeyMinimum: 1, actions.SchemaKeyMaximum: agentout.LogTailMax}
		properties["target"] = map[string]any{actions.SchemaKeyType: actions.SchemaTypeString}
		properties["resourceData"] = actions.MCPTaggedValueSchema()
	}
	readOnly := binding.Operation == "resource.Get" || binding.Operation == "resource.Enumerate" || binding.Operation == "resource.NativeQuery" || binding.Operation == "resource.ScopeValues" || binding.Operation == "logs.CreateSession"
	readOnly = readOnly || isReadLane(binding.Operation)
	info := boundResourceTool(route, binding, label)
	// A reply redacts prose and keeps the members that hold identifiers. So the sentence names none: the entry says the type,
	// the operation and the query language, and the call the connection. A title that redaction would change says the
	// operation without its query language.
	titled := label
	if binding.Language != "" && agentout.RedactShown(label) != label {
		titled = strings.TrimSuffix(label, "_"+binding.Language)
	}
	info.Title = agentout.Inline(binding.Descriptor.DisplayName, agentout.LabelBytes) + " " + agentout.Inline(titled, agentout.LabelBytes)
	info.Description = "Values use canonical tagged resource Value encoding; source metadata is not host query membership."
	if binding.Operation == opResourceMutate && binding.Verb == verbUpdate {
		info.Description += " " + replacesWhole
	}
	info.ReadOnly, info.Destructive, info.Idempotent, info.OpenWorld = readOnly, !readOnly, readOnly, true
	info.InputSchema = map[string]any{actions.SchemaKeyType: actions.SchemaTypeObject, actions.SchemaKeyProperties: properties, actions.SchemaKeyRequired: required, actions.SchemaKeyAdditionalProperties: false}
	return info
}

func (binding *ResourceBinding) requiresReference() bool {
	switch binding.Operation {
	case "resource.Get", opResourceMutate, "logs.CreateSession", opMetricQuery:
		return true
	case opResourceAction:
		return !binding.TypeAction
	}
	return false
}

// routeReferenceSchema admits a reference to any type bound by a route-level lane.
func routeReferenceSchema(binding ResourceBinding) map[string]any {
	types := make([]string, 0, len(binding.Types))
	providers, authorities, dimensions := map[string]bool{}, map[string]bool{}, map[string]bool{}
	maxScope := 0
	for name, rt := range binding.Types {
		types = append(types, name)
		providers[rt.Target.Provider] = true
		authorities[rt.Target.Authority] = true
		for _, dimension := range rt.Descriptor.IdentityDimensions {
			dimensions[dimension.Name] = true
		}
		maxScope = max(maxScope, len(rt.Descriptor.IdentityDimensions))
	}
	sort.Strings(types)
	names := make([]string, 0, len(dimensions))
	for name := range dimensions {
		names = append(names, name)
	}
	sort.Strings(names)
	dimensionSchema := map[string]any{actions.SchemaKeyType: actions.SchemaTypeString}
	if len(names) > 0 {
		dimensionSchema[actions.SchemaKeyEnum] = names
	}
	scope := map[string]any{actions.SchemaKeyType: actions.SchemaTypeArray, "minItems": 0, "maxItems": maxScope, actions.SchemaKeyItems: map[string]any{
		actions.SchemaKeyType:                 actions.SchemaTypeObject,
		actions.SchemaKeyProperties:           map[string]any{resourceDimensionField: dimensionSchema, "value": map[string]any{actions.SchemaKeyType: actions.SchemaTypeString}},
		actions.SchemaKeyRequired:             []string{resourceDimensionField, "value"},
		actions.SchemaKeyAdditionalProperties: false,
	}}
	address := map[string]any{
		actions.SchemaKeyType: actions.SchemaTypeObject,
		actions.SchemaKeyProperties: map[string]any{
			"provider":             constOrEnum(providers),
			resourceAuthorityField: constOrEnum(authorities),
			"type":                 map[string]any{actions.SchemaKeyType: actions.SchemaTypeString, actions.SchemaKeyEnum: types},
			resourceScopeField:     scope,
			"id":                   map[string]any{actions.SchemaKeyType: actions.SchemaTypeString, actions.SchemaKeyMinLength: 1},
		},
		actions.SchemaKeyRequired:             []string{"provider", resourceAuthorityField, "type", resourceScopeField, "id"},
		actions.SchemaKeyAdditionalProperties: false,
	}
	return map[string]any{
		actions.SchemaKeyType:                 actions.SchemaTypeObject,
		actions.SchemaKeyProperties:           map[string]any{"address": address, "incarnation": map[string]any{actions.SchemaKeyType: actions.SchemaTypeString, "maxLength": resourceIncarnationMaxLength}},
		actions.SchemaKeyRequired:             []string{"address"},
		actions.SchemaKeyAdditionalProperties: false,
	}
}

func constOrEnum(values map[string]bool) map[string]any {
	list := make([]string, 0, len(values))
	for value := range values {
		list = append(list, value)
	}
	sort.Strings(list)
	if len(list) == 1 {
		return map[string]any{actions.SchemaKeyConst: list[0]}
	}
	return map[string]any{actions.SchemaKeyType: actions.SchemaTypeString, actions.SchemaKeyEnum: list}
}

// createInWindow is what an agent reads of a create that its plugin declares.
const createInWindow = "Agents cannot create this yet. Create it in the window."

var errCreateInWindow = resourcev2.NewError(codeUnsupported, createInWindow)

func (binding *ResourceBinding) arguments(raw []byte) (resourceArguments, resourcev2.ReadTarget, error) {
	var args resourceArguments
	if binding.Operation == opResourceAction && !actions.MCPResourceActionEligible(binding.ActionDescriptor) {
		return args, resourcev2.ReadTarget{}, resourcev2.NewError(codeUnsupported, "Action is not available to agents.")
	}
	if err := resourcev2.ValidateJSON(raw); err != nil {
		return args, resourcev2.ReadTarget{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&args); err != nil {
		return args, resourcev2.ReadTarget{}, resourcev2.NewError(codeInvalidRequest, "Arguments do not match the resource tool's schema.")
	}
	target, descriptor, resourceType := binding.Target, binding.Descriptor, binding.Type
	if args.Reference != nil && args.Reference.Incarnation != nil && len(*args.Reference.Incarnation) > resourceIncarnationMaxLength {
		return args, resourcev2.ReadTarget{}, resourcev2.NewError(codeInvalidRequest, "Reference incarnation is too long.")
	}
	needsReference := binding.Types != nil || binding.requiresReference()
	if needsReference && args.Reference == nil {
		return args, target, resourcev2.NewError(codeInvalidRequest, "reference required")
	}
	if binding.Types != nil {
		rt, ok := binding.Types[args.Reference.Address.Type]
		if !ok {
			return args, target, resourcev2.NewError(codeInvalidRequest, "reference type is not advertised by this tool")
		}
		target, descriptor, resourceType = rt.Target, rt.Descriptor, args.Reference.Address.Type
	}
	if binding.Operation == opResourceMutate && binding.Verb == resourcev2.VerbCreate {
		// What such a create does must be shown to a person, and it can go on after the call.
		if _, declared, _ := resourcev2.DeclaredCreate(descriptor); declared {
			return args, target, errCreateInWindow
		}
	}
	if args.Scope != nil {
		target.Scope = args.Scope
	}
	if args.Representation != "" {
		target.Representation = args.Representation
	}
	if args.Reference != nil {
		address := args.Reference.Address
		if address.Provider != target.Provider || address.Authority != target.Authority || address.Type != resourceType {
			return args, target, resourcev2.NewError(codeInvalidRequest, "reference is not bound to this advertised tool")
		}
	}
	if needsReference {
		if err := resourcev2.ValidateAddress(args.Reference.Address, descriptor.IdentityDimensions); err != nil {
			return args, target, err
		}
		if binding.Operation == opResourceAction {
			if err := actions.ValidateMCPResourceActionIncarnation(binding.ActionDescriptor, args.Reference.Incarnation); err != nil {
				return args, target, err
			}
		}
	}
	if binding.QuerySchema != nil {
		if err := resourcev2.ValidateSchemaValue(*binding.QuerySchema, args.Query); err != nil {
			return args, target, err
		}
	}
	if binding.Operation == "resource.ScopeValues" {
		declared := false
		for _, dimension := range binding.Dimensions {
			if args.Dimension == dimension {
				declared = true
				break
			}
		}
		if !declared {
			return args, target, resourcev2.NewError(codeUnsupported, "Scope discovery dimension is not declared on this route.")
		}
	}
	if err := resourcev2.ValidateScope(target.Scope, descriptor.QueryDimensions); err != nil {
		return args, target, err
	}
	if binding.Operation == opResourceAction {
		// The target of the run is checked here, before an authority, a consent or a dispatch sees it.
		if _, err := binding.actionRequest(args, target); err != nil {
			return args, target, err
		}
	}
	return args, target, nil
}

func (binding *ResourceBinding) InvocationTarget(raw []byte) (invocation.Target, error) {
	args, target, err := binding.arguments(raw)
	if err != nil {
		return invocation.Target{}, err
	}
	return binding.invocationTarget(args, target), nil
}

func (binding *ResourceBinding) invocationTarget(args resourceArguments, target resourcev2.ReadTarget) invocation.Target {
	out := invocation.Target{Provider: binding.PluginID, Connection: binding.Route.Connection, ResourceType: binding.Type}
	if binding.Types != nil {
		out.ResourceType = args.Reference.Address.Type
	}
	if binding.Operation == "resource.ScopeValues" {
		out.Scope = map[string]string{resourceDimensionField: args.Dimension}
		return out
	}
	if args.Reference != nil {
		encoded, _ := json.Marshal(args.Reference.Address.Scope)
		out.Object = args.Reference.Address.ID
		out.Scope = map[string]string{"resource-scope": string(encoded), resourceAuthorityField: target.Authority}
	} else {
		encoded, _ := json.Marshal(target.Scope)
		out.Scope = map[string]string{"query-scope": string(encoded), resourceAuthorityField: target.Authority}
	}
	if binding.Verb != "" {
		out.Action = binding.Verb
	}
	if binding.Action != "" {
		out.Action = binding.Action
	}
	return out
}

// resourceInvocation carries the decoded arguments used by the authority and
// native dispatch. Consent JSON is never a source of run evidence.
type resourceInvocation struct {
	args   resourceArguments
	target resourcev2.ReadTarget
	// observed is the object as it was when a person was asked about its change, nil where nobody was asked or it has no identity.
	observed *resourcev2.Record
	// held says that the host set the revision that an update is held to.
	held bool
	// tool is the change as it is offered: while a person is asked, and then after their yes (settle).
	tool ToolInfo
	// again finds the change once more, in the catalog as it is then.
	again func() (ToolInfo, error)
}

func (binding *ResourceBinding) runEvidence(exact *resourceInvocation) (resourcev2.ActionRequest, bool) {
	switch {
	case binding.Operation == opResourceAction:
		request, err := binding.actionRequest(exact.args, exact.target)
		return request, err == nil
	case binding.Operation == opResourceMutate && binding.Verb == string(resourcev2.OperationDelete):
		return resourcev2.ActionRequest{
			Route: binding.Route, Reference: *exact.args.Reference, Action: actions.DeleteActionID, Input: exact.args.Input,
			TypeTarget: nil, ExpectedDescriptor: nil, OperationID: "",
		}, true
	default:
		var noEvidence resourcev2.ActionRequest
		return noEvidence, false
	}
}

func DispatchResource(ctx context.Context, service resource.Service, tool ToolInfo, raw json.RawMessage) (any, error) {
	binding := tool.Resource
	if binding == nil {
		return nil, actions.MCPPreflightError(resourcev2.NewError(codeInvalidRequest, "missing resource binding"))
	}
	args, target, err := binding.arguments(raw)
	if err != nil {
		return nil, actions.MCPPreflightError(err)
	}
	ctx = resource.WithObservation(ctx, binding.Observation)
	return dispatchBoundResource(ctx, service, tool, &resourceInvocation{args: args, target: target, observed: nil, held: false, tool: tool, again: nil})
}

func dispatchBoundResource(ctx context.Context, service resource.Service, tool ToolInfo, exact *resourceInvocation) (any, error) {
	binding, args, target := tool.Resource, exact.args, exact.target
	switch binding.Operation {
	case "resource.ScopeValues":
		values, err := service.ScopeValues(ctx, binding.PluginID, binding.Route, args.Dimension)
		if err != nil {
			return nil, err
		}
		return ResourceScopeValuesResult{Route: binding.Route, Dimension: args.Dimension, Values: values}, nil
	case "logs.CreateSession":
		if args.Reference == nil {
			return nil, errors.New("resource logs unavailable")
		}
		if binding.LogsV2 != nil {
			return dispatchLogsV2(ctx, binding, args)
		}
		if binding.Logs == nil {
			return nil, errors.New("resource logs unavailable")
		}
		logs, err := binding.Logs.ReadResourceLogs(ctx, binding.PluginID, sdklogs.CreateSessionOptions{ResourceKey: binding.Type, ResourceID: args.Reference.Address.ID, Reference: args.Reference, Route: &binding.Route, ResourceData: args.ResourceData, Options: sdklogs.LogSessionOptions{Follow: false, TailLines: args.TailLines, Target: args.Target}})
		if err != nil {
			return nil, err
		}
		return ResourceLogsResult{Route: binding.Route, Reference: *args.Reference, Logs: logs}, nil
	case opGetResourceEvents, opGetHealth:
		return dispatchRouteLane(ctx, service, tool, args, target)
	case opMetricQuery:
		return dispatchMetrics(ctx, binding, args)
	case "resource.Get":
		record, getErr := service.Get(ctx, binding.PluginID, resource.HostGetRequest{TargetID: tool.MCPName, Request: resourcev2.GetRequest{Route: binding.Route, Reference: *args.Reference, Representation: target.Representation}})
		if getErr != nil {
			return nil, getErr
		}
		return describeRecords(binding.Facts, binding.declared(args), []viewdata.HostRecord{record})[0], nil
	case "resource.Enumerate", "resource.NativeQuery":
		return collectResources(ctx, service, tool, args, target)
	case opResourceMutate:
		record, err := service.Mutate(ctx, binding.PluginID, resourcev2.MutationRequest{Route: binding.Route, Reference: *args.Reference, Operation: binding.Verb, Input: args.Input, ExpectedRevision: args.ExpectedRevision})
		if err != nil {
			// Preserve native non-dispatch and unknown-commit evidence for
			// the relay's activity and audit classification.
			return nil, err
		}
		if declared := binding.declared(args); withholdsValues(&declared) {
			record = withheldRecord(record)
		}
		return ResourceOperationResult{Operation: binding.Verb, Route: binding.Route, Reference: args.Reference, Record: &record}, nil
	case opResourceAction:
		return dispatchResourceAction(ctx, service, binding, args, target)
	}
	return nil, actions.MCPPreflightError(resourcev2.NewError(codeUnsupported, "unsupported resource tool lane"))
}

// declared is the declaration of the type that the call reads or writes: a tool of several types holds one for each.
func (binding *ResourceBinding) declared(args resourceArguments) resourcev2.ResourceType {
	if binding.Types != nil && args.Reference != nil {
		if held, ok := binding.Types[args.Reference.Address.Type]; ok {
			return held.Descriptor
		}
	}
	return binding.Descriptor
}

func (binding *ResourceBinding) actionRequest(args resourceArguments, target resourcev2.ReadTarget) (resourcev2.ActionRequest, error) {
	subject := resourcev2.Subject{Route: binding.Route, Reference: nil, Part: nil}
	var typeTarget *resourcev2.TypeActionTarget
	if binding.TypeAction {
		typeTarget = &resourcev2.TypeActionTarget{Provider: target.Provider, Authority: target.Authority, Type: target.Type, Scope: target.Scope}
	} else {
		subject.Reference = args.Reference // Checked by binding.arguments.
	}
	actionTarget := actions.Target{PluginID: binding.PluginID, Subject: subject, TypeTarget: typeTarget}
	if err := actionTarget.Validate(); err != nil {
		return resourcev2.ActionRequest{}, err
	}
	request := actionTarget.Request(binding.Action, args.Input)
	request.ExpectedDescriptor = binding.ActionDescriptor
	return request, nil
}

func dispatchResourceAction(ctx context.Context, service resource.Service, binding *ResourceBinding, args resourceArguments, target resourcev2.ReadTarget) (any, error) {
	request, err := binding.actionRequest(args, target)
	if err != nil {
		return nil, actions.MCPPreflightError(err)
	}
	ctx = actions.WithActionObservation(ctx, binding.actionObservation)
	value, err := actions.DispatchMCPResourceAction(ctx, service, binding.PluginID, request)
	if err != nil {
		return nil, err
	}
	// What an action of a type that agents may not read answers may be the object itself, or a part of it.
	var withheld string
	if declared := binding.declared(args); withholdsValues(&declared) {
		value, withheld = withheldBody(value, identityOf(args.Reference)), answerWithheld
	}
	return ResourceOperationResult{
		Operation: binding.Operation, Route: binding.Route, TypeTarget: request.TypeTarget,
		Reference: args.Reference, Action: binding.Action, Record: nil, Value: &value, Withheld: withheld,
	}, nil
}

// dispatchRouteLane answers events and health reads for one reference.
func dispatchRouteLane(
	ctx context.Context,
	service resource.Service,
	tool ToolInfo,
	args resourceArguments,
	target resourcev2.ReadTarget,
) (any, error) {
	binding := tool.Resource
	request := resourcev2.GetRequest{
		Route: binding.Route, Reference: *args.Reference, Representation: target.Representation,
	}
	switch binding.Operation {
	case opGetResourceEvents:
		limit := args.Limit
		if limit == 0 {
			limit = agentout.EventsDefault
		}
		if limit > agentout.EventsMax {
			return nil, resourcev2.NewError(codeInvalidRequest, fmt.Sprintf("Event limit must be between 1 and %d.", agentout.EventsMax))
		}
		// One more than is given is asked for, which alone says that there are more; at the most that a read gives, which is
		// also the most that the SDK's client asks a plugin for, there is no one more to ask.
		events, err := service.GetResourceEvents(ctx, binding.PluginID, request, min(limit+1, agentout.EventsMax))
		if err != nil {
			return nil, err
		}
		result := ResourceEventsResult{Route: binding.Route, Reference: *args.Reference, Events: events, More: "", Cut: nil}
		switch {
		case len(events) > int(limit):
			result.Events, result.More = events[:limit], moreEvents
		case len(events) == agentout.EventsMax:
			result.More = mostEvents
		}
		return result, nil
	case opGetHealth:
		rec, err := service.Get(ctx, binding.PluginID, resource.HostGetRequest{TargetID: tool.MCPName, Request: request})
		if err != nil {
			return nil, err
		}
		health, err := service.GetHealth(ctx, binding.PluginID, request, rec.Record.Body)
		if err != nil {
			return nil, err
		}
		return ResourceHealthResult{Route: binding.Route, Reference: *args.Reference, Health: health}, nil
	}
	return nil, errors.New("unsupported resource tool lane")
}

// dispatchLogsV2 reads the logs of the reference through log contract v2, and answers as the read through contract v1 does.
func dispatchLogsV2(ctx context.Context, binding *ResourceBinding, args resourceArguments) (any, error) {
	logs, err := binding.LogsV2.ReadResourceLogs(ctx, binding.PluginID, logsv2.HeadlessRequest{
		ResourceKey: binding.Type, ResourceID: args.Reference.Address.ID, ResourceData: args.ResourceData,
		Reference: args.Reference, Route: &binding.Route, Target: args.Target, TailLines: args.TailLines,
	})
	if err != nil {
		return nil, err
	}
	return ResourceLogsResult{Route: binding.Route, Reference: *args.Reference, Logs: logs}, nil
}

func dispatchMetrics(ctx context.Context, binding *ResourceBinding, args resourceArguments) (any, error) {
	if binding.Metrics == nil || args.Reference == nil {
		return nil, errors.New("resource metrics unavailable")
	}
	if len(args.MetricIDs) == 0 {
		return nil, resourcev2.NewError(codeInvalidRequest, "At least one metric ID is required.")
	}
	if err := binding.listsMetrics(args.MetricIDs); err != nil {
		return nil, err
	}
	var request sdkmetric.QueryRequest
	request.ResourceKey, request.ResourceID, request.Reference = binding.Type, args.Reference.Address.ID, args.Reference
	request.Route, request.MetricIDs = &binding.Route, args.MetricIDs
	if err := metricQueryShape(&request, args); err != nil {
		return nil, err
	}
	resp, err := binding.Metrics.ReadResourceMetrics(ctx, binding.PluginID, request)
	if err != nil {
		return nil, err
	}
	if resp == nil || !resp.Success {
		// Provider error text is plugin-authored and never reaches the agent.
		return nil, resourcev2.NewError("PROVIDER_ERROR", "The metric provider could not answer.")
	}
	return ResourceMetricsResult{Route: binding.Route, Reference: *args.Reference, Results: resp.Results}, nil
}

// metricQueryShape maps the agent shape and, for timeseries, its RFC 3339 window.
func metricQueryShape(request *sdkmetric.QueryRequest, args resourceArguments) error {
	if args.StepSeconds > metricStepMaxSeconds {
		return resourcev2.NewError(codeInvalidRequest, "Metric stepSeconds must be between 1 and 86400.")
	}
	switch args.Shape {
	case metricShapeCurrent:
		request.Shape = sdkmetric.ShapeCurrent
		return nil
	case metricShapeTimeseries:
	default:
		return resourcev2.NewError(codeInvalidRequest, "Metric shape must be current or timeseries.")
	}
	request.Shape = sdkmetric.ShapeTimeseries
	start, err := time.Parse(time.RFC3339, args.StartTime)
	if err != nil {
		return resourcev2.NewError(codeInvalidRequest, "Timeseries startTime must be RFC 3339.")
	}
	end, err := time.Parse(time.RFC3339, args.EndTime)
	if err != nil {
		return resourcev2.NewError(codeInvalidRequest, "Timeseries endTime must be RFC 3339.")
	}
	if !start.Before(end) {
		return resourcev2.NewError(codeInvalidRequest, "Timeseries startTime must be before endTime.")
	}
	request.StartTime, request.EndTime = start, end
	request.Step = end.Sub(start) / metricStepDivisions
	if request.Step == 0 {
		request.Step = time.Nanosecond
	}
	if args.StepSeconds > 0 {
		request.Step = time.Duration(args.StepSeconds) * time.Second
	}
	if end.Sub(start)/request.Step > agentout.MetricPointsMax {
		return resourcev2.NewError(codeInvalidRequest, "The time range has too many points for this step.")
	}
	return nil
}
