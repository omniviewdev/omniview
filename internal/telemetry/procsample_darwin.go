//go:build darwin && cgo

package telemetry

/*
#include <libproc.h>
#include <mach/mach_time.h>
#include <sys/proc_info.h>

// ov_proc_usage reads resident bytes and cumulative CPU nanoseconds of pid. It returns 0 on success.
static int ov_proc_usage(int pid, unsigned long long *rss, double *cpuSeconds) {
	struct proc_taskinfo ti;
	int n = proc_pidinfo(pid, PROC_PIDTASKINFO, 0, &ti, sizeof(ti));
	if (n != (int)sizeof(ti)) {
		return -1;
	}
	mach_timebase_info_data_t tb;
	if (mach_timebase_info(&tb) != KERN_SUCCESS || tb.denom == 0) {
		return -1;
	}
	*rss = ti.pti_resident_size;
	double ticks = (double)(ti.pti_total_user + ti.pti_total_system);
	*cpuSeconds = ticks * (double)tb.numer / (double)tb.denom / 1e9;
	return 0;
}
*/
import "C"

import "github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"

// readProcesses reads the host and the plugin processes with libproc. WKWebView's WebContent
// and GPU services run under launchd, and finding the ones of this host needs WKWebView's
// _webProcessIdentifier or the responsible pid, both private API, so they are not sampled.
func readProcesses(host int, plugins map[int]struct{}, out []procSample) []procSample {
	out = appendDarwin(out, host, telemetrykeys.ProcessTypeHost)
	for pid := range plugins {
		if pid != host && len(out) < procSampleMaxProcesses {
			out = appendDarwin(out, pid, telemetrykeys.ProcessTypePlugin)
		}
	}
	return out
}

func appendDarwin(out []procSample, pid int, kind string) []procSample {
	var rss C.ulonglong
	var cpu C.double
	if C.ov_proc_usage(C.int(pid), &rss, &cpu) != 0 {
		return out
	}
	return append(out, procSample{pid: pid, kind: kind, rss: int64(rss), cpu: float64(cpu)})
}
