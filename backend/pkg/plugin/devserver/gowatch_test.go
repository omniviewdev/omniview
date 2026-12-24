package devserver

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

func TestParseGoProblems(t *testing.T) {
	tests := []struct {
		name     string
		output   string
		basePath string
		expected []Problem
	}{
		{
			name:     "single error",
			output:   "./pkg/main.go:42:10: undefined: Foo",
			basePath: "/home/user/plugins/test",
			expected: []Problem{
				{File: "/home/user/plugins/test/pkg/main.go", Location: "pkg/main.go:42:10", Line: 42, Column: 10, Message: "undefined: Foo"},
			},
		},
		{
			name: "multiple errors",
			output: `./pkg/main.go:10:2: syntax error: unexpected }
./pkg/handler.go:25:5: cannot use x (variable of type int) as string value`,
			basePath: "/home/user/plugins/test",
			expected: []Problem{
				{File: "/home/user/plugins/test/pkg/main.go", Location: "pkg/main.go:10:2", Line: 10, Column: 2, Message: "syntax error: unexpected }"},
				{File: "/home/user/plugins/test/pkg/handler.go", Location: "pkg/handler.go:25:5", Line: 25, Column: 5, Message: "cannot use x (variable of type int) as string value"},
			},
		},
		{
			name:     "no errors (empty output)",
			output:   "",
			basePath: "/home/user",
			expected: nil,
		},
		{
			name:     "non-error output mixed in",
			output:   "# github.com/example/pkg\n./pkg/main.go:5:1: expected declaration, found 'IDENT'\n",
			basePath: "/home/user/plugins/test",
			expected: []Problem{
				{File: "/home/user/plugins/test/pkg/main.go", Location: "pkg/main.go:5:1", Line: 5, Column: 1, Message: "expected declaration, found 'IDENT'"},
			},
		},
		{
			name:     "a path without ./ is the source's too",
			output:   "pkg/plugin/handler.go:7:3: missing return",
			basePath: "/home/user/plugins/test",
			expected: []Problem{
				{File: "/home/user/plugins/test/pkg/plugin/handler.go", Location: "pkg/plugin/handler.go:7:3", Line: 7, Column: 3, Message: "missing return"},
			},
		},
		{
			name:     "a file outside the source keeps its absolute path",
			output:   "/absolute/path/main.go:1:1: error here",
			basePath: "/home/user",
			expected: []Problem{
				{File: "/absolute/path/main.go", Location: "/absolute/path/main.go:1:1", Line: 1, Column: 1, Message: "error here"},
			},
		},
		{
			name:     "only non-matching lines",
			output:   "# some/package\nno match here\nalso not a match",
			basePath: "/home",
			expected: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parseGoProblems(tt.output, tt.basePath)
			if tt.expected == nil {
				assert.Nil(t, result)
				return
			}
			require.Len(t, result, len(tt.expected))
			for i, exp := range tt.expected {
				exp.Source, exp.Severity = logSourceGoBuild, SeverityError
				assert.Equal(t, exp, result[i], "problem %d", i)
			}
		})
	}
}

func TestParseGoProblems_GoTestOutput(t *testing.T) {
	// Test failure output from `go test` looks different — no file:line:col pattern.
	output := `--- FAIL: TestSomething (0.01s)
    something_test.go:15: expected 5, got 3
FAIL	github.com/example/pkg	0.015s`

	// The regex requires file.go:line:col: msg — test output doesn't match.
	assert.Nil(t, parseGoProblems(output, "/dev/null"))
}

func TestUnlocatedProblemSaysTheFirstLineOfTheFailure(t *testing.T) {
	output := "# github.com/example/plugin\ngo: github.com/example/missing@v1.0.0: reading https://proxy/...: 404 Not Found\nmore detail\n"
	problem := unlocatedProblem(logSourceGoBuild, output)
	assert.Equal(t, Problem{Source: logSourceGoBuild, Severity: SeverityError, Message: "go: github.com/example/missing@v1.0.0: reading https://proxy/...: 404 Not Found"}, problem)
}

