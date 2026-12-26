package visualassets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const artworkURL = "https://raw.githubusercontent.com/grafana/helm-charts/main/charts/grafana/logo.svg"

const artworkSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><circle cx="4" cy="4" r="4" fill="#f60"/></svg>`

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func clientServing(calls *atomic.Int32, status int, body []byte) *http.Client {
	client := newArtworkClient(nil)
	client.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{
			StatusCode: status, ContentLength: -1, Body: io.NopCloser(bytes.NewReader(body)),
			Header: http.Header{"Location": []string{"https://raw.githubusercontent.com/a/b/c/redirected.png"}},
		}, nil
	})
	return client
}

func TestArtworkURLPolicy(t *testing.T) {
	for _, raw := range []string{
		artworkURL,
		"https://raw.githubusercontent.com/prometheus/prometheus.github.io/master/assets/prometheus_logo-cb55bb5c346.png",
		"https://github.com/kubernetes/kubernetes/blob/master/logo/logo.png?raw=true",
		"https://avatars.githubusercontent.com/u/13629408?s=200&v=4",
		"https://charts.example.org:443/logo%20big.svg",
		"https://s3.amazonaws.com/bucket/logo.png",
		"https://bücher.de/logo.png",
	} {
		require.True(t, approvedArtworkURL(raw), raw)
	}
	for _, raw := range []string{
		"http://raw.githubusercontent.com/a/b/main/logo.png",
		"https://user@raw.githubusercontent.com/a/b/main/logo.png",
		"https://user:word@raw.githubusercontent.com/a/b/main/logo.png",
		"https://raw.githubusercontent.com:8443/a/b/main/logo.png",
		"https://raw.githubusercontent.com/a/b/main/logo.png#x",
		"https://gitlab.com/a/logo.png?private_token=glpat-aaaaaaaaaaaaaaaaaaaa",
		"https://raw.githubusercontent.com/",
		"https://127.0.0.1/logo.png", "https://127.1/logo.png", "https://0x7f000001/logo.png", "https://2130706433/logo.png",
		"https://169.254.169.254/latest/meta-data", "https://[::1]/logo.png", "https://[fe80::1%25en0]/logo.png",
		"https://localhost/logo.png", "https://printer.local/logo.png", "https://metadata.google.internal/logo.png", "https://harbor.corp./logo.png",
		"https://10.0.0.７/a.png", "https://169.254.169.２54/latest", "https://１0.0.0.7/a.png", "https://8.8.8.8/a.png", "https://1。1。1。1/a.png",
		"https://vault.ｉnternal/a.png", "https://vault.interna\u00adl/a.png", "https://vault.internal./a.png", "https://vault%2einternal/a.png",
		"https://nas.home.arpa/a.png", "https://api.default.svc/a.png", "https://a.onion/a.png", "https://com/a.png", "https://co.uk/a.png", "https://evil_.dev/a.png",
		"https://server/logo.png", "https:///logo.png", "https:logo.png", "//evil.dev/logo.png",
		"file:///etc/passwd", "data:image/png;base64,AAAA", "ftp://evil.dev/logo.png", "javascript:alert(1)", "",
		"https://evil.dev/" + strings.Repeat("a", artworkMaxURLBytes),
	} {
		require.False(t, approvedArtworkURL(raw), raw)
	}
}

func TestArtworkIsDialledOnlyAtPublicAddresses(t *testing.T) {
	for _, address := range []string{"185.199.108.133:443", "[2606:50c0:8000::154]:443"} {
		require.NoError(t, publicOnly("tcp", address, nil), address)
	}
	for _, address := range []string{
		"127.0.0.1:443", "169.254.169.254:443", "168.63.129.16:443", "10.1.0.1:443", "172.16.0.1:443", "192.168.1.1:443", "100.100.100.200:443",
		"0.0.0.0:443", "224.0.0.1:443", "[::1]:443", "[::ffff:192.168.0.1]:443", "[fd00:ec2::254]:443", "[fe80::1%en0]:443", "[64:ff9b::a01:1]:443",
		"185.199.108.133:80", "185.199.108.133:6443", "not an address",
	} {
		require.ErrorIs(t, publicOnly("tcp", address, nil), errArtworkDestination, address)
	}
}

// The real client, against a real server of this machine: the last check stands where the connection is made.
func TestArtworkClientNeverReachesThisMachine(t *testing.T) {
	var asked atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Add(1) }))
	defer server.Close()
	client := newArtworkClient(nil)
	way, ok := client.Transport.(artworkTransport)
	require.True(t, ok)
	direct, ok := way.direct.(*http.Transport)
	require.True(t, ok)
	_, err := direct.DialContext(t.Context(), "tcp", server.Listener.Addr().String())
	require.ErrorIs(t, err, errArtworkDestination)
	_, err = direct.DialContext(t.Context(), "tcp", "localhost:443")
	require.ErrorIs(t, err, errArtworkDestination, "a name is checked by the address it leads to")
	require.Zero(t, asked.Load())
}

func TestArtworkThroughAProxyRefusesNamesOfThisNetwork(t *testing.T) {
	proxy := &url.URL{Scheme: "http", Host: "10.0.0.1:3128"}
	answers := map[string][]netip.Addr{
		"public.dev": {netip.MustParseAddr("185.199.108.133")},
		"mixed.dev":  {netip.MustParseAddr("185.199.108.133"), netip.MustParseAddr("10.0.0.7")},
	}
	var through []string
	way := artworkTransport{
		proxy: func(*http.Request) (*url.URL, error) { return proxy, nil },
		lookup: func(_ context.Context, _, host string) ([]netip.Addr, error) {
			if found, ok := answers[host]; ok {
				return found, nil
			}
			return nil, errors.New("no such host")
		},
		direct: roundTrip(func(*http.Request) (*http.Response, error) { t.Fatal("went around the proxy"); return nil, nil }),
		proxied: roundTrip(func(r *http.Request) (*http.Response, error) {
			through = append(through, r.URL.Host)
			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
		}),
	}
	ask := func(raw string) error {
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, raw, nil)
		require.NoError(t, err)
		response, err := way.RoundTrip(request)
		if err == nil {
			_ = response.Body.Close()
		}
		return err
	}
	require.NoError(t, ask("https://public.dev/a.png"))
	require.NoError(t, ask("https://only-the-proxy-knows.dev/a.png"))
	require.ErrorIs(t, ask("https://mixed.dev/a.png"), errArtworkDestination)
	require.ErrorIs(t, ask("https://10.0.0.7/a.png"), errArtworkDestination)
	require.Equal(t, []string{"public.dev", "only-the-proxy-knows.dev"}, through)

	way.proxy = func(*http.Request) (*url.URL, error) { return nil, errors.New("the proxy cannot be used") }
	require.Error(t, ask("https://public.dev/a.png"), "never direct when a proxy was asked for")
	require.Len(t, through, 2)
}

// leading answers each address with the one it leads to, and the last with a picture.
func leading(leads map[string]string, asked *[]*http.Request) *http.Client {
	client := newArtworkClient(nil)
	client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		*asked = append(*asked, r)
		if to, ok := leads[r.URL.String()]; ok {
			return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {to}, "Set-Cookie": {"a=b"}}, Body: http.NoBody, Request: r}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, ContentLength: -1, Body: io.NopCloser(strings.NewReader(artworkSVG)), Request: r}, nil
	})
	return client
}

func TestArtworkRedirects(t *testing.T) {
	const first = "https://github.com/a/b/raw/main/logo.svg"
	var asked []*http.Request
	data, err := fetchArtwork(t.Context(), leading(map[string]string{first: artworkURL}, &asked), first)
	require.NoError(t, err)
	require.Equal(t, artworkSVG, string(data))
	require.Len(t, asked, 2)
	for _, request := range asked {
		for _, private := range []string{"Cookie", "Authorization", "Referer"} {
			require.Empty(t, request.Header.Values(private), private)
		}
		require.Equal(t, "Omniview", request.UserAgent())
	}

	for _, to := range []string{"http://github.com/a.svg", "https://169.254.169.254/latest", "https://localhost/a.svg", "https://user:word@github.com/a.svg", "https://github.com:8443/a.svg", "file:///etc/passwd"} {
		asked = nil
		_, err = fetchArtwork(t.Context(), leading(map[string]string{first: to}, &asked), first)
		require.Error(t, err, to)
		require.Len(t, asked, 1, to)
	}

	asked = nil
	_, err = fetchArtwork(t.Context(), leading(map[string]string{first: first}, &asked), first)
	require.ErrorIs(t, err, errArtworkDestination)
	require.Len(t, asked, 1+artworkMaxRedirects)
}

func TestArtworkOfAPageOfGitHubIsItsFile(t *testing.T) {
	for raw, file := range map[string]string{
		"https://github.com/kyverno/kyverno/blob/main/img/logo.png": "https://raw.githubusercontent.com/kyverno/kyverno/main/img/logo.png",
		"https://github.com/kyverno/kyverno/raw/main/img/logo.png":  "https://github.com/kyverno/kyverno/raw/main/img/logo.png",
		"https://github.com/kyverno.png":                            "https://github.com/kyverno.png",
		"https://gitlab.com/a/b/blob/main/logo.png":                 "https://gitlab.com/a/b/blob/main/logo.png",
	} {
		require.Equal(t, file, fileOf(raw))
	}
}

func TestFetchArtworkRefusesFailuresAndOversize(t *testing.T) {
	for name, test := range map[string]struct {
		status int
		body   []byte
	}{
		"not found":        {http.StatusNotFound, nil},
		"oversized stream": {http.StatusOK, make([]byte, maxBitmapBytes+1)},
	} {
		var calls atomic.Int32
		_, err := fetchArtwork(t.Context(), clientServing(&calls, test.status, test.body), artworkURL)
		require.Error(t, err, name)
		require.Equal(t, int32(1), calls.Load(), name)
	}
	var calls atomic.Int32
	_, err := fetchArtwork(t.Context(), clientServing(&calls, http.StatusOK, []byte(artworkSVG)), "https://10.0.0.1/a/b/c/d.png")
	require.ErrorIs(t, err, errArtworkDestination)
	require.Zero(t, calls.Load())
}

func TestRemoteResolvesInBackgroundCachesAndPersists(t *testing.T) {
	assets, err := Open(t.TempDir())
	require.NoError(t, err)
	defer assets.Close()
	dir := t.TempDir()
	var enabled atomic.Bool
	var calls atomic.Int32
	client := clientServing(&calls, http.StatusOK, []byte(artworkSVG))
	remote, err := NewRemote(RemoteOptions{Store: assets, Dir: dir, Enabled: enabled.Load, Client: client})
	require.NoError(t, err)

	_, ok := remote.Resolve(t.Context(), artworkURL)
	require.False(t, ok)
	time.Sleep(20 * time.Millisecond)
	require.Zero(t, calls.Load(), "nothing is fetched while remote artwork is off")

	enabled.Store(true)
	ready := make(chan Asset, 1)
	cancel := remote.Subscribe(func(raw string, a Asset) {
		require.Equal(t, artworkURL, raw)
		ready <- a
	})
	defer cancel()
	_, ok = remote.Resolve(t.Context(), artworkURL)
	require.False(t, ok, "the first resolve never waits on the network")
	var asset Asset
	select {
	case asset = <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("artwork was not delivered")
	}
	got, ok := remote.Resolve(t.Context(), artworkURL)
	require.True(t, ok)
	require.Equal(t, asset, got)
	_, ok = assets.Lookup(asset.ID)
	require.True(t, ok)
	require.Equal(t, int32(1), calls.Load())

	_, ok = remote.Resolve(t.Context(), "https://10.0.0.1/a/b/c/d.png")
	require.False(t, ok)
	remote.Close()

	// A restart answers from the disk index without a request.
	var restarted atomic.Int32
	again, err := NewRemote(RemoteOptions{Store: assets, Dir: dir, Enabled: enabled.Load, Client: clientServing(&restarted, http.StatusOK, nil)})
	require.NoError(t, err)
	defer again.Close()
	got, ok = again.Resolve(t.Context(), artworkURL)
	require.True(t, ok)
	require.Equal(t, asset, got)
	enabled.Store(false)
	_, ok = again.Resolve(t.Context(), artworkURL)
	require.False(t, ok, "turning the setting off hides cached artwork too")
	time.Sleep(20 * time.Millisecond)
	require.Zero(t, restarted.Load())
}

// switchable serves the current body, or a 404 while it is nil.
type switchable struct {
	calls atomic.Int32
	body  atomic.Pointer[[]byte]
}

func (s *switchable) client() *http.Client {
	client := newArtworkClient(nil)
	client.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		s.calls.Add(1)
		body := s.body.Load()
		if body == nil {
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(bytes.NewReader(nil))}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, ContentLength: -1, Body: io.NopCloser(bytes.NewReader(*body))}, nil
	})
	return client
}

func (s *switchable) serve(body string) {
	data := []byte(body)
	s.body.Store(&data)
}

func TestRemoteRetriesMissesAndRefreshesItselfReportingThroughSubscribe(t *testing.T) {
	assets, err := Open(t.TempDir())
	require.NoError(t, err)
	defer assets.Close()
	server := &switchable{}
	remote, err := newRemote(RemoteOptions{Store: assets, Dir: t.TempDir(), Enabled: func() bool { return true }, Client: server.client()},
		150*time.Millisecond, 50*time.Millisecond)
	require.NoError(t, err)
	defer remote.Close()
	arrived := make(chan Asset, 4)
	defer remote.Subscribe(func(_ string, a Asset) { arrived <- a })()
	receive := func() Asset {
		t.Helper()
		select {
		case a := <-arrived:
			return a
		case <-time.After(5 * time.Second):
			t.Fatal("no artwork reported")
			return Asset{}
		}
	}

	_, ok := remote.Resolve(t.Context(), artworkURL)
	require.False(t, ok)
	require.Eventually(t, func() bool { return server.calls.Load() >= 1 }, 5*time.Second, time.Millisecond)
	// The publisher fixes the icon; the miss is retried without another Resolve.
	server.serve(artworkSVG)
	first := receive()
	got, ok := remote.Resolve(t.Context(), artworkURL)
	require.True(t, ok)
	require.Equal(t, first, got)

	// The publisher changes the icon; the success is refreshed after its TTL.
	server.serve(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><rect width="8" height="8" fill="#06f"/></svg>`)
	second := receive()
	require.NotEqual(t, first.ID, second.ID)

	// A failed refresh keeps serving the last good image and reports nothing.
	server.body.Store(nil)
	calls := server.calls.Load()
	require.Eventually(t, func() bool { return server.calls.Load() > calls }, 5*time.Second, time.Millisecond)
	got, ok = remote.Resolve(t.Context(), artworkURL)
	require.True(t, ok)
	require.Equal(t, second, got)
	select {
	case a := <-arrived:
		t.Fatalf("a failed refresh reported %v", a)
	case <-time.After(20 * time.Millisecond):
	}
}

