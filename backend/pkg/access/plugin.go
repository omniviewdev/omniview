package access

import (
	"errors"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// ErrPluginNotAdmitted is what [AuthorizePlugin] answers for a call that the host does not admit for the backend of a plugin.
var ErrPluginNotAdmitted = errors.New("access: the host does not admit this call for the backend of a plugin")

// The operations of the graph that the host admits for the backend of a plugin, as the hub names them to the boundary. They are the reads that the SDK's host graph has, and its watch: nothing else of the
// graph. The linked read, the count of dependents and the statement are not here, whatever the plugin names, and the hub refuses them to this kind of caller once more (it gates the same three before
// it computes a reach), so that no single table decides it. A test of the hub holds this list to the operations it names.
const (
	operationInfo          = "graphquery.Info"
	operationNeighbourhood = "graphquery.Neighbourhood"
	operationHistory       = "graphquery.History"
	operationChanges       = "graphquery.Changes"
	operationFind          = "graphquery.Find"
	operationPath          = "graphquery.Path"
	operationDiff          = "graphquery.Diff"
	operationExplain       = "graphquery.Explain"
	operationCoverage      = "graphquery.Coverage"
	operationCatalog       = "graphquery.Catalog"
	operationActionRuns    = "graphquery.ActionRuns"
	operationWatch         = "graphquery.Watch"
)

// PluginOperations lists the operations of the graph that the host admits for the backend of a plugin, sorted. The list is a copy.
func PluginOperations() []string {
	operations := []string{
		operationInfo, operationNeighbourhood, operationHistory, operationChanges, operationFind, operationPath, operationDiff, operationExplain,
		operationCoverage, operationCatalog, operationActionRuns, operationWatch,
	}
	slices.Sort(operations)
	return operations
}

// AuthorizePlugin says whether the host admits a call for the backend of a plugin: one of the operations of [PluginOperations], and only on a connection of the plugin the process was started for, or
// on none, which the reach then expands through the connections of that plugin and no other. Every other operation is refused, and so is every other plugin, whatever the operation: the rule of the
// plugin ([extentOf]) is the connections of its own plugin, and a call that names another is refused here before the reach is asked, so that it learns nothing of what exists there. What a plugin is admitted for
// is no grant: the reach of the call, and the hub, hold every answer to what the plugin may read. A call of any other kind is not a plugin's and is refused.
func AuthorizePlugin(caller invocation.Principal, operation string, target invocation.Target) error {
	plugin := caller.Plugin()
	if caller.Kind() != invocation.KindPlugin || plugin == "" || !admittedForPlugin(operation) {
		return ErrPluginNotAdmitted
	}
	if target.Provider == "" && target.Connection == "" {
		return nil
	}
	if target.Provider != plugin || target.Connection == "" {
		return ErrPluginNotAdmitted
	}
	return nil
}

func admittedForPlugin(operation string) bool {
	switch operation {
	case operationInfo, operationNeighbourhood, operationHistory, operationChanges, operationFind, operationPath, operationDiff, operationExplain,
		operationCoverage, operationCatalog, operationActionRuns, operationWatch:
		return true
	}
	return false
}
