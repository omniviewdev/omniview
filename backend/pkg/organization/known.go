package organization

import (
	"maps"
	"slices"
	"strings"
	"time"
)

const (
	// maxGone is how many connections of a plugin that are no longer listed are remembered by name.
	maxGone = 256
	// maxNameRunes is where a name is cut. A window shows no longer one.
	maxNameRunes = 200
)

// known is what the host knows of the connections beside what is stored: what each plugin listed, when a person opened one, and what a plugin keeps itself. One that
// was published is never changed.
type known struct {
	apps map[string]app
	// opened is newest first, each connection once.
	opened []opened
	laid   map[string]laid
	// standing is how each plugin runs, as the host said last. settled says that it started them all.
	standing map[string]Standing
	settled  bool
	// look is how a person wants Home to look.
	look look
}

// Standing is how a plugin runs.
type Standing string

const (
	// StandingRunning: it runs, and says itself what it lists.
	StandingRunning Standing = "running"
	// StandingStarting: it is started, or will be.
	StandingStarting Standing = "starting"
	// StandingOff: a person turned it off.
	StandingOff Standing = "off"
	// StandingFailed: it did not start, or stopped and does not come back.
	StandingFailed Standing = "failed"
	// StandingNone: it does not run, and nothing starts it now.
	StandingNone Standing = "none"
)

// app is a plugin and the connections that it listed last.
type app struct {
	name string
	// listed says that it was in this run. at is when an earlier run knew it last.
	listed bool
	at     time.Time
	// unread says that the plugin could not say its connections when it was asked last.
	unread bool
	// missing says that the plugin is not installed.
	missing     bool
	connections []called
	// gone are those that it listed before and does not list now, the last ones first.
	gone []called
}

// called is a connection by its name: what the plugin calls it now, or what a person read for it when it was listed last. at is when that was, of one that is gone.
type called struct {
	id, name string
	at       time.Time
	facts    Facts
}

type opened struct {
	key AddressKey
	at  time.Time
}

// learn publishes what the host knows after a change of it. The caller holds mu.
func (s *Service) learn(change func(*known)) {
	was := s.around.Load()
	next := &known{apps: maps.Clone(was.apps), opened: was.opened, laid: maps.Clone(was.laid), standing: maps.Clone(was.standing), settled: was.settled, look: was.look}
	change(next)
	s.around.Store(next)
	s.fresh = true
	s.stir()
}

// learnListed notes what a plugin calls its connections. The caller holds mu.
func (s *Service) learnListed(plugin string, listed []Listed) {
	now := make([]called, 0, len(listed))
	there := make(map[string]bool, len(listed))
	for i := range listed {
		id := listed[i].Connection
		if there[id] || !validAddress(AddressKey{Plugin: plugin, Connection: id}) {
			continue
		}
		there[id] = true
		now = append(now, called{id: id, name: listed[i].Name, at: time.Time{}, facts: listed[i].Facts.sound()})
	}
	around := s.around.Load()
	was, heard := around.apps[plugin]
	s.urgent = s.urgent || !heard // The next start has nothing to show of it until it is written.
	if was.listed && !was.missing && !was.unread && slices.Equal(now, was.connections) {
		return
	}
	at := was.at
	if around.stands(plugin) == PlaceListed {
		at = s.now()
	}
	var gone []called
	for _, one := range s.shown(plugin, was) {
		if !there[one.id] {
			gone = append(gone, called{id: one.id, name: one.name, at: at, facts: one.facts})
		}
	}
	for _, one := range was.gone {
		if !there[one.id] {
			gone = append(gone, one)
		}
	}
	s.learn(func(k *known) {
		k.apps[plugin] = app{name: was.name, listed: true, at: at, unread: false, missing: false, connections: now, gone: gone[:min(len(gone), maxGone)]}
	})
}

// learnInstalled notes whether a plugin is installed. The caller holds mu.
func (s *Service) learnInstalled(plugin string, installed bool) {
	was, there := s.around.Load().apps[plugin]
	if !there || was.missing != installed {
		return
	}
	s.learn(func(k *known) {
		was.missing = !installed
		if was.listed {
			was.connections = s.shown(plugin, was)
			was.listed, was.at = false, s.now()
		}
		k.apps[plugin] = was
	})
}

