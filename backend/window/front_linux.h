#ifndef OMNIVIEW_FRONT_WINDOW_H
#define OMNIVIEW_FRONT_WINDOW_H

// What GTK says of a window of the process.
typedef struct {
    void *window;
    int shown, active, modal;
} omniviewSurface;

// Fills out with at most max windows of the process, a dialog's too, and answers how many.
int omniviewSurfaces(omniviewSurface *out, int max);

#endif
