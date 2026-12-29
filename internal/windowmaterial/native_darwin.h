#ifndef OMNIVIEW_WINDOW_MATERIAL_H
#define OMNIVIEW_WINDOW_MATERIAL_H

#include <stdbool.h>
#include <stdint.h>

typedef enum { OVSupported, OVAccessibility, OVUnsupported, OVWebViewUnavailable } OVGlassReason;
typedef struct {
    bool shown;
    bool available;
    OVGlassReason reason;
} OVGlassResult;

// All entry points, including the notification callback, run on the native UI thread.
OVGlassResult ovApplyGlass(void *window, bool wanted, bool highContrast);
// ovWindowScheme has the system draw its part of the window as light (1) or dark (2), whatever the system is; 0 leaves it to the system.
void ovWindowScheme(void *window, int scheme);
void *ovObserveAccessibility(void *window, uintptr_t handle);
void ovStopObservingAccessibility(void *observer);
void ovGlassEnvironmentChanged(uintptr_t handle);

#endif
