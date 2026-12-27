package problems

import (
	"cmp"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"time"
)

// Category is where the snoozes are kept in the settings database.
const Category = "problems-v1"

// maxSnoozes bounds what is kept: past it the oldest goes.
const maxSnoozes = 1000

// Database is what the registry uses of the settings database.
type Database interface {
	LoadCategory(categoryID string) (map[string]any, error)
	SaveCategory(categoryID string, values map[string]any) error
}

// The errors of a snooze. Their texts are fixed.
var (
	ErrNoRecord = errors.New("there is no such problem")
	ErrNotSaved = errors.New("the snooze could not be saved")
)

// snooze is one record that a person does not want to see for a while.
type snooze struct {
	// until is when it ends, or zero for one that ends when the record says something else.
	until       time.Time
	fingerprint string
	// tied ends it also, before its time, when the record says something else.
	tied bool
	// plugin and connection are of what was snoozed, so that a removed connection leaves none.
	plugin, connection string
	// taken is its age: when it was taken, in nanoseconds, and after every one before it.
	taken int64
}

func (s snooze) holds(of marks, now time.Time) bool {
	if !s.until.IsZero() && !s.until.After(now) {
		return false
	}
	return !s.changes() || s.fingerprint == s.against(of)
}

// against is the mark of a record that the snooze is compared with.
func (s snooze) against(of marks) string {
	if s.until.IsZero() {
		return of.open
	}
	return of.timed
}

// changes says it ends when the record says something else.
func (s snooze) changes() bool { return s.tied || s.until.IsZero() }

// Snooze hides one record until a time, or, with a zero time, until its sentence, severity or evidence changes. It is in
// force also where it cannot be saved.
func (r *Registry) Snooze(source Source, key string, until time.Time) error {
	return r.snoozeIf(identity{source, key}, until, false, func() error { return nil })
}

// SnoozeSeen is [Registry.Snooze] of a problem that still is what it was when it was seen. A tied one also ends before
// its time when the record says something else: for what anyone but the host words.
func (r *Registry) SnoozeSeen(seen Seen, until time.Time, tied bool) error {
	id := identity{seen.Record.Source, seen.Record.Key}
	return r.snoozeIf(id, until, tied, func() error { return r.holds(seen) })
}

// snoozeIf takes a snooze where asked, under mu, says nothing against it.
func (r *Registry) snoozeIf(id identity, until time.Time, tied bool, asked func() error) error {
	// A closed registry runs no change, and holds nothing to snooze.
	refused := ErrNoRecord
	err := r.mutate(func(now time.Time) bool {
		it := r.sources[id.source][id.key]
		if it == nil {
			return false
		}
		if refused = asked(); refused != nil {
			return false
		}
		r.taken = max(r.taken+1, now.UnixNano())
		plugin, connection := ownerOf(&it.said, id.source)
		held := snooze{until: until.Round(0), fingerprint: "", tied: tied, plugin: plugin, connection: connection, taken: r.taken}
		held.fingerprint = held.against(it.marks)
		r.snoozes[id] = held
		r.moved[id] = true
		// One whose end has passed already is no snooze, and takes no place under the bound.
		r.settle(now)
		r.trim()
		return true
	})
	if refused != nil {
		return refused
	}
	return err
}

// SnoozeOf is until when the record of source and key is snoozed: the zero time for one that ends when the record says
// something else.
func (r *Registry) SnoozeOf(source Source, key string) (time.Time, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	held, ok := r.snoozes[identity{source, key}]
	return held.until, ok
}

// trim drops the oldest snoozes past the bound. mu is held.
func (r *Registry) trim() {
	over := len(r.snoozes) - r.kept
	if over <= 0 {
		return
	}
	oldest := slices.SortedFunc(maps.Keys(r.snoozes), func(a, b identity) int {
		return cmp.Compare(r.snoozes[a].taken, r.snoozes[b].taken)
	})
	for _, id := range oldest[:over] {
		delete(r.snoozes, id)
		r.moved[id] = true
	}
}

// Unsnooze ends the snooze of one record. It is in force once saved.
func (r *Registry) Unsnooze(source Source, key string) error {
	err := r.unsnooze(identity{source, key}, func() error { return nil })
	r.deliver()
	return err
}

