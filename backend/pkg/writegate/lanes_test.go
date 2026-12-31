package writegate_test

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// gated is a function that makes the call to the plugin: it is given a pass and takes it before the call, which the test reads in its source.
	gated = "takes a pass"
	// behind is a function that only hands the call on to, or is only called by, one that is gated.
	behind = "is behind a gated call"
	// logs is a session that reads: the contract of a log session has no way to write.
	logs = "opens a log session, which only reads"
)

// sends are the methods by which a plugin is asked to change a system, or to open a session in which a person can. A call of one is allowed only from the functions named here. A new caller of one
// needs a row, and where the row is not [gated] a reason that is as true as these.
//
//nolint:gochecknoglobals // The table is the test.
var sends = map[string]map[string]string{
	"ActionPrepared":       {"backend/pkg/actions/pipeline.go send": gated},
	"StreamActionPrepared": {"backend/pkg/actions/pipeline.go sendStream": gated},
	"Mutate": {
		"backend/pkg/plugin/resource/finite_operations.go dispatchMutation": gated,
		"backend/pkg/plugin/resource/service_wrapper.go Mutate":             behind,
		"backend/pkg/plugin/connshare/service.go Update":                    behind,
		"internal/mcprelay/resource_tools.go dispatchBoundResource":         behind,
	},
	"Write": {"backend/pkg/plugin/resource/create.go sendWrite": gated},
	// The writer that dispatchMutation is given for a patch.
	"MutatePatch": {"backend/pkg/plugin/resource/apply.go Mutate": behind},
	"CreateSession": {
		"backend/pkg/plugin/exec/resource_shell.go createProviderSession": gated,
		"backend/pkg/plugin/exec/adapter_v1.go CreateSession":             behind,
		"backend/pkg/plugin/logs/adapter_v1.go CreateSession":             logs,
		"backend/pkg/plugin/logs/controller.go createSessionWithContext":  logs,
		"backend/pkg/plugin/logs/service_wrapper.go CreateSession":        logs,
		"backend/pkg/plugin/logsv2/controller.go createSession":           logs,
		"backend/pkg/plugin/logsv2/headless.go ReadResourceLogs":          logs,
		"backend/pkg/plugin/logsv2/service_wrapper.go CreateSession":      logs,
	},
	"CreateResourceSession": {
		"backend/pkg/plugin/exec/adapter_v1.go CreateSession":         behind,
		"backend/pkg/plugin/logs/adapter_v1.go CreateResourceSession": logs,
		"backend/pkg/plugin/logs/adapter_v1.go CreateSession":         logs,
		"backend/pkg/plugin/logs/headless.go ReadResourceLogs":        logs,
	},
	"PlanNativeCommand": {
		"backend/pkg/plugin/exec/native_session.go planNativeCommand": gated,
		"backend/pkg/plugin/exec/adapter_v1.go PlanNativeCommand":     behind,
	},
	"StartPortForwardSession": {
		"backend/pkg/plugin/networker/controller.go startProviderForward":    gated,
		"backend/pkg/plugin/networker/adapter_v1.go StartPortForwardSession": behind,
	},
	"StartResourcePortForwardSession": {"backend/pkg/plugin/networker/adapter_v1.go StartPortForwardSession": behind},
}