func TestRemoteFetchesEveryResolvedURLWithoutDropping(t *testing.T) {
	assets, err := Open(t.TempDir())
	require.NoError(t, err)
	defer assets.Close()
	server := &switchable{}
	server.serve(artworkSVG)
	remote, err := NewRemote(RemoteOptions{Store: assets, Dir: t.TempDir(), Enabled: func() bool { return true }, Client: server.client()})
	require.NoError(t, err)
	defer remote.Close()
	var reported atomic.Int32
	defer remote.Subscribe(func(string, Asset) { reported.Add(1) })()

	const urls = 100 // more than the fetchers can take at once
	for i := range urls {
		_, ok := remote.Resolve(t.Context(), fmt.Sprintf("https://raw.githubusercontent.com/a/b/main/icon-%d.svg", i))
		require.False(t, ok)
	}
	require.Eventually(t, func() bool { return reported.Load() == urls }, time.Minute, 5*time.Millisecond)
	require.Equal(t, int32(urls), server.calls.Load(), "each URL is fetched once")
}

func TestRemoteDoesNotRefreshWhileDisabled(t *testing.T) {
	assets, err := Open(t.TempDir())
	require.NoError(t, err)
	defer assets.Close()
	dir := t.TempDir()
	// A URL resolved earlier and never fetched is due at once, but the setting is off.
	index, err := json.Marshal(map[string]remoteEntry{artworkURL: {Used: time.Now()}})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, remoteIndexFile), index, 0o600))
	server := &switchable{}
	server.serve(artworkSVG)
	var enabled atomic.Bool
	remote, err := NewRemote(RemoteOptions{Store: assets, Dir: dir, Enabled: enabled.Load, Client: server.client()})
	require.NoError(t, err)
	defer remote.Close()
	time.Sleep(30 * time.Millisecond)
	require.Zero(t, server.calls.Load())

	enabled.Store(true)
	remote.Resolve(t.Context(), artworkURL)
	require.Eventually(t, func() bool { return server.calls.Load() == 1 }, 5*time.Second, time.Millisecond,
		"the engine resolving again after the setting is turned on starts the fetch")
}

