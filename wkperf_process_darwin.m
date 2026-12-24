//go:build darwin && cgo && wkperf && !production && !server

#import <AppKit/AppKit.h>
#import <WebKit/WebKit.h>
#include <errno.h>
#include <libproc.h>
#include <sys/sysctl.h>
#include <time.h>
#include <sys/resource.h>
#include "wkperf_process_darwin.h"

// Private WebKit selectors. Check availability on the running WebKit before
// invoking either selector; do not search for workers by process name.
@interface WKWebView (OmniviewWKPerfProcesses)
- (pid_t)_webProcessIdentifier;
- (pid_t)_gpuProcessIdentifier;
@end

@interface WKProcessPool (OmniviewWKPerfProcesses)
- (pid_t)_gpuProcessIdentifier;
@end

static void findWebView(NSView *view, WKWebView **match, unsigned int *count) {
    if ([view isKindOfClass:[WKWebView class]]) {
        *match = (WKWebView *)view;
        ++*count;
        return;
    }
    for (NSView *child in view.subviews) {
        findWebView(child, match, count);
        if (*count > 1)
            return;
    }
}

static uint64_t processTimebaseFrequency(void) {
    // Kernel usage counters use the hardware timebase, even under Rosetta.
    // mach_timebase_info() describes the calling process's timebase instead.
    static uint64_t frequency;
    if (!frequency) {
        uint64_t value = 0;
        size_t size = sizeof(value);
        if (sysctlbyname("hw.tbfrequency", &value, &size, NULL, 0) == 0)
            frequency = value;
    }
    return frequency;
}

static uint64_t ticksToNanos(uint64_t ticks, uint64_t frequency) {
    return (uint64_t)((__uint128_t)ticks * UINT64_C(1000000000) / frequency);
}

static struct wkperf_process_sample readProcess(pid_t pid, enum wkperf_process_source source, uint64_t beforeSelection) {
    struct wkperf_process_sample sample = {.source = source};
    if (pid <= 0) {
        sample.state = process_absent;
        return sample;
    }
    sample.pid = pid;
    uint64_t frequency = processTimebaseFrequency();
    if (!frequency) {
        sample.state = process_metrics_unavailable;
        return sample;
    }

    // One kernel query supplies both identity and counters from the same
    // process. Suppress metrics if PID reuse could have raced the SPI lookup.
    struct rusage_info_v0 usage = {0};
    if (proc_pid_rusage(pid, RUSAGE_INFO_V0, (rusage_info_t *)&usage) != 0) {
        sample.error_number = errno;
        sample.state = process_metrics_unavailable;
    } else if (!usage.ri_proc_start_abstime || ticksToNanos(usage.ri_proc_start_abstime, frequency) > beforeSelection) {
        sample.state = process_identity_race;
    } else {
        sample.state = process_sampled;
        sample.start_mach_ticks = usage.ri_proc_start_abstime;
        sample.rss_bytes = usage.ri_resident_size;
        sample.user_cpu_ns = ticksToNanos(usage.ri_user_time, frequency);
        sample.system_cpu_ns = ticksToNanos(usage.ri_system_time, frequency);
    }
    return sample;
}

struct wkperf_process_snapshot wkperfReadProcesses(void *window) {
    // The caller runs on the AppKit thread. Never keep a raw view or window
    // pointer across samples: both the view and its hosting processes can change.
    struct wkperf_process_snapshot snapshot = {0};
    NSWindow *nativeWindow = (__bridge NSWindow *)window;
    if (!nativeWindow)
        return snapshot;

    WKWebView *webView = nil;
    unsigned int count = 0;
    findWebView(nativeWindow.contentView, &webView, &count);
    if (count != 1) {
        snapshot.webcontent.state = snapshot.gpu.state = count == 0 ? process_view_missing : process_view_ambiguous;
        return snapshot;
    }

    if ([webView respondsToSelector:@selector(_webProcessIdentifier)]) {
        uint64_t beforeSelection = clock_gettime_nsec_np(CLOCK_UPTIME_RAW);
        snapshot.webcontent = readProcess([webView _webProcessIdentifier], process_source_webview_web, beforeSelection);
    } else {
        snapshot.webcontent.state = process_selector_unavailable;
    }

    if ([webView respondsToSelector:@selector(_gpuProcessIdentifier)]) {
        uint64_t beforeSelection = clock_gettime_nsec_np(CLOCK_UPTIME_RAW);
        snapshot.gpu = readProcess([webView _gpuProcessIdentifier], process_source_webview_gpu, beforeSelection);
    } else {
        WKProcessPool *pool = webView.configuration.processPool;
        if ([pool respondsToSelector:@selector(_gpuProcessIdentifier)]) {
            uint64_t beforeSelection = clock_gettime_nsec_np(CLOCK_UPTIME_RAW);
            snapshot.gpu = readProcess([pool _gpuProcessIdentifier], process_source_pool_gpu, beforeSelection);
        } else {
            snapshot.gpu.state = process_selector_unavailable;
        }
    }
    return snapshot;
}

struct wkperf_process_sample wkperfReadPID(int pid) {
    // The PID is read at once, so its process cannot have started after this moment: the identity check passes for a live process.
    return readProcess(pid, process_source_none, clock_gettime_nsec_np(CLOCK_UPTIME_RAW));
}
