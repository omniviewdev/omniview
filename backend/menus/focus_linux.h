#ifndef OMNIVIEW_MENU_FOCUS_H
#define OMNIVIEW_MENU_FOCUS_H

// Has the web view of window, a GtkWindow, take the focus back whenever a menu of its menu bar closes. A second call
// for a window does nothing.
void omniviewReturnMenuFocus(void *window);

#endif