// passes are the other methods that the host asks a plugin by, each by the type that declares it, with why it needs no pass. One that is in neither table fails the test: whoever adds it says which it is.
//
//nolint:gochecknoglobals // The table is the test.
var passes = map[string][]string{
	"it reads, by its contract": {
		"backend/pkg/actions.catalogReader.Catalog",
		"backend/pkg/actions.wailsController.GetActions",
		"backend/pkg/graphquery.Live.Path",
		"backend/pkg/plugin.credentialClient.Declarations",
		"backend/pkg/plugin.credentialClient.Negotiate",
		"backend/pkg/plugin.issuerClient.Discover",
		"backend/pkg/plugin/connshare.Resources.Catalog",
		"backend/pkg/plugin/connshare.Resources.GetSchemaDocument",
		"backend/pkg/plugin/connshare.Resources.ResolveSchema",
		"backend/pkg/plugin/exec.Provider.GetSession",
		"backend/pkg/plugin/exec.Provider.GetSupportedResources",
		"backend/pkg/plugin/logs.Provider.GetSession",
		"backend/pkg/plugin/logs.Provider.GetSupportedResources",
		"backend/pkg/plugin/logs.Provider.ListSessions",
		"backend/pkg/plugin/logs.Provider.UpdateSessionOptions",
		"backend/pkg/plugin/logsv2.Controller.GetSession",
		"backend/pkg/plugin/logsv2.Controller.ListFacetValues",
		"backend/pkg/plugin/logsv2.Controller.ListSessions",
		"backend/pkg/plugin/logsv2.Controller.ListSources",
		"backend/pkg/plugin/logsv2.Controller.UpdateSelection",
		"backend/pkg/plugin/metric.Controller.GetResourceMetricsCatalog",
		"backend/pkg/plugin/metric.Controller.Query",
		"backend/pkg/plugin/metric.MetricConfigurationController.GetMetricOwnerCatalog",
		"backend/pkg/plugin/metric.Provider.GetSupportedResources",
		"backend/pkg/plugin/metric.interface.Query",
		"backend/pkg/plugin/networker.Provider.FindPortForwardSessions",
		"backend/pkg/plugin/networker.Provider.GetPortForwardSession",
		"backend/pkg/plugin/networker.Provider.ListPortForwardSessions",
		"backend/pkg/plugin/resource.ConnectionReader.GetConnection",
		"backend/pkg/plugin/resource.Service.Catalog",
		"backend/pkg/plugin/resource.Service.CheckConnection",
		"backend/pkg/plugin/resource.Service.Features",
		"backend/pkg/plugin/resource.Service.GetConnection",
		"backend/pkg/plugin/resource.Service.GetHealth",
		"backend/pkg/plugin/resource.Service.GetRelationships",
		"backend/pkg/plugin/resource.Service.GetResourceDefinition",
		"backend/pkg/plugin/resource.Service.GetResourceEvents",
		"backend/pkg/plugin/resource.Service.GetResourceGroups",
		"backend/pkg/plugin/resource.Service.GetSchemaDocument",
		"backend/pkg/plugin/resource.Service.ListConnections",
		"backend/pkg/plugin/resource.Service.LoadConnections",
		"backend/pkg/plugin/resource.Service.ResolveSchema",
		"backend/pkg/plugin/resource.Service.ScopeValues",
		"backend/pkg/plugin/resource.Service.WatchScopeValues",
		"backend/pkg/plugin/resource.connectionProfileSource.ListConnections",
		"backend/pkg/plugin/resource.createHost.CheckConnection",
		"backend/pkg/plugin/resource.runReader.ObserveRun",
		"backend/pkg/viewdata.ReadHost.Catalog",
		"pkg/resource/v2.ActionAccessor.ActionAccess",
		"pkg/resource/v2.ActionCatalog.GetActions",
		"pkg/resource/v2.ConnectionBrowser.ListConnections",
		"pkg/resource/v2.ConnectionBrowser.WatchConnections",
		"pkg/resource/v2.ConnectionLifecycle.CheckConnection",
		"pkg/resource/v2.ConnectionLifecycle.LoadConnections",
		"pkg/resource/v2.ConnectionMetadataProvider.GetConnectionMetadata",
		"pkg/resource/v2.ConnectionMetadataProvider.RefreshConnectionMetadata",
		"pkg/resource/v2.ConnectionMetadataProvider.WatchConnectionMetadata",
		"pkg/resource/v2.ConnectionOverlayProvider.NativeConnections",
		"pkg/resource/v2.ConnectionReadinessProvider.GetConnectionStatus",
		"pkg/resource/v2.Enumerator.Enumerate",
		"pkg/resource/v2.FeatureNegotiator.Features",
		"pkg/resource/v2.Getter.Get",
		"pkg/resource/v2.HealthProvider.GetHealth",
		"pkg/resource/v2.HealthProvider.GetResourceEvents",
		"pkg/resource/v2.NativeQuerier.NativeQuery",
		"pkg/resource/v2.PresentationProvider.GetResourceDefinition",
		"pkg/resource/v2.PresentationProvider.GetResourceGroups",
		"pkg/resource/v2.Provider.Catalog",
		"pkg/resource/v2.RelationshipProvider.GetRelationships",
		"pkg/resource/v2.SchemaDocumentProvider.GetSchemaDocument",
		"pkg/resource/v2.SchemaResolver.ResolveSchema",
		"pkg/resource/v2.ScopeValuesProvider.ScopeValues",
		"pkg/resource/v2.ScopeValuesWatcher.WatchScopeValues",
		"pkg/resource/v2.SourceStreamOpener.OpenSourceStream",
		"pkg/signals.Provider.Describe",
		"pkg/signals.Provider.Query",
		"pkg/signals.Session.ListFacetValues",
		"pkg/signals.Session.ListSources",
		"pkg/signals.Session.Update",
		"pkg/signals.SourceFinder.FindSources",
		"pkg/signals.Streamer.Open",
		"pkg/v1/exec.Provider.GetSession",
		"pkg/v1/exec.Provider.GetSupportedResources",
		"pkg/v1/exec.Provider.ListSessions",
		"pkg/v1/lifecycle.Client.GetCapabilities",
		"pkg/v1/lifecycle.Client.GetDiagnostics",
		"pkg/v1/lifecycle.Client.GetInfo",
		"pkg/v1/lifecycle.Client.GetProfilingStatus",
		"pkg/v1/lifecycle.Client.GetSensitiveLiterals",
		"pkg/v1/lifecycle.Client.HealthCheck",
		"pkg/v1/logs.Provider.GetSession",
		"pkg/v1/logs.Provider.GetSupportedResources",
		"pkg/v1/logs.Provider.ListSessions",
		"pkg/v1/logs.Provider.UpdateSessionOptions",
		"pkg/v1/metric.FiniteQueryProvider.GetResourceMetricsCatalog",
		"pkg/v1/metric.FiniteQueryProvider.QueryResources",
		"pkg/v1/metric.MetricDiscoveryProvider.DiscoverMetricLabels",
		"pkg/v1/metric.MetricOwnerCatalogProvider.GetMetricOwnerCatalog",
		"pkg/v1/metric.ProviderConfiguration.GetDataSources",
		"pkg/v1/metric.ProviderConfiguration.GetProviderConnections",
		"pkg/v1/metric.ProviderConfiguration.TestProviderConnection",
		"pkg/v1/metric.ProviderConfiguration.ValidateMetricDefinition",
		"pkg/v1/metric.ResourceQueryProvider.QueryResource",
		"pkg/v1/metric.ResourceStreamProvider.StreamResourceMetrics",
		"pkg/v1/networker.PortForwardProvider.FindPortForwardSessions",
		"pkg/v1/networker.PortForwardProvider.GetPortForwardSession",
		"pkg/v1/networker.PortForwardProvider.GetSupportedPortForwardTargets",
		"pkg/v1/networker.PortForwardProvider.ListPortForwardSessions",
		"pkg/v2/logs.Provider.GetSession",
		"pkg/v2/logs.Provider.GetSupportedResources",
		"pkg/v2/logs.Provider.ListFacetValues",
		"pkg/v2/logs.Provider.ListSessions",
		"pkg/v2/logs.Provider.ListSources",
		"pkg/v2/logs.Provider.UpdateSelection",
	},
	"it says what a write would do, and makes none": {
		"backend/pkg/actions.preparedActionPreviewer.PreviewActionPrepared",
		"pkg/resource/v2.ActionPlanner.PlanAction",
		"pkg/resource/v2.DryRunMutator.MutateDryRun",
	},
	// Stream carries the input and the output of the sessions of a plugin, whichever were opened.
	"it is of a session that passed the gate when it was opened": {
		"backend/pkg/plugin/exec.Provider.AttachSession",
		"backend/pkg/plugin/exec.Provider.Stream",
		"backend/pkg/plugin/logs.Provider.Stream",
		"pkg/v1/exec.Provider.AttachSession",
		"pkg/v1/exec.Provider.DetachSession",
		"pkg/v1/exec.Provider.ResizeSession",
		"pkg/v1/exec.Provider.Stream",
		"pkg/v1/logs.Provider.Stream",
		"pkg/v2/logs.Provider.Stream",
	},
	"it ends something": {
		"backend/pkg/plugin/networker.Provider.ClosePortForwardSession",
		"backend/pkg/plugin/resource.Service.StopConnection",
		"pkg/resource/v2.ActionCanceller.CancelAction",
		"pkg/resource/v2.ConnectionLifecycle.StopConnection",
		"pkg/signals.Session.Close",
		"pkg/signals/plugin.Client.Close",
		"pkg/v1/exec.Provider.CloseSession",
		"pkg/v1/logs.Provider.CloseSession",
		"pkg/v1/networker.PortForwardProvider.ClosePortForwardSession",
		"pkg/v2/logs.Provider.CloseSession",
	},
	"it signs in to a connection and changes none": {
		"backend/pkg/plugin/resource.Service.StartConnection",
		"pkg/resource/v2.ConnectionLifecycle.StartConnection",
		"pkg/resource/v2.ConnectionOverlayProvider.ApplyConnectionOverlay",
	},
	"it is of a credential, and is on no connection": {
		"backend/pkg/plugin.credentialClient.AttachSources",
		"backend/pkg/plugin.credentialClient.ServeCredentials",
		"backend/pkg/plugin.issuerClient.Issue",
		"backend/pkg/plugin.issuerClient.Renew",
		"backend/pkg/plugin.issuerClient.Revoke",
	},
	"it saves the settings of a plugin or of one of its sources": {
		"backend/pkg/plugin.telemetryConfigClient.SetTelemetryConfig",
		"backend/pkg/plugin/settings.Provider.CommitSettings",
		"backend/pkg/settings.Plugins.CommitSettings",
		"pkg/signals.Configurer.Configure",
		"pkg/v1/metric.ProviderConfiguration.DeleteProviderConnection",
		"pkg/v1/metric.ProviderConfiguration.SaveProviderConnection",
		"pkg/v1/settings.OverridesCommitter.CommitOverrides",
		"settings.Provider.CommitSettings",
	},
	"it lends the plugin a service of the host's": {
		"backend/pkg/plugin.interface.ServeActivities",
		"backend/pkg/plugin.interface.ServeHostGraph",
		"pkg/v1/lifecycle.Client.ServeHostConnections",
	},
	// The interfaces that the hub gives the bridge of a window and the relay of an agent.
	"it is the hub's own, whose send is gated": {
		"backend/pkg/actions.mcpActionDispatcher.Action",
		"backend/pkg/actions.wailsController.Action",
		"backend/pkg/actions.wailsController.StreamAction",
	},
}