func TestRemoteAsksADeadAddressLessAndLess(t *testing.T) {
	r := &Remote{missTTL: time.Hour, successTTL: 7 * 24 * time.Hour}
	now := time.Now()
	for failures, hours := range map[int]int{1: 1, 2: 2, 3: 4, 4: 8, 5: 16, 40: 16} {
		require.Equal(t, time.Duration(hours)*time.Hour, r.dueIn(remoteEntry{Checked: now, Failures: failures}, false, now), "%d failures", failures)
		require.Equal(t, time.Duration(hours)*time.Hour, r.dueIn(remoteEntry{Checked: now, Failures: failures}, true, now), "%d failures after a good one", failures)
	}
	require.Equal(t, 7*24*time.Hour, r.dueIn(remoteEntry{Checked: now}, true, now))
}

func TestRemoteAsksNothingOfAnEarlierRunAndStopsWhenTurnedOff(t *testing.T) {
	assets, err := Open(t.TempDir())
	require.NoError(t, err)
	defer assets.Close()
	dir := t.TempDir()
	index, err := json.Marshal(map[string]remoteEntry{artworkURL: {Used: time.Now().Add(-time.Hour)}})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, remoteIndexFile), index, 0o600))
	var enabled atomic.Bool
	enabled.Store(true)
	var calls atomic.Int32
	release := make(chan struct{})
	client := newArtworkClient(nil)
	client.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		<-release
		return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
	})
	remote, err := NewRemote(RemoteOptions{Store: assets, Dir: dir, Enabled: enabled.Load, Client: client})
	require.NoError(t, err)
	defer remote.Close()
	time.Sleep(30 * time.Millisecond)
	require.Zero(t, calls.Load(), "nobody looks at it in this run")

	for i := range 50 {
		for range 3 { // one request for one address, however often it is resolved
			remote.Resolve(t.Context(), fmt.Sprintf("https://icons.dev/icon-%d.svg", i))
		}
	}
	require.Eventually(t, func() bool { return calls.Load() == remotePerHost }, 5*time.Second, time.Millisecond)
	time.Sleep(20 * time.Millisecond)
	require.Equal(t, int32(remotePerHost), calls.Load(), "a few at a time")
	enabled.Store(false)
	close(release)
	time.Sleep(50 * time.Millisecond)
	require.Equal(t, int32(remotePerHost), calls.Load(), "what waited its turn is not sent any more")
}

