package devworkspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

// fakeTools stands in for pnpm and node in a probe with the answers its gates are written to expect of the real ones, and records what it was asked. The gates
// themselves, and the fixtures they work on, are the real ones.
type fakeTools struct {
	installs []string // the react peer range of base-ui at each install
	execs    []string
	checks   map[string]int // the consumers node was asked about, by marker
}

func newFakeTools() *fakeTools {
	return &fakeTools{checks: map[string]int{}}
}

// basePeer is the range of react that base-ui declares as a peer now.
func basePeer(f *probeFixture) string {
	raw, err := os.ReadFile(filepath.Join(f.targets[probeBaseUI], "package.json"))
	if err != nil {
		return err.Error()
	}
	var manifest struct {
		Peers map[string]string `json:"peerDependencies"`
	}
	if err = json.Unmarshal(raw, &manifest); err != nil {
		return err.Error()
	}
	return manifest.Peers[probeReact]
}

// audit is what pnpm's recursive peer audit says of a consumer when base-ui wants React 18 and 19 is installed.
func audit(f *probeFixture) string {
	reports := map[string]probePeerReport{}
	for _, consumer := range f.consumerRoots() {
		relative, _ := filepath.Rel(f.root, consumer)
		reports[filepath.ToSlash(relative)] = probePeerReport{Bad: map[string][]probePeerIssue{probeReact: {{WantedRange: "^18.0.0", FoundVersion: probeReactPin, Parents: []probePeerParent{{Name: probeBaseUI, Version: probeVersion}}}}}}
	}
	raw, _ := json.Marshal(reports)
	return string(raw)
}

func (ft *fakeTools) pnpm(f *probeFixture, args ...string) error {
	wantsReact18 := basePeer(f) == "^18.0.0"
	switch args[0] {
	case "install":
		ft.installs = append(ft.installs, basePeer(f))
		if wantsReact18 {
			return errors.New("peer dependency issues")
		}
		if err := os.MkdirAll(filepath.Join(f.root, "node_modules", ".pnpm"), 0o700); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(f.root, probeLockfile), []byte("lockfileVersion: fake\n"), 0o600)
	case "-r":
		f.lastOutput = "{}"
		if wantsReact18 {
			f.lastOutput = audit(f)
			return errors.New("peer dependency issues")
		}
		return nil
	case "exec":
		ft.execs = append(ft.execs, args[0])
		aggregate, err := os.ReadFile(filepath.Join(f.root, "package.json"))
		if err != nil {
			return err
		}
		if bytes.Contains(aggregate, []byte("missing-workspace")) {
			return errors.New("the graph is stale")
		}
		return nil
	}
	return fmt.Errorf("a pnpm command the probe is not written to run: %v", args)
}

// node refuses a consumer whose linked packages do not carry the marker, as the probe's script does.
func (ft *fakeTools) node(f *probeFixture, _ string, args []string) error {
	marker := args[7]
	ft.checks[marker]++
	for name, path := range f.targets {
		raw, err := os.ReadFile(filepath.Join(path, "dist", "index.cjs"))
		if err != nil {
			return err
		}
		if !strings.Contains(string(raw), "marker:'"+marker+"'") {
			return fmt.Errorf("stale JS in %s", name)
		}
	}
	return nil
}

// The probe's run passes every gate, each of which is written to be failed by the fault it names; with a pnpm and a node that answer as the real ones do, offline,
// it ends well, and what the fakes were asked shows that each gate ran: the three installs of the cold, warm and cold peer cases, the fresh and the stale graph,
// and every consumer before and after the replacement of the distributions.
func TestProbeRunPassesEveryGateAndAsksWhatEachOneNeeds(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: dev workspace, real git worktrees")
	}
	scratch, err := devcontract.CanonicalPath(t.TempDir())
	require.NoError(t, err)
	fake := newFakeTools()
	p := newProtocolProbe(context.Background())
	p.tools.pnpm, p.tools.node = fake.pnpm, fake.node

	require.NoError(t, p.run(scratch))

	require.Equal(t, []string{"^19.0.0", "^18.0.0", "^18.0.0"}, fake.installs, "the cold install, then the same install with a React 18 peer warm, and again cold")
	require.Equal(t, []string{"exec", "exec"}, fake.execs, "the fresh graph, then the stale one")
	require.Equal(t, 10, fake.checks["before"], "the four checkouts and six packages, before the replacement")
	require.Equal(t, 10, fake.checks["after"], "and after it")
}

// A gate that is not failed by its fault is a gate that lets the fault through: with a pnpm that accepts a React 18 peer, the probe ends, and says which one.
func TestProbeRunFailsWhenPNPMAcceptsAReact18Peer(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: dev workspace, real git worktrees")
	}
	scratch, err := devcontract.CanonicalPath(t.TempDir())
	require.NoError(t, err)
	fake := newFakeTools()
	p := newProtocolProbe(context.Background())
	p.tools.pnpm = func(f *probeFixture, args ...string) error {
		if args[0] == "install" || args[0] == "-r" {
			f.lastOutput = "{}"
			return nil
		}
		return fake.pnpm(f, args...)
	}
	p.tools.node = fake.node

	err = p.run(scratch)

	require.ErrorContains(t, err, "warm peer-only edit must not be accepted")
}

func TestPNPMErrorCodesNameTheCodesOnceEachInOrder(t *testing.T) {
	t.Parallel()
	require.Equal(t, []string{"ERR_PNPM_A", "ERR_PNPM_B"}, pnpmErrorCodes(`{"code":"ERR_PNPM_B","message":"https://private.example.invalid?token=secret"} ERR_PNPM_A ERR_PNPM_B`))
	require.Empty(t, pnpmErrorCodes("https://registry.invalid/?token=secret-token"))
}

func TestReachRegistry(t *testing.T) {
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(name, "")
	}
	answer := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	ctx := context.Background()

	reachable := httptest.NewServer(answer)
	defer reachable.Close()
	require.ErrorContains(t, reachRegistry(ctx, reachable.URL), "HTTP 404")
	success := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer success.Close()
	require.NoError(t, reachRegistry(ctx, success.URL))

	untrusted := httptest.NewTLSServer(answer)
	defer untrusted.Close()
	require.NoError(t, reachRegistry(ctx, untrusted.URL), "a certificate Go does not trust is for pnpm to judge")

	closed := httptest.NewServer(answer)
	closedURL := closed.URL
	closed.Close()
	err := reachRegistry(ctx, closedURL)
	require.ErrorContains(t, err, "could not be reached")
	require.ErrorContains(t, err, closed.Listener.Addr().String())

	// The proxy settings are read when the registry is asked, so a proxy that is dead is a registry that cannot be reached, at once.
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	err = reachRegistry(ctx, probeRegistry)
	require.ErrorContains(t, err, "the npm registry (registry.npmjs.org) could not be reached")
}

// The registry is asked before anything is made: a probe that cannot reach it ends at once with the registry's own sentence, having made no directory and run no
// pnpm.
func TestProbeAsksTheRegistryBeforeItMakesAnything(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	p := newProtocolProbe(context.Background())
	p.tools.registry = func(context.Context) error { return errors.New("the registry is down") }
	p.tools.pnpm = func(*probeFixture, ...string) error {
		t.Error("pnpm ran although the registry could not be reached")
		return nil
	}

	_, err := p.execute()

	require.EqualError(t, err, "the registry is down")
	entries, readErr := os.ReadDir(temp)
	require.NoError(t, readErr)
	require.Empty(t, entries, "no directory was made")
}
