package devdisk

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	transcriptSuffix  = ".jsonl"
	sessionHeaderSize = 64 << 10
)

type sessions struct{}

func newSessions() Provider { return sessions{} }

func (sessions) Area() Area {
	return Area{
		ID: "omp-sessions", Title: "omp sessions", Symbol: "bubble.left.and.text.bubble.right",
		Description: "Agent session history and other data that omp keeps.",
	}
}

func sessionRoot(home string) string { return filepath.Join(home, ".omp", "agent", "sessions") }

// ompSession is one transcript with its artifact directory of the same name.
type ompSession struct {
	transcript, artifacts string
	bytes, files          int64
	newest                time.Time
}

// measureEntries measures the entries of dir side by side. The time of each
// entry itself counts as a write.
func measureEntries(ctx context.Context, measure measureFunc, dir string, entries []fs.DirEntry) ([]Usage, error) {
	usages := make([]Usage, len(entries))
	failures := make([]error, len(entries))
	checkEach(len(entries), func(i int) {
		usages[i], failures[i] = measure(ctx, filepath.Join(dir, entries[i].Name()))
		if info, err := entries[i].Info(); err == nil {
			usages[i].touch(info.ModTime())
		}
	})
	return usages, errors.Join(failures...)
}

// readProject measures a project directory once and groups it into sessions.
func readProject(ctx context.Context, measure measureFunc, dir string) (Usage, []ompSession, error) {
	var total Usage
	entries, err := os.ReadDir(dir)
	if err != nil {
		return total, nil, err
	}
	byName := map[string]*ompSession{}
	for _, entry := range entries {
		if stem, found := strings.CutSuffix(entry.Name(), transcriptSuffix); found && entry.Type().IsRegular() {
			byName[stem] = &ompSession{
				transcript: filepath.Join(dir, entry.Name()), artifacts: "", bytes: 0, files: 0, newest: time.Time{},
			}
		}
	}
	usages, err := measureEntries(ctx, measure, dir, entries)
	if err != nil {
		return total, nil, err
	}
	for i, entry := range entries {
		usage := usages[i]
		total.add(usage)
		var session *ompSession
		if entry.IsDir() {
			if session = byName[entry.Name()]; session != nil {
				session.artifacts = filepath.Join(dir, entry.Name())
			}
		} else if stem, isTranscript := strings.CutSuffix(entry.Name(), transcriptSuffix); isTranscript {
			session = byName[stem]
		}
		if session == nil {
			continue
		}
		session.bytes += usage.Bytes
		session.files += usage.Files
		if usage.Newest.After(session.newest) {
			session.newest = usage.Newest
		}
	}
	found := make([]ompSession, 0, len(byName))
	for _, session := range byName {
		found = append(found, *session)
	}
	return total, found, nil
}

func (s ompSession) idle(env *Env) bool {
	return env.Now.Sub(s.newest) > time.Duration(env.Policy.SessionMaxAgeDays)*24*time.Hour
}

func (p sessions) Scan(ctx context.Context, env *Env) ([]Item, error) {
	root := sessionRoot(env.Home)
	entries, err := os.ReadDir(root)
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("scan omp sessions: %w", err)
	}
	var items []Item
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		item, listed := p.project(ctx, env, root, entry.Name())
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if listed {
			items = append(items, item)
		}
	}
	kept, err := p.kept(ctx, env)
	if err != nil {
		return nil, err
	}
	return append(items, kept...), nil
}

// project describes the sessions of one project. It reports false for an empty one.
func (p sessions) project(ctx context.Context, env *Env, root, name string) (Item, bool) {
	dir := filepath.Join(root, name)
	total, found, err := readProject(ctx, env.Sizes.Measure, dir)
	item := placeItem(p.Area().ID, dir, projectTitle(env.Home, name, found))
	if err != nil {
		item.note("unmeasured", false, "Could not measure it: "+err.Error())
		return item, true
	}
	if total.Files == 0 && total.Bytes == 0 {
		return item, false
	}
	item.Bytes, item.Files, item.LastUsed = total.Bytes, total.Files, total.Newest
	old := 0
	for _, session := range found {
		if session.idle(env) {
			old++
			item.Reclaimable += session.bytes
		}
	}
	item.Detail = fmt.Sprintf("%d of %d sessions idle over %d days", old, len(found), env.Policy.SessionMaxAgeDays)
	if old > 0 {
		// The project and its recent sessions stay, so this is a trim.
		item.Tier, item.Action = TierReview, ActionTrim
		item.note("history", false, "Deleting history cannot be undone.")
	} else {
		item.note("recent", false, "No session is old enough to offer.")
	}
	return item, true
}