// What is asked for is what was checked, whatever way the name was written.
func TestArtworkIsAskedForInOneForm(t *testing.T) {
	for raw, asked := range map[string]string{
		"https://ICONS.Dev.:443/A.png":  "https://icons.dev/A.png",
		"https://ｉcons.dev/a.png":       "https://icons.dev/a.png",
		"https://ico\u00adns.dev/a.png": "https://icons.dev/a.png",
		"https://bücher.de/a.png":       "https://xn--bcher-kva.de/a.png",
	} {
		var seen []*http.Request
		_, err := fetchArtwork(t.Context(), leading(nil, &seen), raw)
		require.NoError(t, err, raw)
		require.Equal(t, asked, seen[0].URL.String())
		require.Equal(t, seen[0].URL.Host, seen[0].Host)
		again, ok := canonicalArtwork(asked)
		require.True(t, ok)
		require.Equal(t, asked, again.String())
		// And a redirect to it.
		seen = nil
		_, err = fetchArtwork(t.Context(), leading(map[string]string{"https://icons.dev/first.png": raw}, &seen), "https://icons.dev/first.png")
		require.NoError(t, err, raw)
		require.Equal(t, asked, seen[1].URL.String())
	}
	var seen []*http.Request
	_, err := fetchArtwork(t.Context(), leading(map[string]string{"https://icons.dev/first.png": "https://icons.dev/" + strings.Repeat("a", artworkMaxURLBytes)}, &seen), "https://icons.dev/first.png")
	require.ErrorIs(t, err, errArtworkDestination, "a redirect has the limits of a first address")
}