// aids are the packages of the SDK that run in the host and speak to no plugin.
//
//nolint:gochecknoglobals // The table is the test.
var aids = []string{"log.", "pkg/check/eval.", "pkg/telemetry/"}

// TestEveryCallToAPluginIsInTheTable holds that every write and every session passes the gate, or is in the table with why not. It reads the source of the whole host as this platform builds it.
//
// It cannot see a call by reflection, a call that a file for another platform or behind a build tag makes, a message written to a plugin's connection without a client of the SDK, or a wrapper around a
// send that takes no context. A wrapper of the host's under another name than the method it calls is not reported where it is called, but the send in it is.
func TestEveryCallToAPluginIsInTheTable(t *testing.T) {
	h := loadHost(t)
	why := reasons(t)
	uses := h.uses(t)
	for _, one := range findings(uses, h.asked, sends, why) {
		t.Errorf("%s: %s", one.at, one.text)
	}
	checkNoIdleRow(t, uses, why)
}

// The shapes in which a new lane could reach a plugin past the gate are each reported, by the rules that the host is held to.
func TestEachWayPastTheGateIsReported(t *testing.T) {
	h := loadHost(t)
	at := "backend/pkg/writegate/testdata/lanes/lanes.go "
	rows := map[string]map[string]string{"Mutate": {at + "Mutate": behind}, "CreateSession": {}}
	for _, passes := range []string{"Twice", "Loop", "Jump", "Break", "Literal", "ValueAfterPass", "NoTake", "Good"} {
		rows["Mutate"][at+passes] = gated
	}
	for _, hands := range []string{"BehindTwice", "BehindLoop", "BehindBranches"} {
		rows["Mutate"][at+hands] = behind
	}
	reported := map[string]bool{}
	for _, one := range findings(h.reader().usesOf(t, h.fixture(t, "lanes")), h.asked, rows, reasons(t)) {
		reported[strings.TrimPrefix(one.in, at)] = true
	}
	for _, shape := range []string{
		"Interface", "NamedLikeARead", "Value", "Embedded", "HostInterface", "Expression", "Wrapper", "Adapter", "Twice", "Loop", "Jump", "Break", "Literal", "ValueAfterPass", "NoTake", "BehindTwice", "BehindLoop",
	} {
		assert.True(t, reported[shape], "%s passes unseen", shape)
	}
	assert.False(t, reported["Good"])
	assert.False(t, reported["Mutate"])
	assert.False(t, reported["BehindBranches"])
}

