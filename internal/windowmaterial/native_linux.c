//go:build linux && !android && !server && cgo && !purego && !gtk3

#include <gtk/gtk.h>
#include <webkit/webkit.h>
#include "native_linux.h"

// The style of every web view that has a backing, from the first one on.
static GtkCssProvider *styles;

// The host gives the web view the page's color just before it shows the window
// (FirstPaintReady), and WebKit draws neither until its first frame.
static void webViewMapped(GtkWidget *web, gpointer data) {
    GdkRGBA color;
    webkit_web_view_get_background_color(WEBKIT_WEB_VIEW(web), &color);
    if (color.alpha == 0) return;
    char *backing = gdk_rgba_to_string(&color);
    char *css = g_strdup_printf(".ov-web-view { background-color: %s; }", backing);
#if GTK_CHECK_VERSION(4, 12, 0)
    gtk_css_provider_load_from_string(styles, css);
#else
    gtk_css_provider_load_from_data(styles, css, -1);
#endif
    g_free(css);
    g_free(backing);
}

// Wails GTK4 puts WebKit beside the optional menu bar in the window's box.
static GtkWidget *webViewOf(GtkWindow *window) {
    GtkWidget *box = gtk_window_get_child(window);
    if (!box) return NULL;
    for (GtkWidget *child = gtk_widget_get_first_child(box); child; child = gtk_widget_get_next_sibling(child)) {
        if (WEBKIT_IS_WEB_VIEW(child)) return child;
    }
    return NULL;
}

void ovBackWebView(void *window) {
    GtkWidget *web = webViewOf(GTK_WINDOW(window));
    if (!web || gtk_widget_has_css_class(web, "ov-web-view")) return;
    if (!styles) {
        styles = gtk_css_provider_new();
        gtk_style_context_add_provider_for_display(gtk_widget_get_display(web), GTK_STYLE_PROVIDER(styles), GTK_STYLE_PROVIDER_PRIORITY_APPLICATION);
    }
    gtk_widget_add_css_class(web, "ov-web-view");
    g_signal_connect(web, "map", G_CALLBACK(webViewMapped), NULL);
}
