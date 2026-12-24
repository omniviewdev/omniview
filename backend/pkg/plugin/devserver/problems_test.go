package devserver

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	logging "github.com/omniviewdev/plugin-sdk/log"
)

const viteSource = "/work/plugin"

// feed gives the lines to a parser and answers whether the last one changed its problems.
func feed(v *viteProblems, lines ...string) bool {
	changed := false
	for _, line := range lines {
		changed = v.consume(line)
	}
	return changed
}

func TestViteTransformFailureIsAProblemAtItsFile(t *testing.T) {
	v := newViteProblems(viteSource)
	changed := feed(v,
		"10:44:02 PM [vite] Internal server error: Transform failed with 1 error:",
		`/work/plugin/ui/src/index.tsx:5:14: ERROR: Expected ";" but found "foo"`,
		"  Plugin: vite:esbuild",
		"  File: /work/plugin/ui/src/index.tsx:5:14",
	)
	// The location line completes the frame; the File line after it adds nothing.
	assert.False(t, changed)
	require.Len(t, v.problems, 1)
	assert.Equal(t, Problem{
		Source: logSourceVite, Severity: SeverityError, File: "/work/plugin/ui/src/index.tsx",
		Location: "ui/src/index.tsx:5:14", Line: 5, Column: 14, Message: `Expected ";" but found "foo"`,
	}, v.problems[0])
}

func TestViteBabelFailureOnTheErrorLineIsAProblem(t *testing.T) {
	v := newViteProblems(viteSource)
	require.True(t, feed(v, "11:02:01 AM [vite] (client) Pre-transform error: /work/plugin/ui/src/App.tsx: Unexpected token (12:8)"))
	require.Len(t, v.problems, 1)
	assert.Equal(t, "ui/src/App.tsx:12:8", v.problems[0].Location)
	assert.Equal(t, "Unexpected token", v.problems[0].Message)
}

func TestViteFileLineLocatesAFrame(t *testing.T) {
	v := newViteProblems(viteSource)
	require.True(t, feed(v,
		`[vite] Internal server error: Failed to resolve import "./missing" from "src/App.tsx". Does the file exist?`,
		"  Plugin: vite:import-analysis",
		"  File: /work/plugin/ui/src/App.tsx:3:21",
	))
	require.Len(t, v.problems, 1)
	assert.Equal(t, `Failed to resolve import "./missing" from "src/App.tsx". Does the file exist?`, v.problems[0].Message)
	assert.Equal(t, 3, v.problems[0].Line)
}

func TestViteSaysAFailureTwiceAndOneProblemIsKept(t *testing.T) {
	v := newViteProblems(viteSource)
	line := "[vite] Pre-transform error: /work/plugin/ui/src/App.tsx: Unexpected token (12:8)"
	require.True(t, feed(v, line))
	assert.False(t, feed(v, "[vite] Internal server error: /work/plugin/ui/src/App.tsx: Unexpected token (12:8)"))
	assert.Len(t, v.problems, 1)
}

func TestAHotUpdateOfTheFileClearsItsProblemOnly(t *testing.T) {
	v := newViteProblems(viteSource)
	feed(v,
		"[vite] Internal server error: /work/plugin/ui/src/App.tsx: Unexpected token (12:8)",
		"[vite] Internal server error: /work/plugin/ui/src/Other.tsx: Unexpected token (3:1)",
	)
	require.Len(t, v.problems, 2)
	assert.True(t, feed(v, "10:45:10 PM [vite] (client) hmr update /src/App.tsx, /src/App.css (x2)"))
	require.Len(t, v.problems, 1)
	assert.Equal(t, "/work/plugin/ui/src/Other.tsx", v.problems[0].File)
	assert.False(t, feed(v, "[vite] page reload src/unrelated.ts"))
	assert.True(t, feed(v, "[vite] page reload src/Other.tsx"))
	assert.Empty(t, v.problems)
}

func TestAFrameThatNamesNoFileIsNotKept(t *testing.T) {
	v := newViteProblems(viteSource)
	assert.False(t, feed(v,
		"[vite] Internal server error: something broke",
		"    at somewhere (/node_modules/x.js:1:1)",
		"[vite] server restarted.",
	))
	assert.Empty(t, v.problems)
}

