// Package netconfig applies the person's network settings (proxy and extra certificate authorities) to the host's own
// outbound HTTP transport.
//
// Two rules hold everywhere in it. Certificate verification is never turned off or narrowed: extra authorities are added to
// the system roots, never in place of them, and a file that cannot be used is reported and skipped, never trusted blindly.
// A proxy the person asked for is never silently dropped: if it cannot be used, requests fail instead of going direct.
package netconfig

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"golang.org/x/net/http/httpproxy"
)

// The proxy modes.
const (
	// ModeNone connects directly and ignores the environment.
	ModeNone = "none"
	// ModeSystem follows the HTTP_PROXY, HTTPS_PROXY and NO_PROXY variables of the process.
	ModeSystem = "system"
	// ModeManual uses the proxy the person entered.
	ModeManual = "manual"
)

const (
	maxCAFiles     = 16
	maxPathLength  = 4096
	maxCAFileBytes = 4 << 20
	maxNoProxy     = 2048
	maxProxyURL    = 2048

	decimalBase = 10
	maxPort     = 65535
)

// Config is what the network settings say.
type Config struct {
	Mode     string
	ProxyURL string
	NoProxy  string
	CAFiles  []string
}

// FromValues reads the values of the network category. A value of the wrong type is the default: the system mode.
func FromValues(values map[string]any) Config {
	text := func(id string) string {
		s, _ := values[id].(string)
		return strings.TrimSpace(s)
	}
	c := Config{Mode: text("proxyMode"), ProxyURL: text("proxyUrl"), NoProxy: text("noProxy"), CAFiles: nil}
	if c.Mode == "" {
		c.Mode = ModeSystem // what the host did before the setting existed
	}
	c.CAFiles, _ = ParseCAFiles(values["caFiles"])
	return c
}

// ParseProxyURL accepts the address of a proxy: a scheme the transport can speak, a host and an optional port, and nothing
// else. Credentials are refused so that no secret sits in the settings file; the system mode carries them in the environment.
func ParseProxyURL(raw string) (*url.URL, error) {
	const problem = "enter a proxy address such as http://proxy.example.com:3128 (http, https, socks5 or socks5h, without a user name, password or path)"
	if raw == "" || len(raw) > maxProxyURL || strings.ContainsAny(raw, " \t\r\n\x00") {
		return nil, errors.New(problem)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New(problem)
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, errors.New(problem)
	}
	if port := u.Port(); port != "" {
		if _, portErr := parsePort(port); portErr != nil {
			return nil, errors.New(problem)
		}
	}
	return u, nil
}

func parsePort(port string) (int, error) {
	n := 0
	for _, r := range port {
		if r < '0' || r > '9' {
			return 0, errors.New("not a port")
		}
		n = n*decimalBase + int(r-'0')
		if n > maxPort {
			return 0, errors.New("not a port")
		}
	}
	if n == 0 {
		return 0, errors.New("not a port")
	}
	return n, nil
}

// CheckNoProxy accepts the bypass list: host names, domains, addresses and networks separated by commas.
func CheckNoProxy(raw string) error {
	if len(raw) > maxNoProxy || strings.ContainsAny(raw, "\r\n\x00") {
		return errors.New("enter host names, domains or networks separated by commas")
	}
	return nil
}

// ParseCAFiles reads the list of certificate files: a list of strings, each an absolute path. Blank entries are dropped.
func ParseCAFiles(value any) ([]string, error) {
	var entries []string
	switch list := value.(type) {
	case nil:
	case []string:
		entries = list
	case []any:
		for _, entry := range list {
			text, ok := entry.(string)
			if !ok {
				return nil, errors.New("write each certificate file as a full path")
			}
			entries = append(entries, text)
		}
	default:
		return nil, errors.New("write each certificate file as a full path")
	}
	var paths []string
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if len(paths) == maxCAFiles {
			return nil, fmt.Errorf("add at most %d certificate files", maxCAFiles)
		}
		if len(entry) > maxPathLength || strings.ContainsRune(entry, 0) || !filepath.IsAbs(entry) {
			return nil, errors.New("write each certificate file as a full path")
		}
		paths = append(paths, entry)
	}
	return paths, nil
}

