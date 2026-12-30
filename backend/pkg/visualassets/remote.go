package visualassets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

const (
	remoteTimeout    = 10 * time.Second
	remoteSuccessTTL = 7 * 24 * time.Hour
	remoteMissTTL    = time.Hour
	// A failing address is asked again after 1, 2, 4, 8 and then every 16 hours.
	remoteMissDoublings = 4
	remoteEntries       = 2048
	// Borrowed URLs have at most this many of the places.
	remoteBorrowed = remoteEntries / 2
	// A few at a time, and fewer of one host. A host that lets a request run out of time is left alone for a while, so
	// it takes the place of no other.
	remoteWorkers  = 6
	remotePerHost  = 3
	remoteHostRest = 5 * time.Minute
	// While the computer has no network, a URL has not failed. It is asked for again after this, and twice as long each time
	// up to 16 minutes.
	remoteAwayTTL       = time.Minute
	remoteAwayDoublings = 4
	remoteRoot          = "remote"
	remoteIndexFile     = "remote-artwork.json"
	// An index is written at most this often while fetches finish.
	remotePersistDelay = time.Second
)

var (
	errArtworkOff    = errors.New("artwork is turned off")
	errArtworkAnswer = errors.New("artwork answered")
	// errArtworkAway is a request that did not leave this network.
	errArtworkAway = errors.New("no network for artwork")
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
	// Borrow is Resolve for what is only looked at, as a chart that nobody installed. All of these together have a part of
	// the table alone, so that they never take the places of what is there to stay.
	Borrow(ctx context.Context, url string) (Asset, bool)
	// Return says that nothing looks at a borrowed URL now: it is not asked for, or not again, until something does.
	Return(url string)
}

