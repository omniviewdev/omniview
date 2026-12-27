//go:build linux && !server && !android && cgo && !purego && !gtk3

#include <gtk/gtk.h>

#include "front_linux.h"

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
