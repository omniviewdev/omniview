//go:build linux && !server && !android && cgo && !purego && !gtk3

#include <gtk/gtk.h>

#include "focus_linux.h"

// Set on a window from the time a menu of its bar is shown until the focus has left the bar.
static const char *menuWasOpen = "omniview-menu-was-open";

static void look(GtkWindow *window);

static gboolean later(gpointer window) {
    look(GTK_WINDOW(window));
    return G_SOURCE_REMOVE;
}

// Looked at once GTK has finished what it is doing: a menu that closes may be followed by its neighbour.
static void lookSoon(gpointer window) {
    g_idle_add_full(G_PRIORITY_DEFAULT_IDLE, later, g_object_ref(window), g_object_unref);
}

static void focusMoved(GObject *window, GParamSpec *property, gpointer unused) { lookSoon(window); }

// The window of a menu of a menu bar, or NULL for any other widget.
static GtkWidget *windowOfMenu(const GValue *emitter) {
    GtkWidget *widget = GTK_WIDGET(g_value_get_object(emitter));
    if (!GTK_IS_POPOVER(widget) || gtk_widget_get_ancestor(widget, GTK_TYPE_POPOVER_MENU_BAR) == NULL) return NULL;
    return GTK_WIDGET(gtk_widget_get_root(widget));
}

// The menus of every bar are watched by hooks: GTK makes them anew when the menu changes. A menu is marked as it is
// shown, for one may be gone again before GTK is idle, and looked at as it goes, for it may leave the focus where it is.
static gboolean menuShown(GSignalInvocationHint *hint, guint n, const GValue *values, gpointer unused) {
    GtkWidget *window = windowOfMenu(values);
    if (window != NULL) g_object_set_data(G_OBJECT(window), menuWasOpen, window);
    return TRUE;
}

static gboolean menuGone(GSignalInvocationHint *hint, guint n, const GValue *values, gpointer unused) {
    GtkWidget *window = windowOfMenu(values);
    if (window != NULL) lookSoon(window);
    return TRUE;
}

// Whether a menu of the bar is shown.
static gboolean menuOpen(GtkWidget *widget) {
    if (GTK_IS_POPOVER(widget) && gtk_widget_get_mapped(widget)) return TRUE;
    for (GtkWidget *child = gtk_widget_get_first_child(widget); child != NULL;
         child = gtk_widget_get_next_sibling(child)) {
        if (menuOpen(child)) return TRUE;
    }
    return FALSE;
}

static void look(GtkWindow *window) {
    GtkWidget *focus = gtk_window_get_focus(window);
    if (focus == NULL) return;
    GtkWidget *bar = gtk_widget_get_ancestor(focus, GTK_TYPE_POPOVER_MENU_BAR);
    if (bar == NULL) {
        g_object_set_data(G_OBJECT(window), menuWasOpen, NULL);
        return;
    }
    // The keyboard may walk onto the bar with no menu shown, and stays there.
    if (menuOpen(bar) || g_object_get_data(G_OBJECT(window), menuWasOpen) == NULL) return;
    g_object_set_data(G_OBJECT(window), menuWasOpen, NULL);
    // Wails puts the bar before the web view in the window's box.
    GtkWidget *view = gtk_widget_get_next_sibling(bar);
    if (view != NULL) gtk_widget_grab_focus(view);
}

void omniviewReturnMenuFocus(void *window) {
    if (!GTK_IS_WINDOW(window) || g_object_get_data(G_OBJECT(window), "omniview-watched") != NULL) return;
    static gboolean hooked = FALSE;
    if (!hooked) {
        hooked = TRUE;
        g_signal_add_emission_hook(g_signal_lookup("map", GTK_TYPE_WIDGET), 0, menuShown, NULL, NULL);
        g_signal_add_emission_hook(g_signal_lookup("unmap", GTK_TYPE_WIDGET), 0, menuGone, NULL, NULL);
    }
    g_object_set_data(G_OBJECT(window), "omniview-watched", window);
    g_signal_connect(window, "notify::focus-widget", G_CALLBACK(focusMoved), NULL);
}

int omniviewSurfaces(omniviewSurface *out, int max) {
    GListModel *all = gtk_window_get_toplevels();
    int count = 0;
    for (guint i = 0; count < max && i < g_list_model_get_n_items(all); i++) {
        GtkWindow *window = g_list_model_get_item(all, i);
        out[count++] = (omniviewSurface){window, gtk_widget_get_mapped(GTK_WIDGET(window)), gtk_window_is_active(window),
                                         gtk_window_get_modal(window)};
        g_object_unref(window);
    }
    return count;
}
