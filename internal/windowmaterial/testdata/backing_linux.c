#include <assert.h>
#include <gtk/gtk.h>
#include <stdbool.h>
#include <webkit/webkit.h>
#include "../native_linux.h"

typedef struct { guchar b, g, r, a; } Pixel;
static bool same(Pixel a, Pixel b) { return a.r == b.r && a.g == b.g && a.b == b.b && a.a == b.a; }

static gboolean drawn(gpointer data) { *(bool *)data = true; return G_SOURCE_REMOVE; }

// What the shown window draws half way down the right edge of child, where no text stands.
static Pixel pixelOf(GtkWidget *window, GtkWidget *child) {
    bool done = false;
    g_timeout_add(200, drawn, &done);
    while (!done) g_main_context_iteration(NULL, TRUE);
    graphene_point_t at;
    assert(gtk_widget_compute_point(child, window, &GRAPHENE_POINT_INIT(gtk_widget_get_width(child) - 4, gtk_widget_get_height(child) / 2), &at));
    GtkSnapshot *snapshot = gtk_snapshot_new();
    GdkPaintable *paintable = gtk_widget_paintable_new(window);
    gdk_paintable_snapshot(paintable, snapshot, gtk_widget_get_width(window), gtk_widget_get_height(window));
    GskRenderNode *node = gtk_snapshot_free_to_node(snapshot);
    GdkTexture *texture = gsk_renderer_render_texture(gtk_native_get_renderer(GTK_NATIVE(window)), node, &GRAPHENE_RECT_INIT(at.x, at.y, 1, 1));
    Pixel pixel;
    gdk_texture_download(texture, (guchar *)&pixel, sizeof pixel);
    g_object_unref(texture);
    gsk_render_node_unref(node);
    g_object_unref(paintable);
    return pixel;
}

static GtkWidget *newMenubar(void) {
    GMenu *menu = g_menu_new();
    GMenu *items = g_menu_new();
    g_menu_append_submenu(menu, "File", G_MENU_MODEL(items));
    g_object_unref(items);
    GtkWidget *menubar = gtk_popover_menu_bar_new_from_model(G_MENU_MODEL(menu));
    g_object_unref(menu);
    return menubar;
}

// The web view shows the page's color before WebKit draws, and the menu bar stays as the desktop's theme draws it.
int main(void) {
    if (!gtk_init_check()) return 77;
    GtkWidget *plain = gtk_window_new();
    GtkWidget *plainMenubar = newMenubar();
    gtk_window_set_child(GTK_WINDOW(plain), plainMenubar);
    gtk_window_set_default_size(GTK_WINDOW(plain), 200, 100);
    gtk_window_present(GTK_WINDOW(plain));
    Pixel theme = pixelOf(plain, plainMenubar);
    gtk_window_destroy(GTK_WINDOW(plain));

    GtkWidget *window = gtk_window_new();
    GtkWidget *box = gtk_box_new(GTK_ORIENTATION_VERTICAL, 0);
    GtkWidget *web = webkit_web_view_new();
    GtkWidget *menubar = newMenubar();
    gtk_window_set_child(GTK_WINDOW(window), box);
    gtk_window_set_default_size(GTK_WINDOW(window), 200, 200);
    gtk_widget_set_vexpand(web, TRUE);
    gtk_box_append(GTK_BOX(box), menubar);
    gtk_box_append(GTK_BOX(box), web);
    webkit_web_view_set_background_color(WEBKIT_WEB_VIEW(web), &(GdkRGBA){ 0, 0, 0, 0 });
    ovBackWebView(window);
    ovBackWebView(window);
    webkit_web_view_set_background_color(WEBKIT_WEB_VIEW(web), &(GdkRGBA){ 1, 0, 0, 1 });
    gtk_window_present(GTK_WINDOW(window));
    Pixel shown = pixelOf(window, web);
    if (!same(shown, (Pixel){ .b = 0, .g = 0, .r = 255, .a = 255 })) {
        g_printerr("the web view shows %d %d %d %d\n", shown.r, shown.g, shown.b, shown.a);
        return 1;
    }
    assert(same(pixelOf(window, menubar), theme));
    return 0;
}
