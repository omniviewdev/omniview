package visualassets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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
	require.Eventually(t, func() bool { return reported.Load() == urls }, 10*time.Second, 5*time.Millisecond)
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
	require.Eventually(t, func() bool { return calls.Load() == remoteWorkers }, 5*time.Second, time.Millisecond)
	time.Sleep(20 * time.Millisecond)
	require.Equal(t, int32(remoteWorkers), calls.Load(), "a few at a time")
	enabled.Store(false)
	close(release)
	time.Sleep(50 * time.Millisecond)
	require.Equal(t, int32(remoteWorkers), calls.Load(), "what waited its turn is not sent any more")
}

func TestRemoteKeepsTheMostRecentlyShown(t *testing.T) {
	assets, err := Open(t.TempDir())
	require.NoError(t, err)
	defer assets.Close()
	now := time.Now()
	r := &Remote{entries: map[string]remoteEntry{}}
	for i := range remoteEntries + 1 {
		r.entries[fmt.Sprintf("https://icons.dev/%d.svg", i)] = remoteEntry{Used: now.Add(time.Duration(i) * time.Second)}
	}
	r.evictLocked()
	require.LessOrEqual(t, len(r.entries), remoteEntries)
	require.NotContains(t, r.entries, "https://icons.dev/0.svg")
	require.Contains(t, r.entries, fmt.Sprintf("https://icons.dev/%d.svg", remoteEntries))
}
