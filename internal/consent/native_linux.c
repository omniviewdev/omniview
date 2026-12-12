//go:build !server && !mcp && !android && cgo && !purego

#include <gtk/gtk.h>
#include <stdbool.h>
#include <stdlib.h>

#if GTK_MAJOR_VERSION >= 4
#include <webkit/webkit.h>
#else
#include <webkit2/webkit2.h>
#endif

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

static gboolean onlyConsentDocument(WebKitWebView *view, WebKitPolicyDecision *decision,
                                    WebKitPolicyDecisionType type, gpointer document) {
    if (type == WEBKIT_POLICY_DECISION_TYPE_RESPONSE) {
        // The asset handler serves this document directly; there is no redirect.
        return FALSE;
    }
    if (type == WEBKIT_POLICY_DECISION_TYPE_NAVIGATION_ACTION) {
        WebKitNavigationAction *action = webkit_navigation_policy_decision_get_navigation_action(
            WEBKIT_NAVIGATION_POLICY_DECISION(decision));
        const char *uri = webkit_uri_request_get_uri(webkit_navigation_action_get_request(action));
        if (g_strcmp0(uri, document) == 0) {
            webkit_policy_decision_use(decision);
            return TRUE;
        }
    }
    webkit_policy_decision_ignore(decision);
    return TRUE;
}

static void removeConsentDropTargets(GtkWidget *widget) {
#if GTK_MAJOR_VERSION >= 4
    GListModel *controllers = gtk_widget_observe_controllers(widget);
    for (guint i = g_list_model_get_n_items(controllers); i != 0; --i) {
        GtkEventController *controller = g_list_model_get_item(controllers, i - 1);
        if (GTK_IS_DROP_TARGET(controller) || GTK_IS_DROP_TARGET_ASYNC(controller)) {
            gtk_widget_remove_controller(widget, controller);
        }
        g_object_unref(controller);
    }
    g_object_unref(controllers);
    for (GtkWidget *child = gtk_widget_get_first_child(widget); child != NULL;
         child = gtk_widget_get_next_sibling(child)) {
        removeConsentDropTargets(child);
    }
#else
    gtk_drag_dest_unset(widget);
#endif
}

static void freeConsentDocument(gpointer document, GClosure *closure) {
    free(document);
}

bool omniviewLockConsentGTK(void *window, char *document) {
    if (!GTK_IS_WINDOW(window)) return false;
    WebKitWebView *view = findWebView(GTK_WIDGET(window));
    if (view == NULL) return false;
    WebKitSettings *settings = webkit_web_view_get_settings(view);
    webkit_settings_set_enable_developer_extras(settings, FALSE);
    webkit_settings_set_javascript_can_open_windows_automatically(settings, FALSE);
    removeConsentDropTargets(GTK_WIDGET(view));
    g_signal_connect_data(view, "decide-policy", G_CALLBACK(onlyConsentDocument),
                          document, freeConsentDocument, 0);
    return true;
}
