package organization

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"
)

// CacheName is the name of the file beside the document that holds what Home shows before a plugin runs. It may be lost.
const CacheName = "organization-cache.json"

const (
	cacheFormat = 1
	// cacheEvery is how often it is written at most, but for the end of the host.
	cacheEvery = time.Minute
	// cachedConnections is how many connections of a plugin it holds.
	cachedConnections = 4096
)

type cache struct {
	Format int                  `json:"format"`
	Apps   map[string]cachedApp `json:"apps"`
	Opened []cachedOpened       `json:"opened"`
	By     By                   `json:"by,omitzero"`
	Folds  []Fold               `json:"folds,omitempty"`
	// Worked is how Home looked by itself.
	WorkedBy By     `json:"workedBy,omitzero"`
	Worked   []Fold `json:"worked,omitempty"`
}

type cachedApp struct {
	Name        string         `json:"name"`
	At          time.Time      `json:"at"`
	Connections []cachedCalled `json:"connections"`
	Gone        []cachedCalled `json:"gone,omitempty"`
}

type cachedCalled struct {
	ID   string    `json:"id"`
	Name string    `json:"name"`
	At   time.Time `json:"at,omitzero"`
	Facts
}

type cachedOpened struct {
	Plugin     string    `json:"plugin"`
	Connection string    `json:"connection"`
	At         time.Time `json:"at"`
}

// errNewerCache is of a cache that a newer build wrote: it is left as it is.
var errNewerCache = errors.New("a newer build wrote the cache of the organization")

func (f files) readCache() (*known, error) {
	k := &known{apps: map[string]app{}, opened: nil, laid: map[string]laid{}, standing: nil, settled: false, look: look{by: "", folds: nil, worked: worked{by: "", folds: nil}}}
	raw, err := os.ReadFile(f.path(CacheName))
	if errors.Is(err, fs.ErrNotExist) {
		return k, nil
	}
	if err != nil {
		return k, fmt.Errorf("read the cache of the organization: %w", withoutPath(err))
	}
	var held cache
	if json.Unmarshal(raw, &held) != nil {
		return k, errDamaged
	}
	if held.Format != cacheFormat {
		return k, errNewerCache
	}
	for plugin, one := range held.Apps {
		k.apps[plugin] = app{name: one.Name, listed: false, at: one.At, unread: false, missing: false, connections: calledOf(one.Connections), gone: calledOf(one.Gone)}
	}
	for _, one := range held.Opened[:min(len(held.Opened), maxOpened)] {
		k.opened = append(k.opened, opened{key: AddressKey{Plugin: one.Plugin, Connection: one.Connection}, at: one.At})
	}
	k.look = look{by: held.By, folds: held.Folds[:min(len(held.Folds), maxSaidFolds)], worked: worked{by: held.WorkedBy, folds: held.Worked}}
	return k, nil
}

func calledOf(held []cachedCalled) []called {
	out := make([]called, len(held))
	for i, one := range held {
		out[i] = called{id: one.ID, name: one.Name, at: one.At, facts: one.sound()}
	}
	return out
}

func cachedOf(all []called) []cachedCalled {
	out := make([]cachedCalled, min(len(all), cachedConnections))
	for i := range out {
		out[i] = cachedCalled{ID: all[i].id, Name: all[i].name, At: all[i].at, Facts: all[i].facts}
	}
	return out
}

// writeCache keeps what is known for the next start. Nothing is flushed: it may be lost.
func (f files) writeCache(k *known, at time.Time) error {
	held := cache{Format: cacheFormat, Apps: make(map[string]cachedApp, len(k.apps)), Opened: make([]cachedOpened, len(k.opened)), By: k.look.by, Folds: k.look.folds, WorkedBy: k.look.worked.by, Worked: k.look.worked.folds}
	for plugin, one := range k.apps {
		if k.stands(plugin) == PlaceListed {
			one.at = at
		}
		held.Apps[plugin] = cachedApp{Name: one.name, At: one.at, Connections: cachedOf(one.connections), Gone: cachedOf(one.gone)}
	}
	for i, one := range k.opened {
		held.Opened[i] = cachedOpened{Plugin: one.key.Plugin, Connection: one.key.Connection, At: one.at}
	}
	raw, err := json.Marshal(held, json.Deterministic(true))
	if err != nil {
		return fmt.Errorf("write the cache of the organization: %w", err)
	}
	path := f.path(CacheName)
	if err = os.WriteFile(path+newSuffix, raw, privateFile); err == nil {
		err = os.Rename(path+newSuffix, path)
	}
	if err != nil {
		return fmt.Errorf("write the cache of the organization: %w", withoutPath(err))
	}
	return nil
}

// tidyCache writes the cache when something is new, and says how long to wait before it is written next. Of the goroutine, and of Close after it.
func (s *Service) tidyCache(ending bool) time.Duration {
	s.mu.Lock()
	k, fresh := s.around.Load(), s.fresh
	left := cacheEvery - s.now().Sub(s.cachedAt)
	if s.foreignCache || len(k.apps) == 0 || !fresh && !ending {
		s.mu.Unlock()
		return 0
	}
	if left > 0 && left <= cacheEvery && !ending && !s.urgent {
		s.mu.Unlock()
		return left
	}
	s.fresh, s.urgent, s.cachedAt = false, false, s.now()
	s.mu.Unlock()
	k = s.named(k)
	s.Home()
	s.deriving.Lock()
	if s.worked.by != "" {
		k.look.worked = s.worked
	}
	s.deriving.Unlock()
	if err := s.files.writeCache(k, s.now()); err != nil {
		s.warn("what Home shows before a plugin runs could not be saved", err)
		s.mu.Lock()
		s.fresh = true
		s.mu.Unlock()
		return tryAgain
	}
	return 0
}

// named is what is known, with the names that a person reads now.
func (s *Service) named(k *known) *known {
	out := *k
	out.apps = make(map[string]app, len(k.apps))
	for plugin, one := range k.apps {
		one.name = s.appName(plugin, one)
		one.connections = s.shown(plugin, one)
		out.apps[plugin] = one
	}
	return &out
}

// appName is the name of a plugin, as it was until the host has said which are installed: before that it can name none.
func (s *Service) appName(plugin string, one app) string {
	s.mu.Lock()
	asked := s.known && s.options.AppName != nil
	s.mu.Unlock()
	if asked {
		if name := shortName(s.options.AppName(plugin)); name != "" {
			return name
		}
	}
	if one.name != "" {
		return one.name
	}
	return plugin
}
