#ifndef OMNIVIEW_MENU_FOCUS_H
#define OMNIVIEW_MENU_FOCUS_H

// Has the web view of window, a GtkWindow, take the focus back whenever a menu of its menu bar closes. A second call
// for a window does nothing.
void omniviewReturnMenuFocus(void *window);

// What GTK says of a window of the process.
typedef struct {
    void *window;
    int shown, active, modal;
} omniviewSurface;

// Fills out with at most max windows of the process, a dialog's too, and answers how many.
int omniviewSurfaces(omniviewSurface *out, int max);

#endif
