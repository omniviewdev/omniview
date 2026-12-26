// Package visualassets stores the images resource visuals show: content-addressed
// PNGs on disk, normalized from PNG or SVG input, retained by named roots and
// served to the UI at immutable URLs.
package visualassets

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// URLPrefix is the path the asset middleware serves.
const URLPrefix = "/_visuals/"

// DefaultGrace keeps an unreferenced asset long enough for an upload to be
// committed into a rule, and for every root to be retained again after a restart.
const DefaultGrace = 10 * time.Minute

// UserRoot holds the images the person's rules use. Unlike pack and remote
// images they cannot be produced again, so nothing is collected until the
// rules in effect have retained this root once.
const UserRoot = "user"

// Asset is a stored PNG. ID is the sha256 hex of its bytes.
type Asset struct {
	ID  string `json:"id"`
	URL string `json:"src"`
}

// Store is the content-addressed asset store.
type Store interface {
	// Put normalizes PNG or SVG input (see normalize) and stores the result; idempotent by content.
	Put(ctx context.Context, name string, data []byte) (Asset, error)
	Lookup(id string) (Asset, bool)
	// Retain replaces the ids a root references, e.g. "user" or "pack:kubernetes/kinds".
	// Assets no root references are deleted once their grace period passes.
	Retain(root string, ids []string)
}

// Disk is the Store on a host data directory.
type Disk struct {
	dir   string
	grace time.Duration
	now   func() time.Time

	mu     sync.Mutex
	used   map[string]time.Time // stored id → last put, release or open
	roots  map[string]map[string]struct{}
	await  map[string]bool // roots that must be retained once before any collection
	timer  *time.Timer
	closed bool
}

var _ Store = (*Disk)(nil)

// Open opens (creating) the store in dir. It collects nothing until UserRoot has been retained.
func Open(dir string) (*Disk, error) {
	return open(dir, DefaultGrace, time.Now, UserRoot)
}

func open(dir string, grace time.Duration, now func() time.Time, await ...string) (*Disk, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	d := &Disk{dir: dir, grace: grace, now: now, mu: sync.Mutex{}, used: make(map[string]time.Time),
		roots: make(map[string]map[string]struct{}), await: make(map[string]bool), timer: nil, closed: false}
	for _, root := range await {
		d.await[root] = true
	}
	opened := now()
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".put-") {
			_ = os.Remove(filepath.Join(dir, name)) // interrupted write
			continue
		}
		if id, ok := strings.CutSuffix(name, ".png"); ok && ValidID(id) && entry.Type().IsRegular() {
			d.used[id] = opened
		}
	}
	return d, nil
}

// ValidID reports whether id is a lowercase sha256 hex digest.
func ValidID(id string) bool {
	if len(id) != sha256.Size*2 {
		return false
	}
	for i := range len(id) {
		if c := id[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func assetOf(id string) Asset { return Asset{ID: id, URL: URLPrefix + id + ".png"} }

func (d *Disk) path(id string) string { return filepath.Join(d.dir, id+".png") }

// Put implements Store.
func (d *Disk) Put(ctx context.Context, name string, data []byte) (Asset, error) {
	if err := ctx.Err(); err != nil {
		return Asset{}, err
	}
	stored, err := normalize(name, data)
	if err != nil {
		return Asset{}, err
	}
	digest := sha256.Sum256(stored)
	id := hex.EncodeToString(digest[:])
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return Asset{}, errors.New("visual asset store is closed")
	}
	if _, ok := d.used[id]; !ok {
		if err = d.write(id, stored); err != nil {
			return Asset{}, err
		}
	}
	d.used[id] = d.now()
	return assetOf(id), nil
}

func (d *Disk) write(id string, data []byte) error {
	var suffix [8]byte
	_, _ = rand.Read(suffix[:])
	temp := filepath.Join(d.dir, ".put-"+hex.EncodeToString(suffix[:]))
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return fmt.Errorf("store visual asset: %w", err)
	}
	if err := os.Rename(temp, d.path(id)); err != nil {
		_ = os.Remove(temp)
		return fmt.Errorf("store visual asset: %w", err)
	}
	return nil
}

// read answers a stored image. One that is gone, or is not what its name says, is forgotten, so that it can be stored again.
func (d *Disk) read(id string) ([]byte, bool) {
	data, err := os.ReadFile(d.path(id))
	if digest := sha256.Sum256(data); err == nil && hex.EncodeToString(digest[:]) == id {
		return data, true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.used, id)
	return nil, false
}

// Lookup implements Store.
func (d *Disk) Lookup(id string) (Asset, bool) {
	d.mu.Lock()
	_, ok := d.used[id]
	d.mu.Unlock()
	if !ok {
		var none Asset
		return none, false
	}
	return assetOf(id), true
}

// Retain implements Store. Invalid ids are ignored.
func (d *Disk) Retain(root string, ids []string) {
	held := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if ValidID(id) {
			held[id] = struct{}{}
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	now := d.now()
	for id := range d.roots[root] {
		if _, kept := held[id]; !kept {
			if _, stored := d.used[id]; stored {
				d.used[id] = now // released: starts its grace period now
			}
		}
	}
	delete(d.await, root)
	if len(held) == 0 {
		delete(d.roots, root)
	} else {
		d.roots[root] = held
	}
	d.sweepLocked()
}

func (d *Disk) referencedLocked(id string) bool {
	for _, ids := range d.roots {
		if _, ok := ids[id]; ok {
			return true
		}
	}
	return false
}

// sweepLocked deletes every unreferenced asset whose grace has passed and
// schedules itself for the earliest one still within its grace. It waits for
// every awaited root: until then a missing reference may only mean not loaded yet.
func (d *Disk) sweepLocked() {
	if len(d.await) > 0 {
		return
	}
	now := d.now()
	var next time.Duration
	for id, used := range d.used {
		if d.referencedLocked(id) {
			continue
		}
		if left := d.grace - now.Sub(used); left > 0 {
			if next == 0 || left < next {
				next = left
			}
			continue
		}
		if err := os.Remove(d.path(id)); err == nil || errors.Is(err, os.ErrNotExist) {
			delete(d.used, id)
		}
	}
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
	if next > 0 {
		d.timer = time.AfterFunc(next, func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			if !d.closed {
				d.sweepLocked()
			}
		})
	}
}

// Close stops scheduled collection. Stored assets stay on disk.
func (d *Disk) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
}