// Unread notes that a plugin could not say its connections. Those that it listed before stay, as they were then.
func (s *Service) Unread(plugin string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	was, there := s.around.Load().apps[plugin]
	if !there || was.unread {
		return
	}
	s.learn(func(k *known) {
		if k.stands(plugin) == PlaceListed {
			was.at = s.now()
		}
		was.unread = true
		k.apps[plugin] = was
	})
}

// Stand asks how each plugin runs of which something is known. It is asked again after each change, and the last answer counts: of may wait.
func (s *Service) Stand(of func(plugin string) Standing) {
	s.asking.Lock()
	defer s.asking.Unlock()
	around := s.around.Load()
	now := make(map[string]Standing, len(around.apps))
	for plugin := range around.apps {
		now[plugin] = of(plugin)
	}
	for plugin := range around.laid {
		if _, asked := now[plugin]; !asked {
			now[plugin] = of(plugin)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if maps.Equal(now, s.around.Load().standing) {
		return
	}
	s.learn(func(k *known) {
		before := *k
		k.standing = now
		for plugin, one := range k.apps {
			if before.stands(plugin) == PlaceListed && k.stands(plugin) != PlaceListed {
				one.at = s.now()
				k.apps[plugin] = one
			}
		}
	})
}

// Renamed notes that a person gave a connection another name.
func (s *Service) Renamed(string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.learn(func(*known) {})
}

// stands is where the connections stand that a plugin listed last.
func (k *known) stands(plugin string) Place {
	of, standing := k.apps[plugin], k.standing[plugin]
	switch {
	case of.missing:
		return PlaceAppMissing
	case standing == StandingOff:
		return PlaceTurnedOff
	case standing == StandingFailed:
		return PlaceUnreadable
	case standing == StandingNone && k.settled:
		return PlaceNotStarted
	case standing == StandingStarting || standing == StandingNone:
		return PlaceStarting
	case of.unread:
		return PlaceUnreadable
	case of.listed:
		return PlaceListed
	case standing == StandingRunning:
		return PlaceReading
	default:
		return PlaceStarting
	}
}

// heard says that a plugin listed a connection once.
func (k *known) heard(key AddressKey) bool {
	of, by := k.apps[key.Plugin], func(one called) bool { return one.id == key.Connection }
	return slices.ContainsFunc(of.connections, by) || slices.ContainsFunc(of.gone, by)
}

// keeps says that a plugin keeps something itself of a connection that Home shows.
func (k *known) keeps(key AddressKey) bool {
	laid := k.laid[key.Plugin]
	marks := laid.Marks[key.Connection]
	return marks.said() || slices.Contains(laid.Favourites, key.Connection) ||
		slices.ContainsFunc(laid.Folders, func(one KeptFolder) bool { return slices.Contains(one.Members, key.Connection) })
}

// learnRemoved notes that a connection is no longer listed, before its plugin lists the others. The caller holds mu.
func (s *Service) learnRemoved(key AddressKey) {
	was := s.around.Load().apps[key.Plugin]
	i := slices.IndexFunc(was.connections, func(one called) bool { return one.id == key.Connection })
	if i < 0 {
		return
	}
	s.learn(func(k *known) {
		one := s.shown(key.Plugin, was)[i]
		one.at = s.now()
		was.connections = slices.Delete(slices.Clone(was.connections), i, i+1)
		was.gone = slices.Insert(slices.Clone(was.gone), 0, one)
		was.gone = was.gone[:min(len(was.gone), maxGone)]
		k.apps[key.Plugin] = was
	})
}

func shortName(name string) string {
	name = strings.TrimSpace(strings.ToValidUTF8(name, "\uFFFD"))
	at := 0
	for i := range name {
		if at == maxNameRunes {
			return name[:i]
		}
		at++
	}
	return name
}

// shown are the connections of a plugin by the names that a person reads. They may name one that is listed without a listing, so it is asked each time.
func (s *Service) shown(plugin string, of app) []called {
	if !of.listed {
		return of.connections
	}
	out := make([]called, len(of.connections))
	for i, one := range of.connections {
		if s.options.ConnectionName != nil {
			one.name = s.options.ConnectionName(plugin, one.id, one.name)
		}
		one.name = shortName(one.name)
		out[i] = one
	}
	return out
}
