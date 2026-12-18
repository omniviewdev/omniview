//go:build windows

package telemetry

import (
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

var (
	procGetProcessMemoryInfo = windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")
)

// processMemoryCounters is PROCESS_MEMORY_COUNTERS.
type processMemoryCounters struct {
	cb                         uint32
	pageFaultCount             uint32
	peakWorkingSetSize         uintptr
	workingSetSize             uintptr
	quotaPeakPagedPoolUsage    uintptr
	quotaPagedPoolUsage        uintptr
	quotaPeakNonPagedPoolUsage uintptr
	quotaNonPagedPoolUsage     uintptr
	pagefileUsage              uintptr
	peakPagefileUsage          uintptr
}

// readProcesses reads the host, the plugin processes and the msedgewebview2.exe processes that
// descend from the host, from one toolhelp snapshot.
func readProcesses(host int, plugins map[int]struct{}, out []procSample) []procSample {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return out
	}
	defer func() { _ = windows.CloseHandle(snap) }()
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	type rec struct {
		pid, ppid int
		kind      string
	}
	var recs []rec
	parent := map[int]int{}
	for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		pid := int(entry.ProcessID)
		kind, _ := classifyWebviewImage(windows.UTF16ToString(entry.ExeFile[:]))
		recs = append(recs, rec{pid: pid, ppid: int(entry.ParentProcessID), kind: kind})
		parent[pid] = int(entry.ParentProcessID)
	}
	for _, r := range recs {
		kind := ""
		switch _, isPlugin := plugins[r.pid]; {
		case r.pid == host:
			kind = telemetrykeys.ProcessTypeHost
		case isPlugin:
			kind = telemetrykeys.ProcessTypePlugin
		case r.kind != "" && windowsDescends(parent, r.pid, host):
			kind = r.kind
		}
		if kind == "" || len(out) >= procSampleMaxProcesses {
			continue
		}
		if rss, cpu, ok := windowsUsage(uint32(r.pid)); ok {
			out = append(out, procSample{pid: r.pid, kind: kind, rss: rss, cpu: cpu})
		}
	}
	return out
}

// windowsDescends reports whether host is an ancestor of pid. Windows reuses pids, so a chain
// that loops or breaks ends the walk.
func windowsDescends(parent map[int]int, pid, host int) bool {
	for range 32 {
		next, ok := parent[pid]
		if !ok || next == pid {
			return false
		}
		if next == host {
			return true
		}
		pid = next
	}
	return false
}

func windowsUsage(pid uint32) (rss int64, cpuSeconds float64, ok bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, 0, false
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var counters processMemoryCounters
	counters.cb = uint32(unsafe.Sizeof(counters))
	if r, _, _ := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&counters)), uintptr(counters.cb)); r == 0 {
		return 0, 0, false
	}
	var creation, exit, kernel, user windows.Filetime
	if err = windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return 0, 0, false
	}
	// Filetime counts 100 ns units.
	ticks := func(f windows.Filetime) float64 {
		return float64(uint64(f.HighDateTime)<<32|uint64(f.LowDateTime)) / 1e7
	}
	return int64(counters.workingSetSize), ticks(kernel) + ticks(user), true
}