// finding is one use that breaks a rule.
type finding struct{ in, at, text string }

// findings are the uses that no table allows, and the sends that do not take a pass as their row says.
func findings(uses []use, asked map[string]bool, sends map[string]map[string]string, why map[string]string) []finding {
	var found []finding
	for i := range uses {
		one := &uses[i]
		if !one.asks(asked) {
			continue
		}
		rows, sent := sends[one.name]
		text := ""
		row, listed := rows[one.in]
		switch {
		case !sent && why[one.method] == "":
			text = "asks a plugin by a method that is in no table. Can it change a system, or open a session?"
		case !sent:
		case !listed:
			text = fmt.Sprintf("is called where no row of the table says that it passes the gate (%q)", one.in)
		case row == gated && !takesPassBefore(one):
			text = "is called before a pass is taken"
		case (row == gated || row == behind) && !sendsOnce(one, sends):
			text = "can be called more than once for the one pass that is taken"
		}
		if text != "" {
			found = append(found, finding{in: one.in, at: one.at, text: one.method + " " + text})
		}
	}
	return found
}

// asks says that a use can reach a plugin.
func (one *use) asks(asked map[string]bool) bool {
	if slices.ContainsFunc(aids, func(aid string) bool { return strings.HasPrefix(one.method, aid) }) {
		return false
	}
	if one.concrete {
		return sends[one.name] != nil
	}
	return one.sdk || one.speaksSDK && asked[one.name]
}

