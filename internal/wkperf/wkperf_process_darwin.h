#include <stdint.h>

// Kept separate from window identity; both roles can share their process
// with other consumers. No counters are valid unless state is process_sampled.
enum wkperf_process_state {
    process_window_not_ready,
    process_view_missing,
    process_view_ambiguous,
    process_selector_unavailable,
    process_absent,
    process_metrics_unavailable,
    process_identity_race,
    process_sampled,
};

enum wkperf_process_source {
    process_source_none,
    process_source_webview_web,
    process_source_webview_gpu,
    process_source_pool_gpu,
};

struct wkperf_process_sample {
    uint64_t start_mach_ticks;
    uint64_t rss_bytes;
    uint64_t user_cpu_ns;
    uint64_t system_cpu_ns;
    int pid;
    int error_number;
    enum wkperf_process_state state;
    enum wkperf_process_source source;
};

struct wkperf_process_snapshot {
    struct wkperf_process_sample webcontent;
    struct wkperf_process_sample gpu;
};

struct wkperf_process_snapshot wkperfReadProcesses(void *window);

// The counters of one process that the host already knows by its PID (the host itself, a plugin): the same kernel query as the WebKit workers', so the same fields and the same identity check.
struct wkperf_process_sample wkperfReadPID(int pid);