// fetchArtwork returns the bounded body of an approved URL; the store decodes it.
func fetchArtwork(ctx context.Context, client *http.Client, raw string) ([]byte, error) {
	canonical, approved := canonicalArtwork(raw)
	if !approved {
		return nil, errArtworkDestination
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, canonical.String(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "image/png, image/webp, image/jpeg, image/svg+xml;q=0.9, image/gif;q=0.8")
	request.Header.Set("User-Agent", "Omniview") // some public hosts answer nobody who gives no name
	response, err := client.Do(request)
	if noNetwork(err) {
		return nil, fmt.Errorf("%w: %w", errArtworkAway, err)
	}
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w %d", errArtworkAnswer, response.StatusCode)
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

// noNetwork is whether a request ended before it reached its host: a name that is not found, no way to any address, or a
// proxy that is not there. A host that refuses, resets or says nothing has failed by itself.
func noNetwork(err error) bool {
	var name *net.DNSError
	var step *net.OpError
	return errors.As(err, &name) || (errors.As(err, &step) && step.Op == "proxyconnect") ||
		errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETDOWN)
}

// RemoteOptions configures NewRemote.
type RemoteOptions struct {
	Store Store
	// Dir holds the URL index; the images themselves live in Store.
	Dir string
	// Enabled reads resourceVisuals.remoteArtwork.
	Enabled func() bool
	// Shown reads whether icons are shown that are on this computer; nil: as Enabled.
	Shown func() bool
	// Network is the host's own transport: its proxy and its certificate authorities apply to artwork too.
	Network *http.Transport
	// Client defaults to the hardened artwork client over Network; tests replace it.
	Client *http.Client
	Now    func() time.Time
}

// whileEnabled reads the setting again before each request, a redirect's included.
type whileEnabled struct {
	enabled func() bool
	next    http.RoundTripper
}

func (w whileEnabled) RoundTrip(request *http.Request) (*http.Response, error) {
	if !w.enabled() {
		return nil, errArtworkOff
	}
	return w.next.RoundTrip(request)
}

type remoteHost struct {
	asked int // requests under way
	rests time.Time
}

type remoteEntry struct {
	Asset   string    `json:"asset,omitempty"` // empty: never fetched, or every fetch failed
	Checked time.Time `json:"checked"`         // last fetch attempt; zero: never attempted
	Used    time.Time `json:"used"`            // last Resolve
	// Failures counts the fetches that failed since the last that did not.
	Failures int `json:"failures,omitempty"`
	// Away counts the fetches since then that ended for no fault of the URL: without a network, or with a disk that takes nothing.
	Away int `json:"away,omitempty"`
	// Borrowed: nothing but Borrow asked for it.
	Borrowed bool   `json:"borrowed,omitempty"`
	returned bool   // nothing looks at a borrowed one now
	host     string // the canonical one of the URL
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
	shown      func() bool
	client     *http.Client
	now        func() time.Time
	successTTL time.Duration
	missTTL    time.Duration
	awayTTL    time.Duration
	wake       chan struct{}
	stop       context.CancelFunc
	started    time.Time
	done       sync.WaitGroup

	mu       sync.Mutex
	entries  map[string]remoteEntry
	inflight map[string]bool
	// hosts are those that are being asked, or rest.
	hosts       map[string]*remoteHost
	subscribers map[int]func(string, Asset)
	nextID      int
	// answered is when a server last answered; off is whether artwork was off when it was last asked for.
	answered time.Time
	off      bool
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
		store: opts.Store, file: filepath.Join(opts.Dir, remoteIndexFile), enabled: opts.Enabled, shown: opts.Shown,
		client: opts.Client, now: opts.Now, successTTL: successTTL, missTTL: missTTL, awayTTL: min(missTTL, remoteAwayTTL),
		wake: make(chan struct{}, 1), stop: nil, started: time.Time{}, done: sync.WaitGroup{},
		mu: sync.Mutex{}, entries: make(map[string]remoteEntry), inflight: make(map[string]bool), hosts: make(map[string]*remoteHost), subscribers: make(map[int]func(string, Asset)),
		nextID: 0, answered: time.Time{}, off: false, saving: nil, closed: false,
	}
	if r.shown == nil {
		r.shown = r.enabled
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
	client := *r.client
	client.Transport = whileEnabled{enabled: r.enabled, next: client.Transport}
	r.client = &client
	r.done.Go(func() { r.schedule(ctx) })
	return r, nil
}

// load keeps the well-formed entries of the index; a damaged index is an empty cache.
func (r *Remote) load() {
	var stored map[string]remoteEntry
	if data, err := os.ReadFile(r.file); err == nil && json.Unmarshal(data, &stored) == nil {
		for raw, entry := range stored {
			if len(r.entries) < remoteEntries && approvedArtworkURL(raw) && (entry.Asset == "" || ValidID(entry.Asset)) {
				entry.host = hostOf(raw)
				r.entries[raw] = entry
			}
		}
	}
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
	return r.resolve(raw, false)
}

// Borrow implements RemoteArtwork.
func (r *Remote) Borrow(_ context.Context, raw string) (Asset, bool) {
	return r.resolve(raw, true)
}

// Return implements RemoteArtwork. What was asked for keeps its place and its failures, so that a list that is scrolled up
// and down asks once.
func (r *Remote) Return(raw string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, known := r.entries[raw]
	if !known || !entry.Borrowed {
		return
	}
	if entry.Checked.IsZero() && !r.inflight[raw] {
		delete(r.entries, raw)
		return
	}
	entry.returned = true
	r.entries[raw] = entry
}

func (r *Remote) resolve(raw string, borrow bool) (Asset, bool) {
	enabled := r.enabled()
	if enabled && !approvedArtworkURL(raw) {
		var none Asset
		return none, false
	}
	r.mu.Lock()
	if !enabled {
		r.off = true
		held := r.entries[raw].Asset
		r.mu.Unlock()
		if held == "" || !r.shown() {
			var none Asset
			return none, false
		}
		return r.store.Lookup(held)
	}
	if r.off {
		r.off = false
		r.forgiveLocked() // to turn it on again is how a person asks to try again
	}
	entry, known := r.entries[raw]
	now := r.now()
	if !known && !r.roomLocked(now, borrow) {
		r.mu.Unlock()
		var none Asset
		return none, false
	}
	entry.Used, entry.returned = now, false
	entry.Borrowed = borrow && (entry.Borrowed || !known)
	if !known {
		entry.host = hostOf(raw)
	}
	r.entries[raw] = entry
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

func (r *Remote) forgiveLocked() {
	for raw, entry := range r.entries {
		if entry.Failures > 0 || entry.Away > 0 {
			entry.Failures, entry.Away, entry.Checked = 0, 0, time.Time{}
			r.entries[raw] = entry
		}
	}
	clear(r.hosts)
}

// dueIn is how long until entry needs fetching; ≤0 is now.
func (r *Remote) dueIn(entry remoteEntry, stored bool, now time.Time) time.Duration {
	if entry.Checked.IsZero() {
		return 0
	}
	ttl := r.missTTL
	switch {
	case entry.Away > 0:
		ttl = r.awayTTL << min(entry.Away-1, remoteAwayDoublings)
	case entry.Failures == 0 && !stored && entry.Asset != "":
		return 0 // the image was lost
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

// schedule starts the fetches that are due and have a place, then sleeps until
// the next one is due or a Resolve or finished fetch wakes it. While remote
// artwork is off it sleeps until woken: the engine resolves again when the
// setting is turned on.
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
		timer.Stop()
		for {
			raw, next := r.due()
			if raw == "" {
				if next > 0 {
					timer.Reset(next)
				}
				break
			}
			r.done.Go(func() {
				r.fetch(ctx, raw)
				r.signal()
			})
		}
	}
}

// due marks and returns the URL to fetch now, the one that was asked for last
// before the others, or how long until another one is due (0: none scheduled,
// or a fetch that ends will tell). It forgets URLs nobody resolved for
// remoteForget.
func (r *Remote) due() (string, time.Duration) {
	if !r.enabled() {
		return "", 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	var chosen string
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
		if entry.returned || entry.Used.Before(r.started) {
			continue
		}
		left, place := r.placeLocked(entry, now)
		switch {
		case left > 0:
			if next == 0 || left < next {
				next = left
			}
		case place && (chosen == "" || entry.Used.After(r.entries[chosen].Used)):
			chosen = raw // without a place, the fetch that ends wakes the scheduler
		}
	}
	if forgot {
		r.persistLocked()
	}
	if chosen != "" {
		r.inflight[chosen] = true
		name := r.entries[chosen].host
		host := r.hosts[name]
		if host == nil {
			host = new(remoteHost)
			r.hosts[name] = host
		}
		host.asked++
	}
	return chosen, next
}

// placeLocked is how long until entry may be fetched, and whether its host and
// the program have a place for it.
func (r *Remote) placeLocked(entry remoteEntry, now time.Time) (time.Duration, bool) {
	_, stored := r.store.Lookup(entry.Asset)
	left := r.dueIn(entry, stored, now)
	host := r.hosts[entry.host]
	if host == nil {
		return left, len(r.inflight) < remoteWorkers
	}
	return max(left, host.rests.Sub(now)), len(r.inflight) < remoteWorkers && host.asked < remotePerHost
}

func hostOf(raw string) string {
	canonical, approved := canonicalArtwork(raw)
	if !approved {
		return ""
	}
	return canonical.Host
}

// endLocked gives back the place of a fetch. A host that did not answer in time rests.
func (r *Remote) endLocked(raw string, err error) {
	delete(r.inflight, raw)
	name := hostOf(raw)
	host := r.hosts[name]
	if host == nil {
		return // forgiven meanwhile
	}
	host.asked--
	var late net.Error
	if errors.As(err, &late) && late.Timeout() {
		host.rests = r.now().Add(remoteHostRest)
	}
	if host.asked == 0 && !host.rests.After(r.now()) {
		delete(r.hosts, name)
	}
}

func (r *Remote) fetch(ctx context.Context, raw string) {
	began := r.now()
	data, err := fetchArtwork(ctx, r.client, raw)
	away := errors.Is(err, errArtworkAway)
	answered := err == nil || errors.Is(err, errArtworkAnswer)
	var asset Asset
	if err == nil {
		data, err = logoOf(ctx, data) // the bytes say what they are, never the name
	}
	if err == nil {
		asset, err = r.store.Put(ctx, "", data, Side)
		away = err != nil
	}
	if ctx.Err() != nil {
		return
	}
	r.mu.Lock()
	r.endLocked(raw, err)
	previous, known := r.entries[raw]
	if !previous.Checked.IsZero() {
		began = previous.Checked
	}
	if answered {
		r.answered = r.now()
	} else if away && r.answered.After(began) {
		away = false // another server did answer since the last try, so there is a network, and no such host
	}
	if !known || errors.Is(err, errArtworkOff) {
		r.mu.Unlock()
		return // forgotten or evicted meanwhile, or nothing was asked
	}
	before, hadBefore := r.store.Lookup(previous.Asset)
	entry := remoteEntry{Asset: asset.ID, Checked: r.now(), Used: previous.Used, Failures: 0, Away: 0,
		Borrowed: previous.Borrowed, returned: previous.returned, host: previous.host}
	if err != nil {
		entry.Asset, entry.Failures, entry.Away = "", previous.Failures, previous.Away+1
		if !away {
			entry.Failures, entry.Away = previous.Failures+1, 0
		}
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

// roomLocked makes room for one more URL. It lets go only of those that nobody
// looked at for a while: a full table refuses a new URL, because one that is
// forgotten too early would be asked again although it just failed.
func (r *Remote) roomLocked(now time.Time, borrow bool) bool {
	room := func() bool {
		if len(r.entries) >= remoteEntries {
			return false
		}
		borrowed := 0
		if borrow {
			for _, entry := range r.entries {
				if entry.Borrowed {
					borrowed++
				}
			}
		}
		return borrowed < remoteBorrowed
	}
	if room() {
		return true
	}
	for raw, entry := range r.entries {
		if !r.inflight[raw] && (entry.Used.Before(r.started) || now.Sub(entry.Used) >= remoteMissTTL) {
			delete(r.entries, raw)
		}
	}
	if borrow && !room() {
		r.dropReturnedLocked()
	}
	return room()
}

// dropReturnedLocked gives up the place of the borrowed URL that nothing looks at for the longest time, so that the end of
// a long catalog has its logos too. One with an image goes before one that failed, which would only fail again.
func (r *Remote) dropReturnedLocked() {
	var oldest string
	for raw, entry := range r.entries {
		if !entry.returned || r.inflight[raw] {
			continue
		}
		held := r.entries[oldest]
		if better := (entry.Asset != "") != (held.Asset != ""); oldest == "" || (better && entry.Asset != "") || (!better && entry.Used.Before(held.Used)) {
			oldest = raw
		}
	}
	delete(r.entries, oldest)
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