// A real proxy on this computer sees every name that leaves, as the transport writes it.
func TestAProxyIsAskedOnlyForPublicNames(t *testing.T) {
	var asked []string
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.Method+" "+r.Host)
		mu.Unlock()
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer server.Close()
	proxy, err := url.Parse(server.URL)
	require.NoError(t, err)
	client := newArtworkClient(&http.Transport{Proxy: http.ProxyURL(proxy)})
	way, ok := client.Transport.(artworkTransport)
	require.True(t, ok)
	way.lookup = func(context.Context, string, string) ([]netip.Addr, error) { return nil, errors.New("no such host") }
	client.Transport = way
	for _, raw := range []string{
		"https://10.0.0.７/x.png", "https://169.254.169.２54/latest", "https://vault.ｉnternal/x.png", "https://vault.interna\u00adl/x.png", "https://metadata/x.png", "https://8.8.8.8/x.png",
	} {
		_, err = fetchArtwork(t.Context(), client, raw)
		require.ErrorIs(t, err, errArtworkDestination, raw)
	}
	require.Empty(t, asked)
	_, err = fetchArtwork(t.Context(), client, "https://ｉcons.dev/x.png")
	require.Error(t, err)
	require.Equal(t, []string{"CONNECT icons.dev:443"}, asked)
}

func TestTheProxyThatWasChosenIsTheOneThatIsAsked(t *testing.T) {
	answers := 0
	client := newArtworkClient(&http.Transport{Proxy: func(*http.Request) (*url.URL, error) {
		answers++
		if answers == 1 {
			return &url.URL{Scheme: "http", Host: "127.0.0.1:1"}, nil
		}
		return nil, nil // the person chose none meanwhile
	}})
	way, ok := client.Transport.(artworkTransport)
	require.True(t, ok)
	way.lookup = func(context.Context, string, string) ([]netip.Addr, error) { return nil, errors.New("no such host") }
	dialled := ""
	proxied, ok := way.proxied.(*http.Transport)
	require.True(t, ok)
	proxied.DialContext = func(_ context.Context, _, address string) (net.Conn, error) {
		dialled = address
		return nil, errors.New("not here")
	}
	client.Transport = way
	_, err := fetchArtwork(t.Context(), client, "https://icons.dev/x.png")
	require.Error(t, err)
	require.Equal(t, "127.0.0.1:1", dialled)
	require.Equal(t, 1, answers)
}

func TestTurnedOffMeansNoFurtherRequest(t *testing.T) {
	assets, err := Open(t.TempDir())
	require.NoError(t, err)
	defer assets.Close()
	var enabled atomic.Bool
	enabled.Store(true)
	var asked atomic.Int32
	client := newArtworkClient(nil)
	client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		asked.Add(1)
		enabled.Store(false) // while the first host answers
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {"https://second.dev/end.svg"}}, Body: http.NoBody, Request: r}, nil
	})
	remote, err := NewRemote(RemoteOptions{Store: assets, Dir: t.TempDir(), Enabled: enabled.Load, Client: client})
	require.NoError(t, err)
	remote.Resolve(t.Context(), "https://first.dev/a.svg")
	require.Eventually(t, func() bool { return asked.Load() == 1 }, 5*time.Second, time.Millisecond)
	time.Sleep(30 * time.Millisecond)
	require.Equal(t, int32(1), asked.Load(), "the second host learns nothing")
	remote.Close()
	require.Zero(t, remote.entries["https://first.dev/a.svg"].Failures, "and it is no failure of the address")
}

