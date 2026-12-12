package devworkspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Exercise the watch transaction's host consumer, not just affected's node list.
// A refusal at the host boundary proves selection without inventing a successful
// native build or readiness observation.
func TestNativeContentChangesReachOwnedHostRebuild(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: dev workspace, real git worktrees and child processes")
	}
	t.Parallel()
	// Every case removes its input. The owned watch transaction needs only
	// the host and SDK sources, not unrelated UI and plugin compositions.
	g, _, hooks, _ := feedbackWatchFixture(t, graphFixtureOptions{NativeOnly: true})
	for _, extension := range []string{".go", ".c", ".h", ".m", ".mm", ".cc", ".cpp", ".cxx", ".hh", ".hpp", ".hxx", ".f", ".F", ".for", ".f90", ".s", ".S", ".sx", ".swig", ".swigcxx", ".syso"} {
		t.Run(extension, func(t *testing.T) {
			path := filepath.Join(g.workspace.Root, "host", "internal", "native", "bridge"+extension)
			// Keep the failed transaction's graph for the next source mutation.
			// Each step must retry the host with the latest source state.
			for _, operation := range []string{"add", "edit", "remove"} {
				want := operation + " native input\n"
				if operation == "remove" {
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
				} else {
					writeGraphFixture(t, path, want)
				}
				refused := errors.New("native host consumer refused publication")
				calls := 0
				hooks.HostRebuildAndWait = func(context.Context, HostBuildRequest) (map[string]bool, error) {
					calls++
					raw, err := os.ReadFile(path)
					if operation == "remove" {
						if !os.IsNotExist(err) {
							t.Fatalf("host did not consume removal: %v", err)
						}
					} else if err != nil || string(raw) != want {
						t.Fatalf("host consumed stale input: %q, %v", raw, err)
					}
					return nil, refused
				}
				if err := g.rebuildChange(context.Background(), []string{path}, hooks); !errors.Is(err, refused) {
					t.Fatalf("native %s did not reach refusing host consumer: %v", operation, err)
				}
				if calls != 1 {
					t.Fatalf("host consumer called %d times", calls)
				}
			}
		})
	}
}