func TestSortProblemsPutsErrorsAndLocatedProblemsFirst(t *testing.T) {
	problems := []Problem{
		{Severity: SeverityWarning, File: "/a.go", Line: 1},
		{Severity: SeverityError, File: "", Message: "no file"},
		{Severity: SeverityError, File: "/b.go", Line: 2},
		{Severity: SeverityError, File: "/b.go", Line: 1},
	}
	sortProblems(problems)
	assert.Equal(t, []Problem{
		{Severity: SeverityError, File: "/b.go", Line: 1},
		{Severity: SeverityError, File: "/b.go", Line: 2},
		{Severity: SeverityError, File: "", Message: "no file"},
		{Severity: SeverityWarning, File: "/a.go", Line: 1},
	}, problems)
}

func TestLogRingAfterReadsFromACursor(t *testing.T) {
	ring := NewLogRingBuffer(3)
	for seq := uint64(1); seq <= 5; seq++ {
		ring.Push(LogEntry{Seq: seq})
	}
	// The ring holds 3, 4 and 5: a cursor before them reads from the oldest.
	entries, more := ring.After(0, 2)
	assert.Equal(t, []uint64{3, 4}, seqs(entries))
	assert.True(t, more)
	entries, more = ring.After(3, 10)
	assert.Equal(t, []uint64{4, 5}, seqs(entries))
	assert.False(t, more)
	entries, more = ring.After(5, 10)
	assert.Empty(t, entries)
	assert.False(t, more)
	entries, _ = ring.After(^uint64(0), 10)
	assert.Empty(t, entries)
}

func seqs(entries []LogEntry) []uint64 {
	out := make([]uint64, 0, len(entries))
	for _, entry := range entries {
		out = append(out, entry.Seq)
	}
	return out
}

func TestInstanceNumbersItsLinesAndTellsViteProblems(t *testing.T) {
	var told [][]Problem
	inst := NewDevServerInstance(t.Context(), logging.NewNop(), "plugin", viteSource, 0, BuildOpts{}, nil, nil,
		func(string, DevServerState) {}, func(string, []LogEntry) {},
		func(_ string, problems []Problem) { told = append(told, problems) })
	inst.appendLog(newLogEntry(logSourceVite, logLevelInfo, "ready"))
	inst.appendLog(newLogEntry(logSourceVite, logLevelError, "[vite] Internal server error: /work/plugin/ui/src/App.tsx: Unexpected token (12:8)"))
	inst.appendLog(newLogEntry(logSourceGoBuild, logLevelInfo, "[vite] hmr update /src/App.tsx"))
	inst.appendLog(newLogEntry(logSourceVite, logLevelInfo, "[vite] hmr update /src/App.tsx"))

	assert.Equal(t, []uint64{1, 2, 3, 4}, seqs(inst.GetLogs(0)))
	// A line of another tool is not Vite's, whatever it says.
	require.Len(t, told, 2)
	assert.Len(t, told[0], 1)
	assert.Empty(t, told[1])
	assert.Empty(t, inst.Problems())
}

func TestABuildThatFailedBeforeItPrintedAnythingSaysWhy(t *testing.T) {
	blank := buildFailureProblems("/src/p", "  \n", errors.New(`exec: "go": executable file not found in $PATH`))
	require.Len(t, blank, 1)
	assert.Equal(t, `exec: "go": executable file not found in $PATH`, blank[0].Message, "a problem with no words is of no use")

	located := buildFailureProblems("/src/p", "# p/pkg\npkg/main.go:3:1: undefined: x\n", errors.New("exit status 1"))
	require.Len(t, located, 1)
	assert.Equal(t, "undefined: x", located[0].Message)
	assert.Equal(t, 3, located[0].Line)
}

// A build the watcher's stop kills ends with the exit error of a killed
// compiler, which is no cancellation: it must not be told as a problem of the
// source.
func TestABuildKilledWithTheWatcherReportsNoProblem(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	var told [][]Problem
	watcher := &goWatcherProcess{ctx: ctx, pluginID: "p", reportProblems: func(_ string, problems []Problem) { told = append(told, problems) }}
	failed := &compileError{err: errors.New("signal: killed"), problems: []Problem{{Source: logSourceGoBuild, Severity: SeverityError}}}

	watcher.reportBuildProblems(failed)
	require.Len(t, told, 1, "a build that failed while the watcher runs is told")
	assert.Equal(t, failed.problems, told[0])

	cancel()
	watcher.reportBuildProblems(failed)
	assert.Len(t, told, 1, "and not when the watcher was stopped")
}
