package devoutputs

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsession"
)

func aggregateJournalFixture(b *testing.B) (scope, journal, string) {
	b.Helper()
	base, err := filepath.EvalSymlinks(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	root := filepath.Join(base, "workspaces", "feature")
	repo := filepath.Join(root, "host")
	if err = os.MkdirAll(repo, 0700); err != nil {
		b.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(repo, "package.json"), []byte(`{"name":"host"}`), 0600); err != nil {
		b.Fatal(err)
	}
	s, err := newScope(devcontract.ResolvedWorkspace{Root: root, Manifest: devcontract.WorkspaceManifest{
		WorkspaceID:  "55555555-5555-4555-8555-555555555555",
		Repositories: []devcontract.Repository{{ID: "omniview", Directory: "host"}},
	}})
	if err != nil {
		b.Fatal(err)
	}
	if err = ensureMetadataDirectory(s, s.directory); err != nil {
		b.Fatal(err)
	}
	aggregate, err := s.spec(root, modules)
	if err != nil {
		b.Fatal(err)
	}
	cache, err := s.spec(repo, viteCache)
	if err != nil {
		b.Fatal(err)
	}

	// Model a pnpm store without timing a filesystem scan or creating thousands of files.
	dir := item{Kind: "directory", Mode: os.ModeDir | 0755}
	store := snapshot{".": dir, ".pnpm": dir}
	for pkg := range 128 {
		name := fmt.Sprintf("package-%03d", pkg)
		dist := filepath.Join(".pnpm", name+"@1.2.3", "node_modules", name, "dist")
		for path := dist; path != ".pnpm"; path = filepath.Dir(path) {
			store[path] = dir
		}
		for file := range 32 {
			path := filepath.Join(dist, fmt.Sprintf("chunk-%02d.js", file))
			store[path] = item{Kind: "file", Mode: 0644, Hash: fmt.Sprintf("%x", sha256.Sum256([]byte(path)))}
		}
	}
	seed := emptyJournal(s)
	seed.Entries[keyOf(aggregate)] = &outputEntry{Spec: aggregate, Expected: store}
	key := keyOf(cache)
	seed.Entries[key] = &outputEntry{Spec: cache, Expected: snapshot{}, Live: map[string]bool{}}

	return s, seed, key
}

func BenchmarkLockedAggregateJournal(b *testing.B) {
	s, seed, key := aggregateJournalFixture(b)
	for _, tc := range []struct {
		name  string
		write func(scope, *journal) error
	}{
		{"plain", func(s scope, j *journal) error { return devsession.WritePrivateJSON(s.path, j) }},
		{"save", save},
	} {
		b.Run(tc.name, func(b *testing.B) {
			if err := tc.write(s, &seed); err != nil {
				b.Fatal(err)
			}
			update := func(j *journal) error {
				const token = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
				live := j.Entries[key].Live
				if live[token] {
					delete(live, token)
				} else {
					live[token] = true
				}
				return tc.write(s, j)
			}
			b.ReportAllocs()
			for b.Loop() {
				if err := locked(b.Context(), s, update); err != nil {
					b.Fatal(err)
				}
			}
			info, err := os.Stat(s.path)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportMetric(float64(info.Size()), "stored-B/op")
		})
	}
}
