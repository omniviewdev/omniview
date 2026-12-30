package organization

import (
	"context"
	"errors"
	"slices"
	"time"
)

// PinLifetime is how long a pinned set is good for. What was in it may be another set after that.
const PinLifetime = 10 * time.Minute

var (
	// ErrSelection is a selection that names no set, or two.
	ErrSelection = errors.New("a selection names a folder or connections")
	// ErrNoFolder is a selection of a folder that Home does not have.
	ErrNoFolder = errors.New("the folder is not there")
)

// Selection says which connections are meant: those of a folder, or chosen ones. They are named by plugin and key, never by a thing: nothing is stored of most of them.
type Selection struct {
	// Folder is the key of a folder of Home. A connection of a folder that stands in it is in it as well.
	Folder string
	// Keys are the chosen connections, where no folder is named.
	Keys []AddressKey
}

func (s *Selection) valid() bool {
	return (s.Folder == "") != (len(s.Keys) == 0) && !slices.ContainsFunc(s.Keys, func(key AddressKey) bool { return !validAddress(key) })
}

// PinnedSet is the connections of a selection as they were at one moment. It changes with nothing: who joins the folder later is not in it.
//
// It is NEVER A PERMISSION. It says which connections a person meant. Whoever reads or acts asks the host for each of them, each time.
type PinnedSet struct {
	// Name is that of the folder, and empty for chosen connections.
	Name string
	// At is when it was made, and Until when it stops being good for anything.
	At, Until time.Time
	// In are the connections, each once: those of a folder in its order, and chosen ones in theirs.
	In []Pinned
	// Waiting and Unlisted count the members of a folder that nobody can name now, and Rule says why the rule of the folder does not say all: there may be more than In has.
	Waiting, Unlisted int
	Rule              RuleState
}

// Pinned is a connection of a set. Name is what a person reads, empty where nobody knows one.
type Pinned struct {
	Key   AddressKey
	Name  string
	Place Place
}

// Holds says that the set is still good at a time.
func (p *PinnedSet) Holds(now time.Time) bool { return now.Before(p.Until) }

// Pin fixes the connections of a selection as they are now. It asks no plugin and starts no connection.
func (s *Service) Pin(ctx context.Context, selection Selection) (PinnedSet, error) {
	var none PinnedSet
	if err := ctx.Err(); err != nil {
		return none, err
	}
	if !selection.valid() {
		return none, ErrSelection
	}
	now := s.now()
	pin := pinning{set: PinnedSet{Name: "", At: now, Until: now.Add(PinLifetime), In: nil, Waiting: 0, Unlisted: 0, Rule: ""}, home: s.Home(), in: map[AddressKey]bool{}, by: nil}
	if selection.Folder != "" && !pin.folder(selection.Folder) {
		return none, ErrNoFolder
	}
	for _, key := range selection.Keys {
		pin.add(pin.named(s, key))
	}
	return pin.set, nil
}

type pinning struct {
	set  PinnedSet
	home *Home
	in   map[AddressKey]bool
	// by finds a row of Home by its connection. It is made when it is first asked.
	by map[AddressKey]int
}

func (p *pinning) add(one Pinned) {
	if !p.in[one.Key] {
		p.in[one.Key] = true
		p.set.In = append(p.set.In, one)
	}
}

func pinnedOf(row *Row) Pinned {
	return Pinned{Key: AddressKey{Plugin: row.Plugin, Connection: row.Key}, Name: row.Name, Place: row.Place}
}

// folder adds the members of a folder and of the folders below it, and says whether there is such a folder.
func (p *pinning) folder(key string) bool {
	parents := make(map[string]string, len(p.home.Folders))
	for i := range p.home.Folders {
		parents[p.home.Folders[i].Key] = p.home.Folders[i].Parent
	}
	if _, there := parents[key]; !there {
		return false
	}
	for i := range p.home.Folders {
		of := &p.home.Folders[i]
		if of.Key == key {
			p.set.Name = of.Name
		} else if !within(parents, of.Key, key) {
			continue
		}
		p.set.Waiting += of.Waiting
		p.set.Unlisted += of.Unlisted
		if of.Rule != "" {
			p.set.Rule = of.Rule
		}
		for _, at := range of.Rows {
			p.add(pinnedOf(&p.home.Rows[at]))
		}
	}
	return true
}

// named is a connection as Home says it, and one that Home does not show with where its plugin stands.
func (p *pinning) named(s *Service, key AddressKey) Pinned {
	if p.by == nil {
		p.by = make(map[AddressKey]int, len(p.home.Rows))
		for i := range p.home.Rows {
			p.by[AddressKey{Plugin: p.home.Rows[i].Plugin, Connection: p.home.Rows[i].Key}] = i
		}
	}
	if at, there := p.by[key]; there {
		return pinnedOf(&p.home.Rows[at])
	}
	place := s.around.Load().stands(key.Plugin)
	if place == PlaceListed {
		place = PlaceNotListed
	}
	return Pinned{Key: key, Name: "", Place: place}
}
