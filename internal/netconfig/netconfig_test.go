package netconfig

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/net/http/httpproxy"
)

func request(t *testing.T, target string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, target, http.NoBody)
	require.NoError(t, err)
	return req
}

func TestParseProxyURL(t *testing.T) {
	for _, ok := range []string{"http://proxy.corp:3128", "https://proxy.corp", "socks5://127.0.0.1:1080", "socks5h://proxy.corp:1080"} {
		u, err := ParseProxyURL(ok)
		require.NoError(t, err, ok)
		require.NotEmpty(t, u.Host)
	}
	for _, bad := range []string{
		"", "proxy.corp:3128", "ftp://proxy.corp", "file:///etc/passwd", "http://", "http://user:secret@proxy.corp:3128",
		"http://proxy.corp/path", "http://proxy.corp?x=1", "http://proxy.corp:99999", "http://pro xy", "http://proxy.corp\n",
	} {
		_, err := ParseProxyURL(bad)
		require.Error(t, err, bad)
		require.NotContains(t, err.Error(), "secret", "an error never echoes proxy credentials")
	}
}

func TestParseCAFiles(t *testing.T) {
	dir := t.TempDir()
	one, two := filepath.Join(dir, "a.pem"), filepath.Join(dir, "b b.pem")
	for _, list := range []any{[]string{" " + one + " ", "", two}, []any{one, "  ", two}} {
		paths, err := ParseCAFiles(list)
		require.NoError(t, err)
		require.Equal(t, []string{one, two}, paths)
	}

	for _, empty := range []any{nil, []string{}, []any{}} {
		paths, err := ParseCAFiles(empty)
		require.NoError(t, err)
		require.Empty(t, paths)
	}

	tooMany := make([]string, maxCAFiles+1)
	for i := range tooMany {
		tooMany[i] = one
	}
	for _, bad := range []any{[]string{"relative/ca.pem"}, []string{"~/ca.pem"}, []string{one + "\x00"}, []string{strings.Repeat("/a", 4096)}, tooMany, []any{one, 3}, one, 7} {
		_, err := ParseCAFiles(bad)
		require.Error(t, err, bad)
	}
}

func TestProxyRouting(t *testing.T) {
	env := &httpproxy.Config{HTTPProxy: "http://env.proxy:1", HTTPSProxy: "http://env.proxy:1"}
	get := func(c Config, target string) (*url.URL, error) { return newRoute(c, env)(request(t, target)) }

	none, err := get(Config{Mode: ModeNone}, "https://registry.example.com/")
	require.NoError(t, err)
	require.Nil(t, none, "none ignores the environment")

	system, err := get(Config{Mode: ModeSystem}, "https://registry.example.com/")
	require.NoError(t, err)
	require.Equal(t, "env.proxy:1", system.Host)

	manual := Config{Mode: ModeManual, ProxyURL: "http://corp.proxy:3128", NoProxy: "internal.corp,.svc.local,10.0.0.0/8"}
	for target, want := range map[string]string{
		"https://registry.example.com/": "corp.proxy:3128",
		"http://registry.example.com/":  "corp.proxy:3128",
		"https://internal.corp/":        "",
		"https://api.svc.local/":        "",
		"https://10.1.2.3/":             "",
		"http://localhost:8080/":        "",
		"http://127.0.0.1:9/":           "",
	} {
		got, routeErr := get(manual, target)
		require.NoError(t, routeErr, target)
		if want == "" {
			require.Nil(t, got, target)
		} else {
			require.NotNil(t, got, target)
			require.Equal(t, want, got.Host, target)
		}
	}
}

func TestManualProxyFailsClosed(t *testing.T) {
	env := &httpproxy.Config{}
	for _, c := range []Config{{Mode: ModeManual}, {Mode: ModeManual, ProxyURL: "not a url"}, {Mode: "bogus"}} {
		got, err := newRoute(c, env)(request(t, "https://registry.example.com/"))
		require.Error(t, err, "a proxy that was asked for and cannot be used must not become a direct connection: %+v", c)
		require.Nil(t, got)
	}
}