func TestLiveFrontendContentChangesDoNotReplaceHost(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: dev workspace, real git worktrees and child processes")
	}
	t.Parallel()
	g, _, hooks, _ := feedbackWatchFixture(t, graphFixtureOptions{NoUI: true})
	for _, extension := range []string{".js", ".tsx", ".css"} {
		t.Run(extension, func(t *testing.T) {
			// Each case removes its input before the next watch transaction.
			path := filepath.Join(g.workspace.Root, "host", "ui", "native-control"+extension)
			writeGraphFixture(t, path, "changed frontend input\n")
			t.Cleanup(func() {
				if err := os.Remove(path); err != nil {
					t.Error(err)
				}
			})
			hooks.HostRebuildAndWait = func(context.Context, HostBuildRequest) (map[string]bool, error) {
				t.Error("live frontend change reached native host replacement")
				return nil, errors.New("unexpected native build")
			}
			if err := g.rebuildChange(context.Background(), []string{path}, hooks); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestNativeLiveWatchReplacesHostOnlyForChangedConsentOutput(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: dev workspace, real git worktrees and child processes")
	}
	t.Parallel()
	ctx := context.Background()
	g, s, hooks, _ := feedbackWatchFixture(t, graphFixtureOptions{NativeOnly: true})
	host := outputGraphNode(t, g, "host-frontend")
	shellSource := filepath.Join(host.Directory, "ui-next", "App.tsx")
	consentSource := filepath.Join(host.Directory, "consent-ui", "ConsentPage.tsx")
	const consentAsset = "assets/consent/standalone.js"
	writeGraphFixture(t, shellSource, "initial shell")
	writeGraphFixture(t, consentSource, "initial consent")
	stageNativeFrontendFixture(g, host.Directory, shellSource, consentSource, consentAsset)
	require.NoError(t, g.execute(ctx, []BuildNode{host}, nil))
	require.NoError(t, g.trackEmbeddedConsent(host.Directory))

	var replacements int
	refused := errors.New("native host replacement failed")
	hooks.HostRebuildAndWait = func(context.Context, HostBuildRequest) (map[string]bool, error) {
		replacements++
		assertFeedbackHeld(t, s, true, "before native replacement")
		asset, err := os.ReadFile(filepath.Join(host.Directory, "dist", consentAsset))
		require.NoError(t, err)
		expected, err := os.ReadFile(consentSource)
		require.NoError(t, err)
		require.Equal(t, string(expected), string(asset), "replacement consumes the published frontend")
		if replacements == 1 {
			return nil, refused
		}
		return nil, nil
	}

	writeGraphFixture(t, shellSource, "ordinary shell edit")
	require.NoError(t, g.rebuildChange(ctx, []string{shellSource}, hooks))
	shell, err := os.ReadFile(filepath.Join(host.Directory, "dist", "index.html"))
	require.NoError(t, err)
	require.Equal(t, "ordinary shell edit", string(shell))
	require.Zero(t, replacements, "ordinary HMR retains the running host")

	writeGraphFixture(t, consentSource, "edited consent")
	require.ErrorIs(t, g.rebuildChange(ctx, []string{consentSource}, hooks), refused)
	require.Equal(t, 1, replacements)
	assertFeedbackHeld(t, s, true, "failed replacement")

	// The replacement may already have stopped the host. Reverting to the
	// previously committed digest still needs a replacement.
	writeGraphFixture(t, consentSource, "initial consent")
	require.NoError(t, g.rebuildChange(ctx, []string{consentSource}, hooks))
	require.Equal(t, 2, replacements)
	assertFeedbackHeld(t, s, false, "successful replacement")
	require.NoError(t, g.rebuildChange(ctx, []string{shellSource}, hooks))
	require.Equal(t, 2, replacements, "a current embedded consent bundle needs no further replacement")

	t.Run("captured source retries after feedback release fails", func(t *testing.T) {
		testCapturedConsentCommit(t, g, s, hooks, consentSource, &replacements)
	})
}

func testCapturedConsentCommit(
	t *testing.T, g *BuildGraph, s *workspaceSupervisor, hooks WatchHooks, consentSource string, replacements *int,
) {
	t.Helper()
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	s.manager.Root = root
	var intent sourceUpdateIntent
	intent.WorkspaceID = s.workspace.Manifest.WorkspaceID
	intent.Plan.WorkspaceID = intent.WorkspaceID
	intent.Root = s.workspace.Root
	intent.Running = true
	intent.Paths = []string{consentSource}
	require.NoError(t, os.MkdirAll(filepath.Dir(sourceUpdatePath(s.manager, s.workspace)), 0700))
	require.NoError(t, saveSourceUpdate(s.manager, s.workspace, &intent, sourceUpdateBuild))
	writeGraphFixture(t, consentSource, "captured consent")

	rebuild := func() error {
		return g.withBuildLock(ctx, func() error {
			return s.rebuildCapturedGraph(ctx, g, &intent, nil, hooks)
		})
	}
	refused := errors.New("cannot release native frontend feedback")
	syncFile := s.feedback.syncFile
	s.feedback.syncFile = func(file *os.File) error {
		if bytes.Equal(s.feedback.current, s.feedback.released) {
			return refused
		}
		return syncFile(file)
	}
	t.Cleanup(func() { s.feedback.syncFile = syncFile })
	require.ErrorIs(t, rebuild(), refused)
	assertFeedbackHeld(t, s, true, "captured update after failed release")
	retained, err := readSourceUpdate(s.manager, s.workspace)
	require.NoError(t, err)
	require.Equal(t, sourceUpdateBuild, retained.Phase)
	require.Equal(t, 3, *replacements)

	s.feedback.syncFile = syncFile
	require.NoError(t, rebuild())
	require.Equal(t, 4, *replacements, "an uncommitted replacement must be retried")
	assertFeedbackHeld(t, s, false, "captured update after recovery")
	retained, err = readSourceUpdate(s.manager, s.workspace)
	require.NoError(t, err)
	require.Equal(t, sourceUpdateComplete, retained.Phase)
}

func stageNativeFrontendFixture(g *BuildGraph, host, shellSource, consentSource, consentAsset string) {
	produce := g.runProducer
	g.runProducer = func(ctx context.Context, directory string, env []string, program string, args ...string) ([]byte, error) {
		raw, err := produce(ctx, directory, env, program, args...)
		if err != nil || directory != host || len(args) == 0 || args[len(args)-1] != "build" {
			return raw, err
		}
		for _, entry := range env {
			if output, ok := strings.CutPrefix(entry, "OMNIVIEW_BUILD_OUTPUT_DIRECTORY="); ok {
				return raw, writeNativeFrontendFixture(output, shellSource, consentSource, consentAsset)
			}
		}
		return raw, errors.New("host frontend has no owned staging directory")
	}
}

func writeNativeFrontendFixture(output, shellSource, consentSource, consentAsset string) error {
	if err := os.MkdirAll(filepath.Join(output, filepath.Dir(consentAsset)), 0700); err != nil {
		return err
	}
	for dest, source := range map[string]string{"index.html": shellSource, consentAsset: consentSource} {
		data, err := os.ReadFile(source)
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(output, dest), data, 0600); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(output, "consent.html"), []byte(`<script src="/`+consentAsset+`"></script>`), 0600)
}

func TestNativeContentInvalidatesBootstrapReuseButTimestampDoesNot(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: dev workspace, real git worktrees and child processes")
	}
	t.Parallel()
	// Reuse validates bytes and ownership; this test never executes the artifact.
	binary := []byte("native host fixture\n")
	g, node, supervisor, published := newHostReuseFixture(t, binary)
	extensions := []string{".c", ".h", ".m", ".mm", ".s", ".S"}
	nativePath := func(index int, extension, operation string) string {
		return filepath.Join(g.workspace.Root, "host", "internal", "native", fmt.Sprintf("bridge-%d-%s%s", index, operation, extension))
	}
	// Track edit/removal inputs together; additions remain untracked throughout.
	for index, extension := range extensions {
		for _, operation := range []string{"edit", "remove"} {
			writeGraphFixture(t, nativePath(index, extension, operation), "original native input\n")
		}
	}
	fixtureGit(t, node.Directory, "add", "internal/native")
	fixtureGit(t, node.Directory, "commit", "-m", "native input fixtures")
	for index, extension := range extensions {
		for _, operation := range []string{"add", "edit", "remove"} {
			t.Run(extension+"/"+operation, func(t *testing.T) {
				path := nativePath(index, extension, operation)
				ctx := context.Background()
				inputs, err := g.nodeInputs(ctx, node)
				if err != nil {
					t.Fatal(err)
				}
				outputs, err := g.outputDigest(ctx, node)
				if err != nil {
					t.Fatal(err)
				}
				if err = g.setBuildReuse(g.loadBuildReuse(), node.ID, buildReuseRecord{Inputs: inputs, Outputs: outputs}); err != nil {
					t.Fatal(err)
				}
				refused := errors.New("native host producer refused compilation")
				calls := 0
				g.options.HostBuild = func(context.Context, HostBuildRequest) error {
					calls++
					raw, err := os.ReadFile(path)
					if operation == "remove" {
						if !os.IsNotExist(err) {
							t.Fatalf("host producer did not see removal: %v", err)
						}
					} else if err != nil || string(raw) != operation+" native input\n" {
						t.Fatalf("host producer saw stale source: %q, %v", raw, err)
					}
					return refused
				}
				if operation != "add" {
					stamp := time.Unix(1234567890, 0)
					if err = os.Chtimes(path, stamp, stamp); err != nil {
						t.Fatal(err)
					}
				}
				// A fresh bootstrap must select the actual owned executable,
				// including after a timestamp-only change to an existing input.
				if err = g.execute(ctx, []BuildNode{node}, g.loadBuildReuse()); err != nil {
					t.Fatal(err)
				}
				if calls != 0 || supervisor.binary != published {
					t.Fatalf("unchanged host not reused: producer calls=%d, binary=%q, want %q", calls, supervisor.binary, published)
				}
				supervisor.binary = ""
				if operation == "remove" {
					if err = os.Remove(path); err != nil {
						t.Fatal(err)
					}
				} else {
					writeGraphFixture(t, path, operation+" native input\n")
				}
				g.outputs = nil
				if err = g.execute(ctx, []BuildNode{node}, g.loadBuildReuse()); !errors.Is(err, refused) {
					t.Fatalf("native %s did not reach refusing host producer: %v", operation, err)
				}
				if calls != 1 || supervisor.binary != "" {
					t.Fatalf("stale host selected: producer calls=%d, binary=%q", calls, supervisor.binary)
				}
			})
		}
	}
}
