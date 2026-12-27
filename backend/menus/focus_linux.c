//go:build linux && !server && !android && cgo && !purego && !gtk3

#include <gtk/gtk.h>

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

static void menuGone(GtkWidget *menu, gpointer unused) {
    GtkRoot *window = gtk_widget_get_root(menu);
    if (window != NULL) lookSoon(window);
}

// The menu of the bar that is open, or NULL.
static GtkWidget *openMenu(GtkWidget *widget) {
    if (GTK_IS_POPOVER(widget) && gtk_widget_get_mapped(widget)) return widget;
    for (GtkWidget *child = gtk_widget_get_first_child(widget); child != NULL;
         child = gtk_widget_get_next_sibling(child)) {
        GtkWidget *open = openMenu(child);
        if (open != NULL) return open;
    }
    return NULL;
}

// Set on a window from the time a menu of its bar is open until the focus has left the bar.
static const char *menuWasOpen = "omniview-menu-was-open";

static void look(GtkWindow *window) {
    GtkWidget *focus = gtk_window_get_focus(window);
    if (focus == NULL) return;
    GtkWidget *bar = gtk_widget_get_ancestor(focus, GTK_TYPE_POPOVER_MENU_BAR);
    if (bar == NULL) {
        g_object_set_data(G_OBJECT(window), menuWasOpen, NULL);
        return;
    }
    GtkWidget *menu = openMenu(bar);
    if (menu != NULL) {
        g_object_set_data(G_OBJECT(window), menuWasOpen, window);
        // A menu may close with the focus where it is, which nothing but the menu tells.
        if (g_object_get_data(G_OBJECT(menu), "omniview-watched") == NULL) {
            g_object_set_data(G_OBJECT(menu), "omniview-watched", menu);
            g_signal_connect(menu, "unmap", G_CALLBACK(menuGone), NULL);
        }
        return;
    }
    // The keyboard may walk onto the bar with no menu open, and stays there.
    if (g_object_get_data(G_OBJECT(window), menuWasOpen) == NULL) return;
    g_object_set_data(G_OBJECT(window), menuWasOpen, NULL);
    // Wails puts the bar before the web view in the window's box.
    GtkWidget *view = gtk_widget_get_next_sibling(bar);
    if (view != NULL) gtk_widget_grab_focus(view);
}

void omniviewReturnMenuFocus(void *window) {
    if (!GTK_IS_WINDOW(window) || g_object_get_data(G_OBJECT(window), "omniview-watched") != NULL) return;
    g_object_set_data(G_OBJECT(window), "omniview-watched", window);
    g_signal_connect(window, "notify::focus-widget", G_CALLBACK(focusMoved), NULL);
}
