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
// ovAccent is what the system draws behind a chosen row, as 0xRRGGBB, in a dark or a light window.
uint32_t ovAccent(bool dark);
// The observer hears the accessibility options and the system's colors.
void *ovObserveEnvironment(void *window, uintptr_t handle);
void ovStopObservingEnvironment(void *observer);
void ovGlassEnvironmentChanged(uintptr_t handle);

#endif
