package visualassets

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

const (
	remoteTimeout    = 10 * time.Second
	remoteSuccessTTL = 7 * 24 * time.Hour
	remoteMissTTL    = time.Hour
	// A failing address is asked again after 1, 2, 4, 8 and then every 16 hours.
	remoteMissDoublings = 4
	remoteEntries       = 2048
	remoteWorkers       = 4
	remoteRoot          = "remote"
	remoteIndexFile     = "remote-artwork.json"
	// An index is written at most this often while fetches finish.
	remotePersistDelay = time.Second
)

// RemoteArtwork resolves artwork URLs that resources declare (a Helm chart's icon). The hosts of such icons see the
// person's network address and which icons are asked for, so nothing is asked while resourceVisuals.remoteArtwork is off.
// What they send never reaches the page: the store decodes it and writes a small PNG of its own.
type RemoteArtwork interface {
	// Resolve answers from the disk cache and never waits on the network. A URL
	// not cached yet answers false; Remote fetches it in the background, retries
	// misses and refreshes successes on its own, and reports every new or changed
	// image to each Subscribe callback. Everything answers false while remote artwork is off.
	Resolve(ctx context.Context, url string) (Asset, bool)
	Subscribe(func(url string, a Asset)) (cancel func())
}

// fetchArtwork returns the bounded body of an approved URL; the store decodes it.
func fetchArtwork(ctx context.Context, client *http.Client, raw string) ([]byte, error) {
	if !approvedArtworkURL(raw) {
		return nil, errArtworkDestination
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, fileOf(raw), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "image/png, image/webp, image/jpeg, image/svg+xml;q=0.9, image/gif;q=0.8")
	request.Header.Set("User-Agent", "Omniview") // some public hosts answer nobody who gives no name
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("artwork answered %d", response.StatusCode)
	}
	if response.ContentLength > maxBitmapBytes {
		return nil, ErrTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxBitmapBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBitmapBytes {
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
	// Network is the host's own transport: its proxy and its certificate authorities apply to artwork too.
	Network *http.Transport
	// Client defaults to the hardened artwork client over Network; tests replace it.
	Client *http.Client
	Now    func() time.Time
}

type remoteEntry struct {
	Asset   string    `json:"asset,omitempty"` // empty: never fetched, or every fetch failed
	Checked time.Time `json:"checked"`         // last fetch attempt; zero: never attempted
	Used    time.Time `json:"used"`            // last Resolve
	// Failures counts the fetches that failed since the last that did not.
	Failures int `json:"failures,omitempty"`
}

// Remote is the RemoteArtwork backed by Store and a disk index of URL → asset.
// Every URL resolved since it started is kept current by Remote itself: a miss
// is retried after remoteMissTTL, and later each time it fails again, and a
// success refreshed after remoteSuccessTTL, without another Resolve. Every new
// image is reported through Subscribe. A URL of an earlier run is asked for
// again only once something resolves it.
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
	started    time.Time
	done       sync.WaitGroup

	mu          sync.Mutex
	entries     map[string]remoteEntry
	inflight    map[string]bool
	subscribers map[int]func(string, Asset)
	nextID      int
	// saving is the pending write of the index; nil: the index on disk is the current one.
	saving *time.Timer
	closed bool
}

var _ RemoteArtwork = (*Remote)(nil)

// remoteForget drops a URL that nobody resolved for this long.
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
		wake: make(chan struct{}, 1), jobs: make(chan string), stop: nil, started: time.Time{}, done: sync.WaitGroup{},
		mu: sync.Mutex{}, entries: make(map[string]remoteEntry), inflight: make(map[string]bool), subscribers: make(map[int]func(string, Asset)),
		nextID: 0, saving: nil, closed: false,
	}
	if r.client == nil {
		r.client = newArtworkClient(opts.Network)
	}
	if r.now == nil {
		r.now = time.Now
	}
	r.started = r.now()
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
	switch {
	case entry.Failures > 1:
		ttl <<= min(entry.Failures-1, remoteMissDoublings)
	case entry.Failures == 0 && stored:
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
		if entry.Used.Before(r.started) {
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
	if !r.enabled() { // turned off while the URL waited for its turn
		r.mu.Lock()
		delete(r.inflight, raw)
		r.mu.Unlock()
		return
	}
	data, err := fetchArtwork(ctx, r.client, raw)
	var asset Asset
	if err == nil {
		data, err = logoOf(data) // the bytes say what they are, never the name
	}
	if err == nil {
		asset, err = r.store.Put(ctx, "", data)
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
	entry := remoteEntry{Asset: asset.ID, Checked: r.now(), Used: previous.Used, Failures: 0}
	if err != nil {
		entry.Asset, entry.Failures = "", previous.Failures+1
		if hadBefore {
			entry.Asset = before.ID // the last good image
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

// persistLocked retains the cached images and writes the index soon: many
// fetches that finish together are one write.
func (r *Remote) persistLocked() {
	if r.saving == nil && !r.closed {
		r.saving = time.AfterFunc(remotePersistDelay, r.save)
	}
}

func (r *Remote) save() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.saving == nil {
		return
	}
	r.saving = nil
	r.store.Retain(remoteRoot, r.assetIDsLocked())
	if index, err := json.Marshal(r.entries); err == nil {
		_ = writeAtomic(r.file, index)
	}
}

// evictLocked keeps the remoteEntries most recently resolved URLs.
func (r *Remote) evictLocked() {
	over := len(r.entries) - remoteEntries
	if over <= 0 {
		return
	}
	// A tenth more than needed goes, so a long list does not sort for each URL.
	urls := slices.SortedFunc(maps.Keys(r.entries), func(a, b string) int { return r.entries[a].Used.Compare(r.entries[b].Used) })
	const spare = 10
	for _, raw := range urls[:over+remoteEntries/spare] {
		delete(r.entries, raw)
	}
}

// Close stops the scheduler and fetchers.
func (r *Remote) Close() {
	r.stop()
	r.done.Wait()
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.save()
}

func writeAtomic(file string, data []byte) error {
	temp := file + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, file)
}