// UnsnoozeSeen is [Registry.Unsnooze] of a problem that still is what it was when it was seen.
func (r *Registry) UnsnoozeSeen(seen Seen) error {
	err := r.unsnooze(identity{seen.Record.Source, seen.Record.Key}, func() error { return r.holds(seen) })
	r.deliver()
	return err
}

// unsnooze is the one writer from the write to the change in memory, so that no other writes the removed one back.
func (r *Registry) unsnooze(id identity, asked func() error) error {
	r.writing.Lock()
	defer r.writing.Unlock()
	r.mu.Lock()
	if err := asked(); err != nil {
		r.mu.Unlock()
		return err
	}
	held, ok := r.snoozes[id]
	values := r.encode()
	closed := r.closed
	r.mu.Unlock()
	if !ok || closed {
		return nil
	}
	delete(values, id.name())
	if err := r.write(values); err != nil {
		return err
	}
	ended := r.apply(func(time.Time) bool {
		// One that was taken while this was written stands.
		if now, still := r.snoozes[id]; still && now.taken == held.taken {
			delete(r.snoozes, id)
			r.moved[id] = true
		}
		return false
	})
	if !ended {
		return nil
	}
	// Another ended meanwhile: it is written too.
	r.mu.Lock()
	values = r.encode()
	r.mu.Unlock()
	return r.write(values)
}

// Forget drops the snoozes of what was about a connection that was removed.
func (r *Registry) Forget(plugin, connection string) error {
	return r.forget(removal{plugin, connection}, func(held snooze) bool { return held.plugin == plugin && held.connection == connection })
}

// name is the key of a snooze in the category: the parts as a list, so that no two records spell one key.
func (i identity) name() string {
	// A list of texts always encodes.
	out, _ := json.Marshal([]string{i.source.Name, i.source.Plugin, i.source.Connection, i.source.Window, i.key})
	return string(out)
}

// encode is the category as it is to be saved. mu is held.
func (r *Registry) encode() map[string]any {
	out := make(map[string]any, len(r.snoozes))
	for id, held := range r.snoozes {
		until := ""
		if !held.until.IsZero() {
			until = held.until.UTC().Format(time.RFC3339Nano)
		}
		out[id.name()] = map[string]any{
			"until": until, "fingerprint": held.fingerprint, "plugin": held.plugin, "connection": held.connection, "tied": held.tied,
			"taken": strconv.FormatInt(held.taken, 10),
		}
	}
	return out
}

// load reads what was kept, the newest where there is more than the bound. A database that cannot be read is never
// written, so that what it holds is not lost.
func (r *Registry) load() {
	if r.db == nil {
		return
	}
	stored, err := r.db.LoadCategory(Category)
	if err != nil {
		r.down = true
		return
	}
	for name, raw := range stored {
		var parts []string
		value, ok := raw.(map[string]any)
		if !ok || json.Unmarshal([]byte(name), &parts) != nil || len(parts) != 5 {
			continue
		}
		text := func(field string) string {
			out, _ := value[field].(string)
			return out
		}
		var until time.Time
		if written := text("until"); written != "" {
			if until, err = time.Parse(time.RFC3339Nano, written); err != nil {
				continue
			}
		}
		// One whose end has passed takes no place under the bound.
		if !until.IsZero() && !until.After(r.now()) {
			continue
		}
		taken, _ := strconv.ParseInt(text("taken"), 10, 64)
		id := identity{Source{Name: parts[0], Plugin: parts[1], Connection: parts[2], Window: parts[3]}, parts[4]}
		r.snoozes[id] = snooze{
			until: until, fingerprint: text("fingerprint"), tied: value["tied"] == true, plugin: text("plugin"), connection: text("connection"), taken: taken,
		}
		r.taken = max(r.taken, taken)
	}
	r.trim()
	clear(r.moved)
	// What has ended since is settled by the first change, and a time that ends before one is waited for.
	r.arm(r.nextDue())
}

// save writes the snoozes as they are in force now.
func (r *Registry) save() error {
	r.writing.Lock()
	defer r.writing.Unlock()
	r.mu.Lock()
	values := r.encode()
	r.mu.Unlock()
	return r.write(values)
}

// write is held by the one writer.
func (r *Registry) write(values map[string]any) error {
	switch {
	case r.db == nil:
		return nil
	case r.down:
		return ErrNotSaved
	}
	if err := r.db.SaveCategory(Category, values); err != nil {
		return ErrNotSaved
	}
	return nil
}
