package mcprelay

import "github.com/modelcontextprotocol/go-sdk/mcp"

// The five tools of the catalog are listed by every generation of the server, beside the published tools. They are no
// published tool: no policy row names them, the settings do not list them, and each entry that they tell of, describe or
// call is judged by the policy of the tool that runs it. The relay's own switch governs them as it governs the rest.

// isCatalogTool says whether name is one of the five. No other tool is offered under it.
func isCatalogTool(name string) bool {
	switch name {
	case searchToolName, describeToolName, callReadToolName, callToolName, connectionsToolName:
		return true
	}
	return false
}

// addCatalogTools gives server the five tools.
func (r *Relay) addCatalogTools(server *mcp.Server) {
	server.AddTool(searchCatalogTool(), r.searchCatalog)
	server.AddTool(describeCatalogTool(), r.describeCatalog)
	server.AddTool(callReadCatalogTool(), r.callEntryRead)
	server.AddTool(callCatalogTool(), r.callAnyEntry)
	server.AddTool(connectionsCatalogTool(), r.listCatalogConnections)
}