func TestASlowHostHoldsUpNoOther(t *testing.T) {
	assets, err := Open(t.TempDir())
	require.NoError(t, err)
	defer assets.Close()
	var slow atomic.Int32
	good := make(chan struct{})
	client := newArtworkClient(nil)
	client.Timeout = 100 * time.Millisecond
	client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "slow.dev" {
			slow.Add(1)
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		close(good)
		return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
	})
	remote, err := NewRemote(RemoteOptions{Store: assets, Dir: t.TempDir(), Enabled: func() bool { return true }, Client: client})
	require.NoError(t, err)
	defer remote.Close()
	for i := range 100 {
		remote.Resolve(t.Context(), fmt.Sprintf("https://slow.dev/%d.svg", i))
	}
	require.Eventually(t, func() bool { return slow.Load() == remotePerHost }, 5*time.Second, time.Millisecond)
	remote.Resolve(t.Context(), "https://good.dev/a.svg")
	select {
	case <-good:
	case <-time.After(80 * time.Millisecond):
		t.Fatal("the good host waits for the slow one")
	}
	time.Sleep(300 * time.Millisecond)
	require.LessOrEqual(t, slow.Load(), int32(2*remotePerHost), "a host that does not answer rests")
}

func TestAFullTableForgetsNoFailure(t *testing.T) {
	assets, err := Open(t.TempDir())
	require.NoError(t, err)
	defer assets.Close()
	var calls atomic.Int32
	client := newArtworkClient(nil)
	client.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
	})
	dir := t.TempDir()
	remote, err := NewRemote(RemoteOptions{Store: assets, Dir: dir, Enabled: func() bool { return true }, Client: client})
	require.NoError(t, err)
	ask := func() {
		for i := range remoteEntries + 200 {
			remote.Resolve(t.Context(), fmt.Sprintf("https://host%d.dev/a.svg", i))
		}
	}
	ask()
	require.Eventually(t, func() bool { return calls.Load() == remoteEntries }, 30*time.Second, 5*time.Millisecond)
	ask()
	ask()
	time.Sleep(100 * time.Millisecond)
	require.Equal(t, int32(remoteEntries), calls.Load(), "each address is asked for once")
	remote.Close()

	// Nor does a restart.
	again, err := NewRemote(RemoteOptions{Store: assets, Dir: dir, Enabled: func() bool { return true }, Client: client})
	require.NoError(t, err)
	defer again.Close()
	for i := range 100 {
		again.Resolve(t.Context(), fmt.Sprintf("https://host%d.dev/a.svg", i))
	}
	time.Sleep(100 * time.Millisecond)
	require.Equal(t, int32(remoteEntries), calls.Load())
}

func TestAFullTableLetsGoOfWhatNobodyLooksAt(t *testing.T) {
	now := time.Now()
	r := &Remote{entries: map[string]remoteEntry{}, started: now.Add(-3 * time.Hour)}
	for i := range remoteEntries {
		r.entries[fmt.Sprintf("https://host%d.dev/a.svg", i)] = remoteEntry{Used: now}
	}
	require.False(t, r.roomLocked(now, false))
	r.entries["https://host0.dev/a.svg"] = remoteEntry{Used: now.Add(-2 * time.Hour)}
	require.True(t, r.roomLocked(now, false))
	require.NotContains(t, r.entries, "https://host0.dev/a.svg")
	require.Len(t, r.entries, remoteEntries-1)
}

func TestIconsComeBackSoonAfterTheNetwork(t *testing.T) {
	assets, err := Open(t.TempDir())
	require.NoError(t, err)
	defer assets.Close()
	var online atomic.Bool
	client := newArtworkClient(nil)
	client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if !online.Load() {
			return nil, &net.DNSError{Err: "no such host", Name: r.URL.Host, IsNotFound: true}
		}
		if r.URL.Host == "gone.dev" {
			return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(svgOf(`<rect width="9" height="9"/>`))))}, nil
	})
	var enabled atomic.Bool
	enabled.Store(true)
	remote, err := newRemote(RemoteOptions{Store: assets, Dir: t.TempDir(), Enabled: enabled.Load, Client: client}, time.Hour, time.Hour)
	require.NoError(t, err)
	defer remote.Close()
	remote.mu.Lock()
	remote.awayTTL = 30 * time.Millisecond
	remote.mu.Unlock()
	entry := func(raw string) remoteEntry {
		remote.mu.Lock()
		defer remote.mu.Unlock()
		return remote.entries[raw]
	}
	const good, gone = "https://good.dev/a.svg", "https://gone.dev/a.svg"
	remote.Resolve(t.Context(), good)
	remote.Resolve(t.Context(), gone)
	require.Eventually(t, func() bool { return entry(good).Away > 0 && entry(gone).Away > 0 }, 5*time.Second, time.Millisecond)
	require.Zero(t, entry(good).Failures)
	online.Store(true)
	require.Eventually(t, func() bool { _, ok := remote.Resolve(t.Context(), good); return ok }, 5*time.Second, time.Millisecond)
	require.Eventually(t, func() bool { return entry(gone).Failures == 1 && entry(gone).Away == 0 }, 5*time.Second, time.Millisecond, "an answer that says no is the fault of the address")

	// To turn it off and on is to ask for a new try.
	checked := entry(gone).Checked
	enabled.Store(false)
	remote.Resolve(t.Context(), gone)
	enabled.Store(true)
	remote.Resolve(t.Context(), gone)
	require.Eventually(t, func() bool { return entry(gone).Checked.After(checked) }, 5*time.Second, time.Millisecond)
}

