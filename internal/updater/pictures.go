package updater

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/internal/version"
)

const (
	// maxPicture is above the limits that a picture is made under (150 KB, and 300 KB for one that moves).
	maxPicture      = 512 << 10
	maxPictureCache = 20 << 20
	// pictureStall is how long nothing may come. A picture that comes slowly is still coming, up to pictureTimeout.
	pictureStall   = 15 * time.Second
	pictureTimeout = 2 * time.Minute
	// A page shows a handful. More wait for their turn.
	picturesAtOnce = 4
)

var picturePath = regexp.MustCompile(`^/release-media/([0-9a-f]{64})\.webp$`)

// Pictures answers the windows for the pictures of release notes under /release-media/. The app carries the words of a release and not its pictures: one is
// fetched from the update server when a page first shows it, and kept in a small cache. Its name is the hash of its bytes, which the build or the signed notes
// vouch for, so nothing else is ever drawn. A picture that is not here yet is fetched only while mayFetch says so.
type Pictures struct {
	dir, base string
	mayFetch  func() bool
	remove    func(string) error
	client    *http.Client
	limit     int64
	turns     chan struct{}
	stall     time.Duration
	// Two windows, or a page and its enlarged picture, ask for one picture at once: it is fetched once.
	mu      sync.Mutex
	flights map[string]*flight
}

// flight is one fetch, and those who wait for it. When the last of them has gone, it ends.
type flight struct {
	done    chan struct{}
	stop    context.CancelFunc
	waiting int
	data    []byte
	err     error
}

// NewPictures keeps its cache in dir, which it makes when it has a picture for it.
func NewPictures(dir string, mayFetch func() bool) *Pictures {
	return newPictures(dir, feedBaseURL, http.DefaultClient, mayFetch)
}

func newPictures(dir, base string, client *http.Client, mayFetch func() bool) *Pictures {
	own := *client
	own.Transport = version.Transport(base, client.Transport)
	own.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Pictures{dir: dir, base: base, mayFetch: mayFetch, remove: os.Remove, client: &own, limit: maxPictureCache, turns: make(chan struct{}, picturesAtOnce), stall: pictureStall, mu: sync.Mutex{}, flights: map[string]*flight{}}
}

// Middleware answers the paths of pictures and passes on every other.
func (p *Pictures) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		match := picturePath.FindStringSubmatch(r.URL.Path)
		if match == nil {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		data, err := p.read(r.Context(), match[1])
		if err != nil {
			// The page draws the description in its place, and asks again when it is opened again.
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "image/webp")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		_, _ = w.Write(data) //nolint:gosec // The bytes are the WebP file of that hash, and are served as nothing else.
	})
}

func (p *Pictures) read(ctx context.Context, hash string) ([]byte, error) {
	file := filepath.Join(p.dir, hash+".webp")
	if data, ok := kept(file); ok && isPicture(data, hash) {
		now := time.Now()
		_ = os.Chtimes(file, now, now) // The one that was shown longest ago goes first.
		return data, nil
	}
	if !p.mayFetch() {
		return nil, errors.New("the person did not ask the update server for anything")
	}
	// Whoever asked first can leave: the others still wait for it.
	f := p.join(ctx, file, hash)
	select {
	case <-f.done:
		return f.data, f.err
	case <-ctx.Done():
		p.leave(hash, f)
		return nil, ctx.Err()
	}
}

func (p *Pictures) join(ctx context.Context, file, hash string) *flight {
	p.mu.Lock()
	defer p.mu.Unlock()
	f := p.flights[hash]
	if f == nil {
		own, stop := context.WithCancel(context.WithoutCancel(ctx))
		f = &flight{done: make(chan struct{}), stop: stop, waiting: 0, data: nil, err: nil}
		p.flights[hash] = f
		go p.bring(own, f, file, hash)
	}
	f.waiting++
	return f
}

func (p *Pictures) leave(hash string, f *flight) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if f.waiting--; f.waiting == 0 {
		f.stop()
		p.forget(hash, f)
	}
}

// forget is called with mu held. A later flight of the same picture stays.
func (p *Pictures) forget(hash string, f *flight) {
	if p.flights[hash] == f {
		delete(p.flights, hash)
	}
}

func (p *Pictures) bring(ctx context.Context, f *flight, file, hash string) {
	defer f.stop()
	f.data, f.err = p.fetch(ctx, hash)
	if f.err == nil {
		_ = p.keep(file, f.data) // A picture that could not be kept is still shown.
	}
	p.mu.Lock()
	p.forget(hash, f)
	p.mu.Unlock()
	close(f.done)
}

// kept reads a file of the cache. Anything that a picture can't be is not read: whoever put it there could make that take forever.
func kept(file string) ([]byte, bool) {
	info, err := os.Lstat(file) //nolint:gosec // The caller names a file of the cache.
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxPicture {
		return nil, false
	}
	data, err := os.ReadFile(file) //nolint:gosec // The caller names a file of the cache.
	return data, err == nil
}

func isPicture(data []byte, hash string) bool {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]) == hash && len(data) > 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP"
}

func (p *Pictures) fetch(ctx context.Context, hash string) ([]byte, error) {
	select {
	case p.turns <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-p.turns }()
	// The time runs from its turn on.
	ctx, cancel := context.WithTimeout(ctx, pictureTimeout)
	defer cancel()
	stalled := time.AfterFunc(p.stall, cancel)
	defer stalled.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.base+"/media/"+hash+".webp", nil) //nolint:gosec // The host is the feed's, and hash is 64 hexadecimal digits.
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(req) //nolint:gosec // As above.
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("update server returned %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(&moving{resp.Body, func() { stalled.Reset(p.stall) }}, maxPicture+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxPicture || !isPicture(data, hash) {
		return nil, errors.New("the picture is not the one that the notes name")
	}
	return data, nil
}

// moving says each time that something came.
type moving struct {
	from io.Reader
	came func()
}

func (m *moving) Read(into []byte) (int, error) {
	n, err := m.from.Read(into)
	if n > 0 {
		m.came()
	}
	return n, err
}

// keep writes a picture, and deletes the ones shown longest ago while the cache is over its limit.
func (p *Pictures) keep(file string, data []byte) error {
	if err := os.MkdirAll(p.dir, 0o700); err != nil {
		return err
	}
	part, err := os.CreateTemp(p.dir, "*.part")
	if err != nil {
		return err
	}
	_, err = io.Copy(part, bytes.NewReader(data))
	if err = errors.Join(err, part.Close()); err == nil {
		err = os.Rename(part.Name(), file) //nolint:gosec // Both are in the folder of the cache.
	}
	if err != nil {
		_ = os.Remove(part.Name())
		return err
	}
	return p.prune()
}

func (p *Pictures) prune() error {
	entries, err := os.ReadDir(p.dir)
	if err != nil {
		return err
	}
	type entry struct {
		name  string
		size  int64
		shown time.Time
	}
	files, total := make([]entry, 0, len(entries)), int64(0)
	for _, one := range entries {
		info, failed := one.Info()
		if failed != nil || !info.Mode().IsRegular() {
			continue
		}
		files = append(files, entry{name: one.Name(), size: info.Size(), shown: info.ModTime()})
		total += info.Size()
	}
	slices.SortFunc(files, func(a, b entry) int { return a.shown.Compare(b.shown) })
	// One that can't be deleted stays, and does not keep the others here.
	var failed []error
	for _, file := range files {
		if total <= p.limit {
			break
		}
		if err = p.remove(filepath.Join(p.dir, file.name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = append(failed, err)
			continue
		}
		total -= file.size
	}
	return errors.Join(failed...)
}