func TestNewGoWatcherProcess(t *testing.T) {
	ctx := context.Background()
	logger := logging.NewNop()
	reloader := &mockPluginReloader{}
	appendLog := func(LogEntry) {}
	setStatus := func(DevProcessStatus) {}
	setBuild := func(time.Duration, string) {}
	emitErrors := func(string, []Problem) {}

	gw := newGoWatcherProcess(ctx, logger, "gw-test", "/dev/path", BuildOpts{
		GoPath: "/usr/local/go/bin/go",
	}, reloader, appstate.NewTestService(t).Plugins(), appendLog, setStatus, setBuild, emitErrors)

	assert.Equal(t, "gw-test", gw.pluginID)
	assert.Equal(t, "/dev/path", gw.devPath)
	assert.Equal(t, "/usr/local/go/bin/go", gw.buildOpts.GoPath)
	assert.NotNil(t, gw.done)
	assert.NotNil(t, gw.cancel)
}

func TestGoWatcherProcess_Stop_NilWatcher(_ *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	doneCh := make(chan struct{})
	close(doneCh) // pre-close so Stop doesn't block

	gw := &goWatcherProcess{
		ctx:    ctx,
		cancel: cancel,
		logger: logging.NewNop(),
		done:   doneCh,
	}

	// Should not panic with nil watcher.
	gw.Stop()
}

func TestGoWatcherProcess_Stop_WithWatcher(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	doneCh := make(chan struct{})
	close(doneCh)

	watcher, err := fsnotify.NewWatcher()
	require.NoError(t, err)

	gw := &goWatcherProcess{
		ctx:     ctx,
		cancel:  cancel,
		logger:  logging.NewNop(),
		watcher: watcher,
		done:    doneCh,
	}

	gw.Stop()
	// Watcher should be closed (double close would error, but that's ok).
}

func TestRunGoBuild_EmptyGoPath(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	gw := newGoWatcherProcess(context.Background(), logging.NewNop(), "missing-go", t.TempDir(), BuildOpts{}, nil, appstate.NewTestService(t).Plugins(), func(LogEntry) {}, func(DevProcessStatus) {}, func(time.Duration, string) {}, func(string, []Problem) {})
	require.ErrorContains(t, gw.runGoBuild(), "resolve go tool")
}

// ============================================================================
// Initial build tests
// ============================================================================

func TestGoWatcherStart_InitialBuild_FailsGracefully(t *testing.T) {
	// When GoPath is empty, initial build fails but Start() should NOT return error.
	// The watcher should still start so the user can fix the issue and rebuild.
	devPath := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(devPath, "pkg"), 0755))

	var statuses []DevProcessStatus
	gw := newGoWatcherProcess(
		context.Background(),
		logging.NewNop(),
		"fail-build",
		devPath,
		BuildOpts{GoPath: ""}, // Empty → build will fail
		&mockPluginReloader{},
		appstate.NewTestService(t).Plugins(),
		func(LogEntry) {},
		func(s DevProcessStatus) { statuses = append(statuses, s) },
		func(time.Duration, string) {},
		func(string, []Problem) {},
	)

	// Start should succeed even though the initial build fails.
	require.NoError(t, startFixtureWatcher(t, gw))
	defer gw.Stop()

	// Verify status progression: Building → Error (from initial build failure)
	require.GreaterOrEqual(t, len(statuses), 2)
	assert.Equal(t, DevProcessStatusBuilding, statuses[0])
	assert.Equal(t, DevProcessStatusError, statuses[1])

}

func TestGoWatcherStart_InitialBuild_StatusProgression(t *testing.T) {
	// Verify the status transitions through Building when Start() is called.
	devPath := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(devPath, "pkg"), 0755))

	var statuses []DevProcessStatus
	gw := newGoWatcherProcess(
		context.Background(),
		logging.NewNop(),
		"status-test",
		devPath,
		BuildOpts{GoPath: "nonexistent-go-binary"},
		&mockPluginReloader{},
		appstate.NewTestService(t).Plugins(),
		func(LogEntry) {},
		func(s DevProcessStatus) { statuses = append(statuses, s) },
		func(time.Duration, string) {},
		func(string, []Problem) {},
	)

	require.NoError(t, startFixtureWatcher(t, gw))
	defer gw.Stop()

	// Should have at least Building status (first status set by initial build).
	require.GreaterOrEqual(t, len(statuses), 1)
	assert.Equal(t, DevProcessStatusBuilding, statuses[0])
}

// ============================================================================
// parseGoWorkUseDirectives tests
// ============================================================================

func TestGoBuildEnvDropsGOROOT(t *testing.T) {
	got := goBuildEnv([]string{"PATH=/bin", "GOROOT=/old/go", "GOWORK=/foreign/go.work", "GOPATH=/gopath"})
	assert.Equal(t, []string{"PATH=/bin", "GOPATH=/gopath", "GOWORK=off"}, got)
}