func TestADamagedImageIsFetchedAgain(t *testing.T) {
	dir := t.TempDir()
	assets, err := Open(dir)
	require.NoError(t, err)
	defer assets.Close()
	client := newArtworkClient(nil)
	client.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(svgOf(`<rect width="9" height="9"/>`))))}, nil
	})
	remote, err := NewRemote(RemoteOptions{Store: assets, Dir: t.TempDir(), Enabled: func() bool { return true }, Client: client})
	require.NoError(t, err)
	defer remote.Close()
	const raw = "https://good.dev/a.svg"
	var asset Asset
	shown := func() bool { a, ok := remote.Resolve(t.Context(), raw); asset = a; return ok }
	serve := func() int {
		w := httptest.NewRecorder()
		assets.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, asset.URL, nil))
		return w.Code
	}
	require.Eventually(t, shown, 5*time.Second, time.Millisecond)
	require.Equal(t, http.StatusOK, serve())
	for _, damage := range []func() error{
		func() error { return os.WriteFile(assets.path(asset.ID), []byte("rubbish"), 0o600) },
		func() error { return os.Remove(assets.path(asset.ID)) },
	} {
		require.NoError(t, damage())
		require.Equal(t, http.StatusNotFound, serve())
		require.Eventually(t, shown, 5*time.Second, time.Millisecond)
		require.Equal(t, http.StatusOK, serve())
	}
}

func TestASilentNameServerDoesNotStopTheProxy(t *testing.T) {
	client := newArtworkClient(nil)
	way, ok := client.Transport.(artworkTransport)
	require.True(t, ok)
	asked := false
	way.proxy = func(*http.Request) (*url.URL, error) { return &url.URL{Scheme: "http", Host: "127.0.0.1:1"}, nil }
	way.proxied = roundTrip(func(r *http.Request) (*http.Response, error) {
		asked = r.Context().Err() == nil
		return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
	})
	way.lookup = func(ctx context.Context, _, _ string) ([]netip.Addr, error) { <-ctx.Done(); return nil, ctx.Err() }
	client.Transport = way
	_, err := fetchArtwork(t.Context(), client, "https://icons.dev/a.png")
	require.Error(t, err)
	require.True(t, asked)
}

// Only what ends before the host is the network's fault. A host that resets, refuses or says nothing is asked less and less.
func TestAHostThatEndsTheConnectionHasFailed(t *testing.T) {
	for name, failure := range map[string]struct {
		err  error
		away bool
	}{
		"reset":      {&net.OpError{Op: "read", Err: syscall.ECONNRESET}, false},
		"refused":    {&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, false},
		"silent":     {context.DeadlineExceeded, false},
		"cut off":    {io.ErrUnexpectedEOF, false},
		"no name":    {&net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", IsNotFound: true}}, true},
		"no way":     {&net.OpError{Op: "dial", Err: syscall.ENETUNREACH}, true},
		"no proxy":   {&net.OpError{Op: "proxyconnect", Err: syscall.ECONNREFUSED}, true},
		"not public": {errArtworkDestination, false},
	} {
		t.Run(name, func(t *testing.T) {
			assets, err := Open(t.TempDir())
			require.NoError(t, err)
			defer assets.Close()
			client := newArtworkClient(nil)
			client.Transport = roundTrip(func(*http.Request) (*http.Response, error) { return nil, failure.err })
			remote, err := NewRemote(RemoteOptions{Store: assets, Dir: t.TempDir(), Enabled: func() bool { return true }, Client: client})
			require.NoError(t, err)
			defer remote.Close()
			const raw = "https://host.dev/a.svg"
			remote.Resolve(t.Context(), raw)
			var entry remoteEntry
			require.Eventually(t, func() bool {
				remote.mu.Lock()
				defer remote.mu.Unlock()
				entry = remote.entries[raw]
				return !entry.Checked.IsZero()
			}, 5*time.Second, time.Millisecond)
			if failure.away {
				require.Equal(t, [2]int{0, 1}, [2]int{entry.Failures, entry.Away})
				return
			}
			require.Equal(t, [2]int{1, 0}, [2]int{entry.Failures, entry.Away})
			entry.Failures = 9
			require.Equal(t, 16*time.Hour, remote.dueIn(entry, false, entry.Checked))
		})
	}
}

func TestBorrowedURLsHaveAPartOfTheTable(t *testing.T) {
	assets, err := Open(t.TempDir())
	require.NoError(t, err)
	defer assets.Close()
	var calls atomic.Int32
	client := newArtworkClient(nil)
	client.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
	})
	dir := t.TempDir()
	var enabled atomic.Bool
	enabled.Store(true)
	remote, err := NewRemote(RemoteOptions{Store: assets, Dir: dir, Enabled: enabled.Load, Client: client})
	require.NoError(t, err)
	at := func(i int) string { return fmt.Sprintf("https://host%d.dev/a.svg", i) }
	held := func(r *Remote) (int, int) {
		r.mu.Lock()
		defer r.mu.Unlock()
		borrowed := 0
		for _, entry := range r.entries {
			if entry.Borrowed {
				borrowed++
			}
		}
		return len(r.entries), borrowed
	}
	for i := range remoteEntries + 100 {
		remote.Borrow(t.Context(), at(i))
	}
	all, borrowed := held(remote)
	require.Equal(t, [2]int{remoteBorrowed, remoteBorrowed}, [2]int{all, borrowed})
	remote.Resolve(t.Context(), at(0)) // one is installed: it no longer counts
	remote.Return(at(0))
	_, borrowed = held(remote)
	require.Equal(t, remoteBorrowed-1, borrowed)
	require.Eventually(t, func() bool { return calls.Load() == remoteBorrowed }, 30*time.Second, time.Millisecond)
	remote.Return(at(1))
	remote.mu.Lock()
	require.True(t, remote.entries[at(1)].returned)
	require.False(t, remote.entries[at(0)].returned, "a release still shows it")
	remote.mu.Unlock()
	remote.Close()

	// The part is the same after a restart.
	remote, err = NewRemote(RemoteOptions{Store: assets, Dir: dir, Enabled: enabled.Load, Client: client})
	require.NoError(t, err)
	defer remote.Close()
	_, borrowed = held(remote)
	require.Equal(t, remoteBorrowed-1, borrowed)
}

