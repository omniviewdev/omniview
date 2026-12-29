package ownservers

import (
	"net"
	"net/url"
	"os"
	"strconv"

	"github.com/omniviewdev/omniview/internal/version"
)

const (
	// ServerPort is the port of the application server when built with -tags server.
	ServerPort = 34115
	// ServerHost is the host the application server binds to unless WAILS_SERVER_HOST says another.
	ServerHost = "localhost"
)

// wailsServerAddress is where the server build's own server listens, resolved as Wails resolves it (pkg/application/application_server.go): the
// WAILS_SERVER_HOST and WAILS_SERVER_PORT of the environment over the configured host and port (the e2e harness and the docs run on 34215), and a port
// that is not 1 to 65535 is ignored.
func wailsServerAddress() string {
	host := os.Getenv("WAILS_SERVER_HOST")
	if host == "" {
		host = ServerHost
	}
	port := ServerPort
	if text := os.Getenv("WAILS_SERVER_PORT"); text != "" {
		if parsed, err := strconv.Atoi(text); err == nil && parsed >= 1 && parsed <= maxServerPort {
			port = parsed
		}
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

// maxServerPort is the largest port number.
const maxServerPort = 65535

// Host are the addresses of every server the host listens on now: the application server, the listeners that registered themselves, and the sources.
func Host(sources ...func() []string) []string {
	out := Addresses()
	if version.ServerBuild {
		out = append(out, wailsServerAddress()) // Wails listens there in the server build only
	}
	if address, ok := wailsMCPAddress(); ok && version.MCPBuild {
		out = append(out, address)
	}
	for _, source := range sources {
		out = append(out, source()...)
	}
	return out
}

// Sources are the sources of the servers that are not the application server or registered listeners: the diagnostics endpoint, the host profiler and the Vite
// servers of the dev instances.
func Sources(diagnostics, profiler func() string, vite func() []string) func() []string {
	return func() []string { return append([]string{diagnostics(), profiler()}, vite()...) }
}

// ProfilerAddress is where the host profiler serves pprof while it runs, as host:port taken from the URL of its status (`http://127.0.0.1:<port>/debug/pprof/`); empty
// when it is off, failed to start, or has no address.
func ProfilerAddress(running bool, statusURL string) string {
	if !running {
		return ""
	}
	parsed, err := url.Parse(statusURL)
	if err != nil {
		return ""
	}
	return parsed.Host
}

// wailsMCPAddress is where Wails' own MCP server listens in the -tags mcp development builds (pkg/application/mcp_enabled.go): WAILS_MCP_HOST over 127.0.0.1 and
// WAILS_MCP_PORT over 9099. It is not known for port 0 (the system picks one), and the server is behind a bearer token as well.
func wailsMCPAddress() (string, bool) {
	host := os.Getenv("WAILS_MCP_HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	port := wailsMCPDefaultPort
	if text := os.Getenv("WAILS_MCP_PORT"); text != "" {
		parsed, err := strconv.Atoi(text)
		if err != nil || parsed <= 0 || parsed > maxServerPort {
			return "", false
		}
		port = parsed
	}
	return net.JoinHostPort(host, strconv.Itoa(port)), true
}

// wailsMCPDefaultPort is the port of Wails' MCP server unless WAILS_MCP_PORT says another.
const wailsMCPDefaultPort = 9099