// reasons is why each method that passes no gate needs none.
func reasons(t *testing.T) map[string]string {
	t.Helper()
	why := map[string]string{}
	for reason, methods := range passes {
		for _, method := range methods {
			require.NotContains(t, why, method, "in two rows")
			require.NotContains(t, sends, method[strings.LastIndex(method, ".")+1:], "in both tables")
			why[method] = reason
		}
	}
	return why
}

// checkNoIdleRow holds that the tables name only what the host still calls.
func checkNoIdleRow(t *testing.T, uses []use, why map[string]string) {
	t.Helper()
	used, seen := map[string]bool{}, map[string]bool{}
	for _, one := range uses {
		used[one.method], seen[one.name+" "+one.in] = true, true
	}
	for method := range why {
		if !used[method] {
			t.Errorf("the table says why %s needs no pass, and nothing calls it", method)
		}
	}
	for method, rows := range sends {
		for in := range rows {
			if !seen[method+" "+in] {
				t.Errorf("the table has a row for %s in %q, where nothing calls it", method, in)
			}
		}
	}
}

// takesPassBefore says that the function around a use is given a pass, and returns where Take refuses it, in a statement of its own that ends before the use.
func takesPassBefore(one *use) bool {
	if one.fn == nil || one.fn.Body == nil {
		return false
	}
	for _, statement := range one.fn.Body.List {
		if statement.End() >= one.pos {
			return false
		}
		check, ok := statement.(*ast.IfStmt)
		if !ok || check.Init == nil || len(check.Body.List) == 0 {
			continue
		}
		if condition, compares := check.Cond.(*ast.BinaryExpr); !compares || condition.Op != token.NEQ {
			continue
		}
		if _, returns := check.Body.List[len(check.Body.List)-1].(*ast.ReturnStmt); returns && takes(check.Init, one.info) {
			return true
		}
	}
	return false
}

func takes(statement ast.Stmt, info *types.Info) bool {
	found := false
	ast.Inspect(statement, func(node ast.Node) bool {
		if selector, ok := node.(*ast.SelectorExpr); ok {
			method, isMethod := info.Uses[selector.Sel].(*types.Func)
			found = found || isMethod && method.FullName() == "("+hostModule+"/backend/pkg/writegate.Pass).Take"
		}
		return true
	})
	return found
}
