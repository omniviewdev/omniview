//go:build !server && !android && cgo && !purego

#include <gtk/gtk.h>
#include <stdint.h>

#if GTK_MAJOR_VERSION >= 4
#include <webkit/webkit.h>
#else
#include <webkit2/webkit2.h>
#endif

#include "_cgo_export.h"

static WebKitWebView *findWebView(GtkWidget *widget) {
    if (WEBKIT_IS_WEB_VIEW(widget)) {
        return WEBKIT_WEB_VIEW(widget);
    }
#if GTK_MAJOR_VERSION >= 4
    for (GtkWidget *child = gtk_widget_get_first_child(widget); child != NULL;
         child = gtk_widget_get_next_sibling(child)) {
        WebKitWebView *view = findWebView(child);
        if (view != NULL) return view;
    }
#else
    if (GTK_IS_CONTAINER(widget)) {
        GList *children = gtk_container_get_children(GTK_CONTAINER(widget));
        WebKitWebView *view = NULL;
        for (GList *child = children; child != NULL && view == NULL; child = child->next) {
            view = findWebView(GTK_WIDGET(child->data));
        }
        g_list_free(children);
        return view;
    }
#endif
    return NULL;
}

void *omniviewWebView(void *window) {
    if (!GTK_IS_WINDOW(window)) return NULL;
    return findWebView(GTK_WIDGET(window));
}

static void processEnded(WebKitWebView *view, WebKitWebProcessTerminationReason reason, gpointer handle) {
    omniviewWebProcessEnded((uintptr_t)handle, (int)reason);
}

static void forget(gpointer handle, GClosure *closure) {
    omniviewForgotten((uintptr_t)handle);
}

void omniviewWatchWebProcess(void *view, uintptr_t handle) {
    g_signal_connect_data(view, "web-process-terminated", G_CALLBACK(processEnded), (gpointer)handle, forget, 0);
}

static void viewShown(GtkWidget *view, gpointer handle) {
    omniviewViewShown((uintptr_t)handle);
}

void omniviewWatchShown(void *view, uintptr_t handle) {
    g_signal_connect_data(view, "map", G_CALLBACK(viewShown), (gpointer)handle, forget, G_CONNECT_AFTER);
}

int omniviewOnScreen(void *view) {
    return gtk_widget_get_mapped(GTK_WIDGET(view));
}

void omniviewReloadWebView(void *view) {
    webkit_web_view_reload(WEBKIT_WEB_VIEW(view));
}

void omniviewReloadWebViewBypassingCache(void *view) {
    webkit_web_view_reload_bypass_cache(WEBKIT_WEB_VIEW(view));
}