func TestTheEndOfALongCatalogHasItsLogosToo(t *testing.T) {
	now := time.Now()
	r := &Remote{entries: map[string]remoteEntry{}, inflight: map[string]bool{}, started: now.Add(-time.Hour)}
	at := func(i int) string { return fmt.Sprintf("https://host%d.dev/a.svg", i) }
	for i := range remoteBorrowed {
		r.entries[at(i)] = remoteEntry{Borrowed: true, Used: now, Checked: now}
	}
	require.False(t, r.roomLocked(now, true), "all are looked at")
	drop := func(i int, asset string, used time.Duration) {
		r.entries[at(i)] = remoteEntry{Borrowed: true, returned: true, Asset: asset, Used: now.Add(-used), Checked: now}
	}
	drop(1, "", 3*time.Minute)
	drop(2, "a", time.Minute)
	drop(3, "b", 2*time.Minute)
	for _, gone := range []int{3, 2, 1} {
		require.True(t, r.roomLocked(now, true))
		require.NotContains(t, r.entries, at(gone))
		r.entries[fmt.Sprintf("https://new%d.dev/a.svg", gone)] = remoteEntry{Borrowed: true, Used: now, Checked: now}
	}
	require.False(t, r.roomLocked(now, true))
	require.True(t, r.roomLocked(now, false), "a release has its own places")
}

func TestWhatIsOnThisComputerIsShownWhileNothingMayBeAsked(t *testing.T) {
	assets, err := Open(t.TempDir())
	require.NoError(t, err)
	defer assets.Close()
	var asks, shows atomic.Bool
	var calls atomic.Int32
	asks.Store(true)
	client := newArtworkClient(nil)
	client.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(svgOf(`<rect width="9" height="9"/>`))))}, nil
	})
	remote, err := newRemote(RemoteOptions{Store: assets, Dir: t.TempDir(), Enabled: asks.Load, Shown: func() bool { return asks.Load() || shows.Load() }, Client: client}, time.Millisecond, time.Millisecond)
	require.NoError(t, err)
	defer remote.Close()
	const held, other = "https://icons.dev/a.svg", "https://icons.dev/b.svg"
	require.Eventually(t, func() bool { _, ok := remote.Resolve(t.Context(), held); return ok }, 5*time.Second, time.Millisecond)

	asks.Store(false)
	_, ok := remote.Resolve(t.Context(), held)
	require.False(t, ok, "off is off")
	shows.Store(true)
	time.Sleep(20 * time.Millisecond)
	before := calls.Load()
	_, ok = remote.Resolve(t.Context(), held)
	require.True(t, ok)
	_, ok = remote.Resolve(t.Context(), other)
	require.False(t, ok)
	time.Sleep(30 * time.Millisecond)
	require.Equal(t, before, calls.Load())
	asks.Store(true)
	require.Eventually(t, func() bool { _, ok = remote.Resolve(t.Context(), other); return ok }, 5*time.Second, time.Millisecond)
}
