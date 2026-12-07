package visualassets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	remoteTimeout    = 5 * time.Second
	remoteSuccessTTL = 7 * 24 * time.Hour
	remoteMissTTL    = time.Hour
	remoteEntries    = 512
	remoteWorkers    = 2
	remoteRoot       = "remote"
	remoteIndexFile  = "remote-artwork.json"

	// The artwork client's bounds.
	artworkIdleTimeout   = 30 * time.Second
	artworkIdleConns     = 2
	artworkHeaderBytes   = 16 << 10
	artworkMaxURLBytes   = 512
	artworkMaxAddresses  = 16
	artworkPermittedPort = "443"
	// owner/repository/ref/file at least.
	artworkPathSlashes = 4
)

// RemoteArtwork resolves artwork URLs that resources declare (a Helm chart's icon).
type RemoteArtwork interface {
	// Resolve answers from the disk cache and never waits on the network. A URL
	// not cached yet answers false; Remote fetches it in the background, retries
	// misses and refreshes successes on its own, and reports every new or changed
	// image to each Subscribe callback. Everything answers false while remote artwork is off.
	Resolve(ctx context.Context, url string) (Asset, bool)
	Subscribe(func(url string, a Asset)) (cancel func())
}

// remoteArtworkHost is the only host contacted. raw.githubusercontent.com
// serves static repository files and is where chart icons are overwhelmingly
// published; it was previously limited to three repositories because the
// fetched bytes reached the UI. They no longer do: every image is decoded,
// sanitized and re-encoded by the store. Fetching is off unless the person
// enables resourceVisuals.remoteArtwork, which is consent for their address
// to contact GitHub for the icons their own charts declare. Other publishers'
// hosts stay out: each one would be a further party learning which software a
// cluster runs.
const remoteArtworkHost = "raw.githubusercontent.com"

// approvedArtworkURL admits https URLs of a static file on the allowed host,
// with no credentials, port, query, fragment, escapes or dot segments.
func approvedArtworkURL(raw string) bool {
	if len(raw) > artworkMaxURLBytes || strings.ContainsAny(raw, "?#%\\") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Host != remoteArtworkHost ||
		path.Clean(u.Path) != u.Path || u.RawPath != "" {
		return false
	}
	return strings.Count(u.Path, "/") >= artworkPathSlashes
}

var errArtworkDestination = errors.New("artwork destination is not permitted")