// CheckCAFile reads a file the way the transport will and reports why it cannot be used. The message names no file content.
func CheckCAFile(path string) error {
	_, err := readCA(path)
	return err
}

func readCA(path string) ([]byte, error) {
	// A named pipe or a device would block or never end when opened: look first, and open only a regular file.
	if before, statErr := os.Stat(path); statErr != nil || !before.Mode().IsRegular() {
		return nil, errors.New("the path is not a file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("the file cannot be opened")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("the path is not a file")
	}
	if info.Size() > maxCAFileBytes {
		return nil, errors.New("the file is too large for a certificate bundle")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxCAFileBytes+1))
	if err != nil || len(data) > maxCAFileBytes {
		return nil, errors.New("the file cannot be read")
	}
	if !x509.NewCertPool().AppendCertsFromPEM(data) {
		return nil, errors.New("the file holds no PEM certificate")
	}
	return data, nil
}

type routeFunc func(*http.Request) (*url.URL, error)

var errManualProxy = errors.New("the proxy in the network settings cannot be used; no request was sent")

// newRoute decides, for one request, which proxy it goes through. A proxy that was asked for and cannot be used is an
// error, never a direct connection. Loopback addresses are never proxied.
func newRoute(c Config, env *httpproxy.Config) routeFunc {
	switch c.Mode {
	case ModeNone, "":
		return func(*http.Request) (*url.URL, error) { return nil, nil }
	case ModeSystem:
		decide := env.ProxyFunc()
		return func(r *http.Request) (*url.URL, error) { return decide(r.URL) }
	case ModeManual:
		if _, err := ParseProxyURL(c.ProxyURL); err != nil || CheckNoProxy(c.NoProxy) != nil {
			return func(*http.Request) (*url.URL, error) { return nil, errManualProxy }
		}
		decide := (&httpproxy.Config{HTTPProxy: c.ProxyURL, HTTPSProxy: c.ProxyURL, NoProxy: c.NoProxy}).ProxyFunc() //nolint:exhaustruct // the other fields are the environment's
		return func(r *http.Request) (*url.URL, error) { return decide(r.URL) }
	default:
		return func(*http.Request) (*url.URL, error) { return nil, errManualProxy }
	}
}

// Controller owns the proxy decision of one transport.
type Controller struct {
	transport *http.Transport
	route     atomic.Pointer[routeFunc]
}

// Install points the transport at the settings. Call it before the transport is used: the certificate authorities are read
// once, here, because a transport reads its TLS configuration while it dials. The proxy follows later calls of SetProxy.
// The errors name the certificate files that were skipped; the system roots stay in force whatever they say.
func Install(t *http.Transport, c Config) (*Controller, []error) {
	ctl := &Controller{transport: t, route: atomic.Pointer[routeFunc]{}}
	route := newRoute(c, environment())
	ctl.route.Store(&route)
	t.Proxy = func(r *http.Request) (*url.URL, error) { return (*ctl.route.Load())(r) }

	var errs []error
	if len(c.CAFiles) > 0 {
		roots, err := x509.SystemCertPool()
		if err != nil {
			return ctl, append(errs, errors.New("the system certificate authorities cannot be read; extra certificates were not added"))
		}
		for _, path := range c.CAFiles {
			data, readErr := readCA(path)
			if readErr != nil {
				errs = append(errs, fmt.Errorf("certificate file %q skipped: %w", path, readErr))
				continue
			}
			roots.AppendCertsFromPEM(data)
		}
		config := &tls.Config{MinVersion: tls.VersionTLS12} //nolint:exhaustruct // verification stays on; this only adds roots
		if t.TLSClientConfig != nil {
			config = t.TLSClientConfig.Clone()
			config.MinVersion = max(config.MinVersion, tls.VersionTLS12)
		}
		config.RootCAs = roots
		t.TLSClientConfig = config
	}
	return ctl, errs
}

// SetProxy applies new proxy settings to requests made from now on, and lets go of connections made through the old ones.
func (c *Controller) SetProxy(cfg Config) {
	route := newRoute(cfg, environment())
	c.route.Store(&route)
	c.transport.CloseIdleConnections()
}

func environment() *httpproxy.Config { return httpproxy.FromEnvironment() }
