package ownservers

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/internal/version"
)

// The application server is where Wails binds it: WAILS_SERVER_HOST and WAILS_SERVER_PORT override the configured host and port (the e2e harness and the
// docs run on 34215), and a port that is not one is ignored as Wails ignores it.
func TestTheApplicationServerIsWhereWailsBindsIt(t *testing.T) {
	t.Setenv("WAILS_SERVER_HOST", "") // what the environment holds is not the test's
	t.Setenv("WAILS_SERVER_PORT", "")
	assert.Equal(t, "localhost:34115", wailsServerAddress(), "the control: the configured address")
	t.Setenv("WAILS_SERVER_PORT", "34215")
	assert.Equal(t, "localhost:34215", wailsServerAddress())
	t.Setenv("WAILS_SERVER_HOST", "0.0.0.0")
	assert.Equal(t, "0.0.0.0:34215", wailsServerAddress())
	t.Setenv("WAILS_SERVER_PORT", "70000")
	assert.Equal(t, "0.0.0.0:34115", wailsServerAddress(), "a port out of range is ignored")
	t.Setenv("WAILS_SERVER_PORT", "abc")
	assert.Equal(t, "0.0.0.0:34115", wailsServerAddress())
}

// Wails listens on the application server's address in the server build only: in the native build a user's service on that port is not the host's.
func TestTheApplicationServerIsAnOwnServerInTheServerBuildOnly(t *testing.T) {
	t.Setenv("WAILS_SERVER_HOST", "")
	t.Setenv("WAILS_SERVER_PORT", "")
	if version.ServerBuild {
		assert.Contains(t, Host(), "localhost:34115")
		return
	}
	assert.NotContains(t, Host(), "localhost:34115")
	assert.NotContains(t, Host(), wailsServerAddress())
}

func TestEveryListenerThatRegisteredItselfIsAnOwnServer(t *testing.T) {
	remove := Add("127.0.0.1:45671")
	servers := Host(func() []string { return []string{"127.0.0.1:45672"} })
	assert.Contains(t, servers, "127.0.0.1:45671")
	assert.Contains(t, servers, "127.0.0.1:45672")
	remove()
	assert.NotContains(t, Host(), "127.0.0.1:45671")
}

// Wails' own MCP server, compiled in with -tags mcp, listens where WAILS_MCP_HOST and WAILS_MCP_PORT say (9099 by default).
func TestWailsMCPServerIsAnOwnServerInTheBuildsThatHaveIt(t *testing.T) {
	t.Setenv("WAILS_MCP_HOST", "")
	t.Setenv("WAILS_MCP_PORT", "")
	address, ok := wailsMCPAddress()
	assert.True(t, ok)
	assert.Equal(t, "127.0.0.1:9099", address)
	t.Setenv("WAILS_MCP_PORT", "9100")
	address, _ = wailsMCPAddress()
	assert.Equal(t, "127.0.0.1:9100", address)
	t.Setenv("WAILS_MCP_PORT", "0")
	_, ok = wailsMCPAddress()
	assert.False(t, ok, "a free port is not known")
	t.Setenv("WAILS_MCP_PORT", "")
	if version.MCPBuild {
		assert.Contains(t, Host(), "127.0.0.1:9099")
		return
	}
	assert.NotContains(t, Host(), "127.0.0.1:9099", "the native build has no such server")
}
