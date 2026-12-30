//go:build linux

package telemetry

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

const fixturePage = 4096

// statLine builds a /proc/<pid>/stat line with the fields the sampler reads.
func statLine(pid int, comm string, ppid int, utime, stime, rssPages int) string {
	return fmt.Sprintf("%d (%s) S %d %d %d 0 -1 4194560 100 0 0 0 %d %d 0 0 20 0 5 0 99999 100000000 %d 18446744073709551615 1 1 0 0 0 0 0 0 0 0 0 0 17 3 0 0 0 0 0\n",
		pid, comm, ppid, pid, pid, utime, stime, rssPages)
}

func writeProc(t *testing.T, root string, pid int, line string) {
	t.Helper()
	dir := filepath.Join(root, strconv.Itoa(pid))
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stat"), []byte(line), 0o644))
}

func TestParseStat(t *testing.T) {
	rec, ok := parseStat([]byte(statLine(42, "omniview", 7, 150, 50, 2500)))
	require.True(t, ok)
	assert.Equal(t, 7, rec.ppid)
	assert.Equal(t, int64(2500), rec.rss)
	assert.InDelta(t, 2.0, rec.cpu, 1e-9) // 200 ticks at 100 Hz
	assert.Empty(t, rec.kind)

	// comm holds spaces and parentheses; the fields start after the last ")".
	rec, ok = parseStat([]byte(statLine(43, "evil) S 1 (x", 9, 1, 2, 3)))
	require.True(t, ok)
	assert.Equal(t, 9, rec.ppid)
	assert.Equal(t, int64(3), rec.rss)

	rec, ok = parseStat([]byte(statLine(44, "WebKitGPUProces", 9, 0, 0, 1)))
	require.True(t, ok)
	assert.Equal(t, telemetrykeys.ProcessTypeGpu, rec.kind)

	for _, bad := range []string{"", "12 omniview S 1", "12 (x) S 1 2", "12 (x) S one 2 3 4 5 6 7 8 9 10 11 12 13 1 2 3 4 5 6 7 8 9 10"} {
		_, ok = parseStat([]byte(bad))
		assert.False(t, ok, bad)
	}
}

func TestReadProcFSClassifiesByParentChain(t *testing.T) {
	root := t.TempDir()
	const host = 100
	writeProc(t, root, 1, statLine(1, "systemd", 0, 0, 0, 10))
	writeProc(t, root, host, statLine(host, "omniview", 1, 300, 100, 1000))
	// A plugin process the host started, and a child of it that is not a webview helper.
	writeProc(t, root, 200, statLine(200, "k8s-plugin", host, 10, 10, 500))
	writeProc(t, root, 201, statLine(201, "kubectl", 200, 1, 1, 50))
	// Webview helpers: direct children, and one under a sandbox wrapper.
	writeProc(t, root, 300, statLine(300, "WebKitWebProces", host, 100, 0, 4000))
	writeProc(t, root, 301, statLine(301, "WebKitNetworkPr", host, 10, 0, 800))
	writeProc(t, root, 302, statLine(302, "bwrap", host, 0, 0, 10))
	writeProc(t, root, 303, statLine(303, "WebKitGPUProces", 302, 20, 5, 2000))
	// Helpers of another application, and a process that only shares a pid parent of 1.
	writeProc(t, root, 400, statLine(400, "epiphany", 1, 0, 0, 10))
	writeProc(t, root, 401, statLine(401, "WebKitWebProces", 400, 0, 0, 9000))
	writeProc(t, root, 402, statLine(402, "WebKitWebProces", 1, 0, 0, 9000))
	// Not a process directory, and an unreadable one.
	require.NoError(t, os.MkdirAll(filepath.Join(root, "sys"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "999"), 0o755))

	got := readProcFS(root, fixturePage, host, map[int]struct{}{200: {}, 555: {}}, nil)
	byPID := map[int]procSample{}
	for _, s := range got {
		byPID[s.pid] = s
	}
	assert.Len(t, byPID, 5, "%v", got)
	assert.Equal(t, procSample{pid: host, kind: telemetrykeys.ProcessTypeHost, rss: 1000 * fixturePage, cpu: 4}, byPID[host])
	assert.Equal(t, telemetrykeys.ProcessTypePlugin, byPID[200].kind)
	assert.Equal(t, int64(500*fixturePage), byPID[200].rss)
	assert.Equal(t, telemetrykeys.ProcessTypeWebview, byPID[300].kind)
	assert.Equal(t, telemetrykeys.ProcessTypeWebview, byPID[301].kind)
	assert.Equal(t, telemetrykeys.ProcessTypeGpu, byPID[303].kind, "found through the wrapper")
	assert.InDelta(t, 0.25, byPID[303].cpu, 1e-9)
	assert.NotContains(t, byPID, 401, "another application's helper")
	assert.NotContains(t, byPID, 402)
	assert.NotContains(t, byPID, 201)
}

func TestReadProcFSParentLoopEnds(t *testing.T) {
	root := t.TempDir()
	writeProc(t, root, 10, statLine(10, "WebKitWebProces", 11, 0, 0, 1))
	writeProc(t, root, 11, statLine(11, "x", 10, 0, 0, 1))
	assert.Empty(t, readProcFS(root, fixturePage, 100, nil, nil))
	assert.Empty(t, readProcFS(filepath.Join(root, "missing"), fixturePage, 100, nil, nil))
}

func TestReadProcessesReadsTheHost(t *testing.T) {
	got := readProcesses(os.Getpid(), nil, nil)
	require.NotEmpty(t, got)
	assert.Equal(t, telemetrykeys.ProcessTypeHost, got[0].kind)
	assert.Positive(t, got[0].rss)
}

func BenchmarkReadProcesses(b *testing.B) {
	plugins := map[int]struct{}{}
	var out []procSample
	b.ReportAllocs()
	for b.Loop() {
		out = readProcesses(os.Getpid(), plugins, out[:0])
	}
}
