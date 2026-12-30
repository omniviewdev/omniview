#include <stdint.h>

// All timestamps use AppKit's uptime timebase, in nanoseconds.
typedef struct {
    int64_t window_number;
    uint32_t display_id;
    uint8_t app_active, window_key, window_visible, window_occlusion_visible, window_miniaturized;
} WKPerfPresentationState;

typedef struct {
    uint64_t at_ns, requested_ns, input_ns, input_observed_ns;
    uint64_t dropped_capacity, dropped_timeout, dropped_stalled, dropped_clock, dropped_detach, dropped_inline;
    uint32_t event_type;
    WKPerfPresentationState state, input_state;
} WKPerfPresentationRecord;

const char *wkperfPresentationAttach(void *window, uintptr_t handle);
void wkperfPresentationStopAll(void);