//nolint:gochecknoglobals // Fixed address blocks, read only.
var (
	publicIPv6 = netip.MustParsePrefix("2000::/3")
	// Globally numbered ranges can still be non-public. Exclude shared, test,
	// protocol and transition networks in addition to private and local addresses.
	specialNetworks = [...]netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("192.88.99.0/24"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("2001::/23"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("2002::/16"),
		netip.MustParsePrefix("3fff::/20"),
	}
)

func publicIP(ip netip.Addr) bool {
	if ip.Zone() != "" || !ip.IsGlobalUnicast() || ip.IsPrivate() || (!ip.Is4() && !publicIPv6.Contains(ip)) {
		return false
	}
	for _, block := range specialNetworks {
		if block.Contains(ip) {
			return false
		}
	}
	return true
}

// artworkDial resolves an allowed host itself, refuses the whole answer if any
// address is not public, and dials a vetted address (never the name again).
func artworkDial(
	lookup func(context.Context, string, string) ([]netip.Addr, error),
	dial func(context.Context, string, string) (net.Conn, error),
) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil || port != artworkPermittedPort || host != remoteArtworkHost {
			return nil, errArtworkDestination
		}
		ips, err := lookup(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 || len(ips) > artworkMaxAddresses {
			return nil, errArtworkDestination
		}
		for _, ip := range ips {
			if !publicIP(ip.Unmap()) {
				return nil, errArtworkDestination
			}
		}
		// The HTTP transport still authenticates TLS against the original hostname.
		for _, ip := range ips {
			var conn net.Conn
			conn, err = dial(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
			if err == nil {
				return conn, nil
			}
		}
		return nil, err
	}
}

func newArtworkClient() *http.Client {
	var dialer net.Dialer
	dialer.Timeout = remoteTimeout
	return &http.Client{
		Timeout: remoteTimeout,
		// A fresh transport uses no environment proxy, cookie jar or client credentials.
		Transport: &http.Transport{
			DialContext:            artworkDial(net.DefaultResolver.LookupNetIP, dialer.DialContext),
			DisableCompression:     true,
			IdleConnTimeout:        artworkIdleTimeout,
			MaxIdleConns:           artworkIdleConns,
			MaxResponseHeaderBytes: artworkHeaderBytes,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// fetchArtwork returns the bounded body of an approved URL; the store decodes it.
func fetchArtwork(ctx context.Context, client *http.Client, raw string) ([]byte, error) {
	if !approvedArtworkURL(raw) {
		return nil, errArtworkDestination
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "image/png, image/svg+xml;q=0.9")
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("artwork answered %d", response.StatusCode)
	}
	if response.ContentLength > MaxInputBytes {
		return nil, ErrTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, MaxInputBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxInputBytes {
		return nil, ErrTooLarge
	}
	return data, nil
}

// RemoteOptions configures NewRemote.
type RemoteOptions struct {
	Store Store
	// Dir holds the URL index; the images themselves live in Store.
	Dir string
	// Enabled reads resourceVisuals.remoteArtwork.
	Enabled func() bool
	// Client defaults to the hardened artwork client; tests replace it.
	Client *http.Client
	Now    func() time.Time
}

type remoteEntry struct {
	Asset   string    `json:"asset,omitempty"` // empty: never fetched, or every fetch failed
	Checked time.Time `json:"checked"`         // last fetch attempt; zero: never attempted
	Used    time.Time `json:"used"`            // last Resolve
}

// Remote is the RemoteArtwork backed by Store and a disk index of URL → asset.
// Every URL resolved in the last remoteForget is kept current by Remote itself:
// a miss is retried after remoteMissTTL and a success refreshed after
// remoteSuccessTTL, without another Resolve, and every new image is reported
// through Subscribe.
type Remote struct {
	store      Store
	file       string
	enabled    func() bool
	client     *http.Client
	now        func() time.Time
	successTTL time.Duration
	missTTL    time.Duration
	wake       chan struct{}
	jobs       chan string
	stop       context.CancelFunc
	done       sync.WaitGroup

	mu          sync.Mutex
	entries     map[string]remoteEntry
	inflight    map[string]bool
	subscribers map[int]func(string, Asset)
	nextID      int
}

var _ RemoteArtwork = (*Remote)(nil)

// remoteForget stops refreshing a URL nobody resolved for this long and drops it.
const remoteForget = 30 * 24 * time.Hour

// NewRemote loads the URL index and starts the background scheduler and fetchers.
func NewRemote(opts RemoteOptions) (*Remote, error) {
	return newRemote(opts, remoteSuccessTTL, remoteMissTTL)
}

func newRemote(opts RemoteOptions, successTTL, missTTL time.Duration) (*Remote, error) {
	if err := os.MkdirAll(opts.Dir, 0o700); err != nil {
		return nil, err
	}
	r := &Remote{
		store: opts.Store, file: filepath.Join(opts.Dir, remoteIndexFile), enabled: opts.Enabled,
		client: opts.Client, now: opts.Now, successTTL: successTTL, missTTL: missTTL,
		wake: make(chan struct{}, 1), jobs: make(chan string), stop: nil, done: sync.WaitGroup{},
		mu: sync.Mutex{}, entries: make(map[string]remoteEntry), inflight: make(map[string]bool), subscribers: make(map[int]func(string, Asset)),
		nextID: 0,
	}
	if r.client == nil {
		r.client = newArtworkClient()
	}
	if r.now == nil {
		r.now = time.Now
	}
	r.load()
	ctx, stop := context.WithCancel(context.Background())
	r.stop = stop
	r.done.Go(func() { r.schedule(ctx) })
	for range remoteWorkers {
		r.done.Go(func() { r.work(ctx) })
	}
	return r, nil
}

// load keeps the well-formed entries of the index; a damaged index is an empty cache.
func (r *Remote) load() {
	var stored map[string]remoteEntry
	if data, err := os.ReadFile(r.file); err == nil && json.Unmarshal(data, &stored) == nil {
		for raw, entry := range stored {
			if approvedArtworkURL(raw) && (entry.Asset == "" || ValidID(entry.Asset)) {
				r.entries[raw] = entry
			}
		}
	}
	r.evictLocked()
	r.store.Retain(remoteRoot, r.assetIDsLocked())
}

func (r *Remote) assetIDsLocked() []string {
	ids := make([]string, 0, len(r.entries))
	for _, entry := range r.entries {
		if entry.Asset != "" {
			ids = append(ids, entry.Asset)
		}
	}
	return ids
}

// Resolve implements RemoteArtwork.
func (r *Remote) Resolve(_ context.Context, raw string) (Asset, bool) {
	if !r.enabled() || !approvedArtworkURL(raw) {
		var none Asset
		return none, false
	}
	r.mu.Lock()
	entry, known := r.entries[raw]
	now := r.now()
	entry.Used = now
	r.entries[raw] = entry
	if !known {
		r.evictLocked()
	}
	asset, stored := r.store.Lookup(entry.Asset)
	due := !r.inflight[raw] && r.dueIn(entry, stored, now) <= 0
	r.mu.Unlock()
	// The scheduler slept through a due URL only while artwork was off.
	if due {
		r.signal()
	}
	// A stale success is answered while the scheduler refreshes it.
	return asset, stored
}

// dueIn is how long until entry needs fetching; ≤0 is now.
func (r *Remote) dueIn(entry remoteEntry, stored bool, now time.Time) time.Duration {
	if entry.Checked.IsZero() {
		return 0
	}
	ttl := r.missTTL
	if stored {
		ttl = r.successTTL
	}
	return ttl - now.Sub(entry.Checked)
}

// Subscribe implements RemoteArtwork.
func (r *Remote) Subscribe(fn func(string, Asset)) func() {
	r.mu.Lock()
	defer r.mu.Unlock()
	id := r.nextID
	r.nextID++
	r.subscribers[id] = fn
	return func() {
		r.mu.Lock()
		delete(r.subscribers, id)
		r.mu.Unlock()
	}
}

func (r *Remote) signal() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// schedule hands every due URL to the fetchers, then sleeps until the next one
// is due or a Resolve or finished fetch wakes it. While remote artwork is off it
// sleeps until woken: the engine resolves again when the setting is turned on.
func (r *Remote) schedule(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		case <-timer.C:
		}
		due, next := r.due()
		for _, raw := range due {
			select {
			case <-ctx.Done():
				return
			case r.jobs <- raw:
			}
		}
		timer.Stop()
		if next > 0 {
			timer.Reset(next)
		}
	}
}

// due marks and returns the URLs to fetch now, and how long until the next one
// is due (0: none scheduled). It forgets URLs nobody resolved for remoteForget.
func (r *Remote) due() ([]string, time.Duration) {
	if !r.enabled() {
		return nil, 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	var due []string
	var next time.Duration
	forgot := false
	for raw, entry := range r.entries {
		if r.inflight[raw] {
			continue
		}
		if now.Sub(entry.Used) >= remoteForget {
			delete(r.entries, raw)
			forgot = true
			continue
		}
		_, stored := r.store.Lookup(entry.Asset)
		left := r.dueIn(entry, stored, now)
		if left <= 0 {
			r.inflight[raw] = true
			due = append(due, raw)
		} else if next == 0 || left < next {
			next = left
		}
	}
	if forgot {
		r.persistLocked()
	}
	return due, next
}

func (r *Remote) work(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case raw := <-r.jobs:
			r.fetch(ctx, raw)
			r.signal()
		}
	}
}

func (r *Remote) fetch(ctx context.Context, raw string) {
	data, err := fetchArtwork(ctx, r.client, raw)
	var asset Asset
	if err == nil {
		asset, err = r.store.Put(ctx, path.Base(raw), data)
	}
	if ctx.Err() != nil {
		return
	}
	r.mu.Lock()
	delete(r.inflight, raw)
	previous, known := r.entries[raw]
	if !known {
		r.mu.Unlock()
		return // forgotten or evicted meanwhile
	}
	before, hadBefore := r.store.Lookup(previous.Asset)
	entry := remoteEntry{Asset: asset.ID, Checked: r.now(), Used: previous.Used}
	if err != nil {
		// Keep serving the last good image; retry after the miss TTL.
		entry.Asset = ""
		if hadBefore {
			entry.Asset = before.ID
			entry.Checked = entry.Checked.Add(r.missTTL - r.successTTL)
		}
	}
	r.entries[raw] = entry
	r.persistLocked()
	var notify []func(string, Asset)
	if err == nil && (!hadBefore || before.ID != asset.ID) {
		for _, fn := range r.subscribers {
			notify = append(notify, fn)
		}
	}
	r.mu.Unlock()
	for _, fn := range notify {
		fn(raw, asset)
	}
}

// persistLocked retains the cached images and writes the index under the lock,
// so two fetchers never apply an older index last.
func (r *Remote) persistLocked() {
	r.store.Retain(remoteRoot, r.assetIDsLocked())
	if index, err := json.Marshal(r.entries); err == nil {
		_ = writeAtomic(r.file, index)
	}
}

// evictLocked keeps the remoteEntries most recently resolved URLs.
func (r *Remote) evictLocked() {
	for len(r.entries) > remoteEntries {
		var oldest string
		for raw, entry := range r.entries {
			if oldest == "" || entry.Used.Before(r.entries[oldest].Used) {
				oldest = raw
			}
		}
		delete(r.entries, oldest)
	}
}

// Close stops the scheduler and fetchers.
func (r *Remote) Close() {
	r.stop()
	r.done.Wait()
}

func writeAtomic(file string, data []byte) error {
	temp := file + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, file)
}
