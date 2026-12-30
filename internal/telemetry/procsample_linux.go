//go:build linux

package telemetry

import (
	"bytes"
	"os"
	"strconv"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

// userHz is the unit of /proc/<pid>/stat CPU times; it is 100 on every supported Linux.
const userHz = 100

// maxParentDepth bounds a parent chain walk.
const (
	maxParentDepth = 32
	statBufSize    = 1024
)

func readProcesses(host int, plugins map[int]struct{}, out []procSample) []procSample {
	return readProcFS("/proc", os.Getpagesize(), host, plugins, out)
}

// procRecord is the part of /proc/<pid>/stat that a pass keeps.
type procRecord struct {
	pid, ppid int
	kind      string // webview or gpu for a helper by name, else empty
	rss       int64
	cpu       float64
}

// readProcFS reads the host, the plugin processes and the descendants of the host that are webview
// helpers, from the proc file system at root. It reads one file per process.
func readProcFS(root string, pageSize, host int, plugins map[int]struct{}, out []procSample) []procSample {
	dir, err := os.Open(root)
	if err != nil {
		return out
	}
	names, err := dir.Readdirnames(-1)
	_ = dir.Close()
	if err != nil && len(names) == 0 {
		return out
	}
	records := make([]procRecord, 0, len(names)/2+1)
	parent := make(map[int]int, len(names)/2+1)
	buf := make([]byte, 0, statBufSize)
	for _, name := range names {
		pid, convErr := strconv.Atoi(name)
		if convErr != nil || pid <= 0 {
			continue
		}
		rec, ok := readStat(root+"/"+name+"/stat", &buf)
		if !ok {
			continue
		}
		rec.pid = pid
		rec.rss *= int64(pageSize)
		records = append(records, rec)
		parent[pid] = rec.ppid
	}
	for _, rec := range records {
		kind := ""
		switch _, isPlugin := plugins[rec.pid]; {
		case rec.pid == host:
			kind = telemetrykeys.ProcessTypeHost
		case isPlugin:
			kind = telemetrykeys.ProcessTypePlugin
		case rec.kind != "" && descends(parent, rec.pid, host):
			kind = rec.kind
		}
		if kind != "" && len(out) < procSampleMaxProcesses {
			out = append(out, procSample{pid: rec.pid, kind: kind, rss: rec.rss, cpu: rec.cpu})
		}
	}
	return out
}

// descends reports whether host is an ancestor of pid.
func descends(parent map[int]int, pid, host int) bool {
	for range maxParentDepth {
		pid = parent[pid]
		if pid == host {
			return true
		}
		if pid <= 1 {
			return false
		}
	}
	return false
}

// readStat reads and parses one stat file; buf is reused.
func readStat(path string, buf *[]byte) (procRecord, bool) {
	f, err := os.Open(path)
	if err != nil {
		return emptyRecord(), false
	}
	defer func() { _ = f.Close() }()
	b := (*buf)[:cap(*buf)]
	n, err := f.Read(b)
	if err != nil || n == 0 {
		return emptyRecord(), false
	}
	return parseStat(b[:n])
}

// Fields of /proc/<pid>/stat that a pass reads, counted from 1 as proc(5) does.
const (
	statFirst = 3 // state, the first field after comm
	statPPID  = 4
	statUtime = 14
	statStime = 15
	statRSS   = 24
	decimal   = 10
)

// parseStat parses /proc/<pid>/stat: "pid (comm) state ppid ... utime(14) stime(15) ... rss(24)".
// comm may hold spaces and parentheses, so the fields start after the last ")".
func parseStat(b []byte) (procRecord, bool) {
	open, end := bytes.IndexByte(b, '('), bytes.LastIndexByte(b, ')')
	if open < 0 || end < open {
		return emptyRecord(), false
	}
	rec := emptyRecord()
	rec.kind, _ = classifyWebviewImage(string(b[open+1 : end]))
	var utime, stime int64
	rest := b[end+1:]
	for field := statFirst; field <= statRSS; field++ {
		var tok []byte
		tok, rest = nextField(rest)
		if len(tok) == 0 {
			return emptyRecord(), false
		}
		if field != statPPID && field != statUtime && field != statStime && field != statRSS {
			continue
		}
		v, ok := atoi(tok)
		if !ok {
			return emptyRecord(), false
		}
		switch field {
		case statPPID:
			rec.ppid = int(v)
		case statUtime:
			utime = v
		case statStime:
			stime = v
		default:
			rec.rss = v
		}
	}
	rec.cpu = float64(utime+stime) / userHz
	return rec, true
}

func emptyRecord() procRecord { return procRecord{pid: 0, ppid: 0, kind: "", rss: 0, cpu: 0} }

// nextField splits the first space-separated field off b.
func nextField(b []byte) ([]byte, []byte) {
	b = bytes.TrimLeft(b, " ")
	i := bytes.IndexAny(b, " \n")
	if i < 0 {
		return b, nil
	}
	return b[:i], b[i:]
}

func atoi(b []byte) (int64, bool) {
	var v int64
	neg := len(b) > 0 && b[0] == '-'
	if neg {
		b = b[1:]
	}
	if len(b) == 0 {
		return 0, false
	}
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		v = v*decimal + int64(c-'0')
	}
	if neg {
		v = -v
	}
	return v, true
}
