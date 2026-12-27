//go:build linux && !android && !server && cgo && !gtk3 && !purego

#include <gtk/gtk.h>
#include <webkit/webkit.h>

#include "release_linux.h"

static GtkWidget *findWebView(GtkWidget *widget) {
    if (WEBKIT_IS_WEB_VIEW(widget)) return widget;
    for (GtkWidget *child = gtk_widget_get_first_child(widget); child != NULL; child = gtk_widget_get_next_sibling(child)) {
        GtkWidget *view = findWebView(child);
        if (view != NULL) return view;
    }
    return NULL;
}

// Runs inside gtk_window_destroy, after Wails has stopped the view's loads.
static void endPage(GtkWidget *window, gpointer data) {
    GtkWidget *view = findWebView(window);
    if (view == NULL) return;
    // This reference is never dropped: Wails keeps the pointer and may still call a disposed view, not a freed one.
    g_object_ref(view);
    gtk_window_set_focus(GTK_WINDOW(window), NULL);
    gtk_widget_unparent(view);
    // Closes the page, which ends its process.
    g_object_run_dispose(G_OBJECT(view));
}

void omniviewEndPageWithWindow(void *window) {
    if (window == NULL || g_object_get_data(G_OBJECT(window), "omniview-ends-page") != NULL) return;
    g_object_set_data(G_OBJECT(window), "omniview-ends-page", window);
    // A window never shown is not realized, and destroying it would not unrealize it.
    gtk_widget_realize(GTK_WIDGET(window));
    g_signal_connect_after(window, "unrealize", G_CALLBACK(endPage), NULL);
}
