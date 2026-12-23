package problems

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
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
	// plugin and connection are of the subject, so that a removed connection leaves none.
	plugin, connection string
	// taken orders the snoozes by age.
	taken uint64
}

// fingerprint is what a snooze holds of a record: its sentence and the digest of its evidence.
func fingerprint(record *Record) string {
	sum := sha256.Sum256([]byte(record.Title + "\x00" + record.EvidenceDigest))
	return hex.EncodeToString(sum[:])
}

func (s snooze) holds(record *Record, now time.Time) bool {
	if !s.until.IsZero() {
		return s.until.After(now)
	}
	return s.fingerprint == fingerprint(record)
}

// Snooze hides one record until a time, or, with a zero time, until its sentence or evidence changes. It is in force
// also where it cannot be saved.
func (r *Registry) Snooze(source Source, key string, until time.Time) error {
	r.mu.Lock()
	it := r.sources[source][key]
	if it == nil || r.closed {
		r.mu.Unlock()
		return ErrNoRecord
	}
	now := time.Now()
	r.taken++
	id := identity{source, key}
	r.snoozes[id] = snooze{
		until: until, fingerprint: fingerprint(&it.said), plugin: it.said.Subject.Plugin, connection: it.said.Subject.Connection,
		taken: r.taken,
	}
	r.trim()
	r.derive(it, now)
	r.finish(true, now)
	return r.save()
}

// trim drops the oldest snoozes past the bound. mu is held.
func (r *Registry) trim() {
	for len(r.snoozes) > maxSnoozes {
		var oldest identity
		var age uint64
		for id, held := range r.snoozes {
			if age == 0 || held.taken < age {
				oldest, age = id, held.taken
			}
		}
		delete(r.snoozes, oldest)
		if it := r.sources[oldest.source][oldest.key]; it != nil {
			r.derive(it, time.Now())
		}
	}
}

// Unsnooze ends the snooze of one record. It is in force once saved.
func (r *Registry) Unsnooze(source Source, key string) error {
	id := identity{source, key}
	r.writing.Lock()
	defer r.writing.Unlock()
	r.mu.Lock()
	held, ok := r.snoozes[id]
	values := r.encode()
	r.mu.Unlock()
	if !ok {
		return nil
	}
	delete(values, id.name())
	if err := r.write(values); err != nil {
		return err
	}
	r.mu.Lock()
	// One that was taken while this was written stands.
	if now, still := r.snoozes[id]; !still || now.taken != held.taken {
		r.mu.Unlock()
		return nil
	}
	now := time.Now()
	delete(r.snoozes, id)
	if it := r.sources[id.source][id.key]; it != nil {
		r.derive(it, now)
	}
	r.finish(true, now)
	return nil
}

// Forget drops the snoozes of what was about a connection that was removed.
func (r *Registry) Forget(plugin, connection string) error {
	r.mu.Lock()
	now := time.Now()
	changed := false
	for id, held := range r.snoozes {
		if held.plugin != plugin || held.connection != connection {
			continue
		}
		delete(r.snoozes, id)
		if it := r.sources[id.source][id.key]; it != nil {
			r.derive(it, now)
			changed = true
		}
	}
	r.finish(changed, now)
	return r.save()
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
			"until": until, "fingerprint": held.fingerprint, "plugin": held.plugin, "connection": held.connection,
		}
	}
	return out
}

// load reads what was kept. A database that cannot be read is never written, so that what it holds is not lost.
func (r *Registry) load() {
	if r.db == nil {
		return
	}
	stored, err := r.db.LoadCategory(Category)
	if err != nil {
		r.down = true
		return
	}
	names := make([]string, 0, len(stored))
	for name := range stored {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names[:min(len(names), maxSnoozes)] {
		var parts []string
		value, ok := stored[name].(map[string]any)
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
		id := identity{Source{Name: parts[0], Plugin: parts[1], Connection: parts[2], Window: parts[3]}, parts[4]}
		r.taken++
		r.snoozes[id] = snooze{
			until: until, fingerprint: text("fingerprint"), plugin: text("plugin"), connection: text("connection"), taken: r.taken,
		}
	}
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
