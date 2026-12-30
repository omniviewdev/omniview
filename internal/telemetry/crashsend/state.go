package crashsend

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// StateFileName is the limit state, in the telemetry directory.
const StateFileName = "crashsend.json"

const (
	stateVersion = 1
	dirMode      = 0o700
	fileMode     = 0o600
	// maxFingerprints, maxNotified and maxHistory bound the lists the state keeps.
	maxFingerprints = 100
	maxNotified     = 200
	maxHistory      = 10
)

// persisted is the content of crashsend.json.
type persisted struct {
	Version int `json:"version"`
	// Uploads are the times of the uploads of the last 24 hours.
	Uploads []time.Time `json:"uploads,omitempty"`
	// Fingerprints holds, for each fingerprint sent in the last 24 hours, when it was sent, and the number of crashes counted
	// into the next upload of it. An entry with a count outlives the 24 hours.
	Fingerprints map[string]fingerprintState `json:"fingerprints,omitempty"`
	// Notified are the ids of the reports the person was told about, so that no start tells twice.
	Notified []string `json:"notified,omitempty"`
	// History are the host crashes seen, newest last, for the crash-loop check.
	History []crashRecord `json:"history,omitempty"`
}

type fingerprintState struct {
	SentAt    time.Time `json:"sent_at"`
	Coalesced int       `json:"coalesced,omitempty"`
}

// crashRecord is one host crash: when it ended and how long the session had run.
type crashRecord struct {
	ID     string    `json:"id"`
	End    time.Time `json:"end"`
	Uptime int64     `json:"uptime_s"`
}

// stateFile is crashsend.json. One process owns it.
type stateFile struct {
	path string
	mu   sync.Mutex
	v    persisted
}

// openState loads the state in dir (the telemetry directory). A missing or unreadable file is an empty state.
func openState(dir string) *stateFile {
	f := &stateFile{path: filepath.Join(dir, StateFileName), mu: sync.Mutex{}, v: persisted{Version: stateVersion, Uploads: nil, Fingerprints: nil, Notified: nil, History: nil}}
	data, err := os.ReadFile(f.path)
	if err != nil {
		return f
	}
	var v persisted
	if json.Unmarshal(data, &v) != nil || v.Version != stateVersion {
		return f
	}
	f.v = v
	return f
}

// view runs fn on the state under the lock; fn must not change it.
func (f *stateFile) view(fn func(*persisted)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(&f.v)
}

// update runs fn on a copy of the state and writes the result atomically. On a failed write the state stays as it was.
func (f *stateFile) update(now time.Time, fn func(*persisted)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	next := f.v.clone()
	fn(&next)
	next.prune(now)
	if err := writeAtomic(f.path, &next); err != nil {
		return err
	}
	f.v = next
	return nil
}

func (p *persisted) clone() persisted {
	c := *p
	c.Uploads = slices.Clone(p.Uploads)
	c.Notified = slices.Clone(p.Notified)
	c.History = slices.Clone(p.History)
	c.Fingerprints = make(map[string]fingerprintState, len(p.Fingerprints))
	for k, v := range p.Fingerprints {
		c.Fingerprints[k] = v
	}
	return c
}

// prune drops what no limit needs any more.
func (p *persisted) prune(now time.Time) {
	cutoff := now.Add(-24 * time.Hour)
	p.Uploads = slices.DeleteFunc(p.Uploads, func(t time.Time) bool { return !t.After(cutoff) })
	for fp, st := range p.Fingerprints {
		if st.Coalesced == 0 && !st.SentAt.After(cutoff) {
			delete(p.Fingerprints, fp)
		}
	}
	for len(p.Fingerprints) > maxFingerprints {
		oldest, first := "", true
		for fp, st := range p.Fingerprints {
			if first || st.SentAt.Before(p.Fingerprints[oldest].SentAt) {
				oldest, first = fp, false
			}
		}
		delete(p.Fingerprints, oldest)
	}
	if len(p.Notified) > maxNotified {
		p.Notified = p.Notified[len(p.Notified)-maxNotified:]
	}
	if len(p.History) > maxHistory {
		p.History = p.History[len(p.History)-maxHistory:]
	}
	if len(p.Uploads) == 0 {
		p.Uploads = nil
	}
}

// writeAtomic replaces path with the JSON of v: a synced temp file renamed over the old file.
func writeAtomic(path string, v *persisted) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
		return fmt.Errorf("crashsend: create directory: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".crashsend-*.tmp")
	if err != nil {
		return fmt.Errorf("crashsend: create temp file: %w", err)
	}
	name := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(name)
		return fmt.Errorf("crashsend: write state: %w", err)
	}
	if err = tmp.Chmod(fileMode); err != nil {
		return fail(err)
	}
	if _, err = tmp.Write(data); err != nil {
		return fail(err)
	}
	if err = tmp.Sync(); err != nil {
		return fail(err)
	}
	if err = tmp.Close(); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("crashsend: write state: %w", err)
	}
	if err = os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("crashsend: write state: %w", err)
	}
	return nil
}