// kept lists what omp keeps beside its sessions.
func (p sessions) kept(ctx context.Context, env *Env) ([]Item, error) {
	var items []Item
	for _, place := range []struct{ path, title, message string }{
		{"logs", "omp logs", "omp manages its own logs."},
		{filepath.Join("run", "daemons"), "omp daemons", "Running omp services use it."},
		{"browser-profiles", "omp browser profiles", "Holds browser logins and settings."},
		{filepath.Join("agent", "blobs"), "omp blobs", "Session transcripts of every project refer to these files."},
	} {
		item := placeItem(p.Area().ID, filepath.Join(env.Home, ".omp", place.path), place.title)
		if _, err := os.Lstat(item.Path); err != nil {
			continue
		}
		measured, err := measureItem(ctx, env.Sizes.measureDaily(env.Now), &item)
		if err != nil {
			return nil, err
		}
		if measured {
			item.note("kept", false, place.message)
		}
		items = append(items, item)
	}
	return items, nil
}

// projectTitle prefers the working directory that a transcript records, because
// the directory name cannot tell a slash from a dash.
func projectTitle(home, name string, found []ompSession) string {
	for _, session := range found {
		cwd := transcriptDirectory(session.transcript)
		if cwd == "" {
			continue
		}
		if cwd == home {
			return "~"
		}
		if isBelow(home, cwd) {
			return "~" + strings.TrimPrefix(cwd, home)
		}
		return cwd
	}
	if inner, found := strings.CutPrefix(name, "--"); found {
		return "/" + strings.TrimSuffix(inner, "--")
	}
	if rest := strings.TrimPrefix(name, "-"); rest != "" {
		return "~/" + rest
	}
	return "~"
}

func transcriptDirectory(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	lines := bufio.NewScanner(io.LimitReader(file, sessionHeaderSize))
	lines.Buffer(nil, sessionHeaderSize)
	for lines.Scan() {
		var header struct {
			Type string `json:"type"`
			Cwd  string `json:"cwd"`
		}
		if json.Unmarshal(lines.Bytes(), &header) == nil && header.Type == "session" {
			return header.Cwd
		}
	}
	return ""
}

// Prune removes the sessions that are idle now. It never removes the project
// directory, and age alone protects a session that is in use.
func (p sessions) Prune(ctx context.Context, env *Env, item Item) (int64, error) {
	info, err := os.Lstat(item.Path)
	if err != nil || !info.IsDir() || filepath.Dir(item.Path) != sessionRoot(env.Home) ||
		item.Action != ActionTrim || item.Tier != TierReview {
		return 0, fmt.Errorf("prune sessions in %s: %w", item.Path, ErrChanged)
	}
	_, found, err := readProject(ctx, Measure, item.Path)
	if err != nil {
		return 0, fmt.Errorf("prune sessions in %s: %w", item.Path, err)
	}
	var freed int64
	removed := false
	for _, session := range found {
		if !session.idle(env) {
			continue
		}
		// The transcript goes last, so a failed removal leaves a listed session.
		for _, path := range []string{session.artifacts, session.transcript} {
			if path == "" {
				continue
			}
			if removeErr := removeTree(ctx, path); removeErr != nil {
				return freed, fmt.Errorf("remove session %s: %w", session.transcript, removeErr)
			}
		}
		freed += session.bytes
		removed = true
	}
	if !removed {
		return 0, fmt.Errorf("prune sessions in %s: %w", item.Path, ErrChanged)
	}
	return freed, nil
}
