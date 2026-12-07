package visualassets

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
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
	client := newArtworkClient()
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
	} {
		require.True(t, approvedArtworkURL(raw), raw)
	}
	for _, raw := range []string{
		"http://raw.githubusercontent.com/a/b/main/logo.png",
		"https://raw.githubusercontent.com.evil.test/a/b/main/logo.png",
		"https://evil.test/a/b/main/logo.png",
		"https://user@raw.githubusercontent.com/a/b/main/logo.png",
		"https://raw.githubusercontent.com:8443/a/b/main/logo.png",
		"https://raw.githubusercontent.com/a/b/main/../../../logo.png",
		"https://raw.githubusercontent.com/a/b/main/%2e%2e/logo.png",
		"https://raw.githubusercontent.com/a/b/main/logo.png?redirect=1",
		"https://raw.githubusercontent.com/a/b/main/logo.png#x",
		"https://raw.githubusercontent.com/logo.png",
		"https://127.0.0.1/a/b/main/logo.png",
		"file:///etc/passwd",
	} {
		require.False(t, approvedArtworkURL(raw), raw)
	}
}

func TestArtworkDialPinsOnlyPublicAddresses(t *testing.T) {
	const host = "raw.githubusercontent.com"
	public := netip.MustParseAddr("185.199.108.133")
	dialed := 0
	left, right := net.Pipe()
	t.Cleanup(func() { _ = left.Close(); _ = right.Close() })
	dial := func(_ context.Context, network, address string) (net.Conn, error) {
		dialed++
		require.Equal(t, "tcp", network)
		require.Equal(t, "185.199.108.133:443", address)
		return left, nil
	}
	for _, blocked := range []string{"127.0.0.1", "169.254.169.254", "10.1.0.1", "100.64.0.1", "::1", "::ffff:192.168.0.1", "fd00::1", "fe80::1", "64:ff9b::a01:1", "0.0.0.0"} {
		lookup := func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{public, netip.MustParseAddr(blocked)}, nil
		}
		_, err := artworkDial(lookup, dial)(t.Context(), "tcp", host+":443")
		require.ErrorIs(t, err, errArtworkDestination, blocked)
	}
	require.Zero(t, dialed, "a mixed answer is refused before dialing")

	lookup := func(_ context.Context, network, name string) ([]netip.Addr, error) {
		require.Equal(t, "ip", network)
		require.Equal(t, host, name)
		return []netip.Addr{public}, nil
	}
	for _, address := range []string{host + ":80", "evil.test:443", "185.199.108.133:443"} {
		_, err := artworkDial(lookup, dial)(t.Context(), "tcp", address)
		require.ErrorIs(t, err, errArtworkDestination, address)
	}
	conn, err := artworkDial(lookup, dial)(t.Context(), "tcp", host+":443")
	require.NoError(t, err)
	require.Same(t, left, conn)
	require.Equal(t, 1, dialed)
}

func TestFetchArtworkRefusesRedirectsAndOversize(t *testing.T) {
	for name, test := range map[string]struct {
		status int
		body   []byte
	}{
		"redirect":         {http.StatusFound, []byte(artworkSVG)},
		"not found":        {http.StatusNotFound, nil},
		"oversized stream": {http.StatusOK, make([]byte, MaxInputBytes+1)},
	} {
		var calls atomic.Int32
		_, err := fetchArtwork(t.Context(), clientServing(&calls, test.status, test.body), artworkURL)
		require.Error(t, err, name)
		require.Equal(t, int32(1), calls.Load(), "%s: a redirect is never followed", name)
	}
	var calls atomic.Int32
	_, err := fetchArtwork(t.Context(), clientServing(&calls, http.StatusOK, []byte(artworkSVG)), "https://evil.test/a/b/c/d.png")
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

	_, ok = remote.Resolve(t.Context(), "https://evil.test/a/b/c/d.png")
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
	client := newArtworkClient()
	client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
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