func TestFromValues(t *testing.T) {
	c := FromValues(map[string]any{"proxyMode": "manual", "proxyUrl": " http://p:1 ", "noProxy": "a.b", "caFiles": []string{"/x/y.pem", "/z.pem"}})
	require.Equal(t, Config{Mode: ModeManual, ProxyURL: "http://p:1", NoProxy: "a.b", CAFiles: []string{"/x/y.pem", "/z.pem"}}, c)
	require.Equal(t, Config{Mode: ModeSystem}, FromValues(nil))
	require.Equal(t, ModeSystem, FromValues(map[string]any{"proxyMode": 3}).Mode)
}

// selfSigned is a certificate for 127.0.0.1 that is not the one httptest serves.
func selfSigned(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "other"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func writeCert(t *testing.T, server *httptest.Server, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	block := &pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}
	require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(block), 0o600))
	return path
}

func TestExtraCertificatesAreTrustedAndVerificationStaysOn(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer server.Close()
	other := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	other.TLS = &tls.Config{Certificates: []tls.Certificate{selfSigned(t)}, MinVersion: tls.VersionTLS12}
	other.StartTLS()
	defer other.Close()

	plain := &http.Transport{}
	_, err := (&http.Client{Transport: plain}).Get(server.URL)
	require.Error(t, err, "baseline: an unknown authority is refused")

	transport := &http.Transport{}
	_, errs := Install(transport, Config{Mode: ModeNone, CAFiles: []string{writeCert(t, server, "ca.pem")}})
	require.Empty(t, errs)
	require.False(t, transport.TLSClientConfig.InsecureSkipVerify)
	require.GreaterOrEqual(t, transport.TLSClientConfig.MinVersion, uint16(tls.VersionTLS12))

	client := &http.Client{Transport: transport}
	resp, err := client.Get(server.URL)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	_, err = client.Get(other.URL)
	require.Error(t, err, "trusting one extra certificate trusts no other server")
	var unknown x509.UnknownAuthorityError
	require.ErrorAs(t, err, &unknown)
}

func TestUnusableCertificateFilesAreReportedAndSkipped(t *testing.T) {
	dir := t.TempDir()
	notPEM := filepath.Join(dir, "junk.pem")
	require.NoError(t, os.WriteFile(notPEM, []byte("hello"), 0o600))
	huge := filepath.Join(dir, "huge.pem")
	require.NoError(t, os.WriteFile(huge, make([]byte, maxCAFileBytes+1), 0o600))
	missing := filepath.Join(dir, "missing.pem")

	transport := &http.Transport{}
	_, errs := Install(transport, Config{Mode: ModeNone, CAFiles: []string{notPEM, huge, missing, dir}})
	require.Len(t, errs, 4)
	for _, err := range errs {
		require.NotContains(t, err.Error(), "hello")
	}
	require.False(t, transport.TLSClientConfig.InsecureSkipVerify)
	require.NotNil(t, transport.TLSClientConfig.RootCAs, "the system roots remain when a file is unusable")
}

func TestValidateCAFile(t *testing.T) {
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()
	good := writeCert(t, server, "ca.pem")
	require.NoError(t, CheckCAFile(good))
	require.Error(t, CheckCAFile(filepath.Join(t.TempDir(), "none.pem")))
	require.Error(t, CheckCAFile(t.TempDir()))
}

func TestNamedPipeIsRefusedWithoutOpeningIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pipe.pem")
	require.NoError(t, syscall.Mkfifo(path, 0o600))
	done := make(chan error, 1)
	go func() { done <- CheckCAFile(path) }()
	select {
	case err := <-done:
		require.Error(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("opening a named pipe blocked")
	}
}

func TestProxyChangesApplyLive(t *testing.T) {
	transport := &http.Transport{}
	ctl, errs := Install(transport, Config{Mode: ModeNone})
	require.Empty(t, errs)
	require.Nil(t, transport.TLSClientConfig, "without extra certificates the TLS configuration is left as it was")

	got, err := transport.Proxy(request(t, "https://registry.example.com/"))
	require.NoError(t, err)
	require.Nil(t, got)

	ctl.SetProxy(Config{Mode: ModeManual, ProxyURL: "http://corp.proxy:3128"})
	got, err = transport.Proxy(request(t, "https://registry.example.com/"))
	require.NoError(t, err)
	require.Equal(t, "corp.proxy:3128", got.Host)
}
