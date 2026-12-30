//go:build mcp && !ios && !android

package version

// MCPBuild says whether Wails' own MCP server is compiled in (the -tags mcp development builds).
const MCPBuild = true
