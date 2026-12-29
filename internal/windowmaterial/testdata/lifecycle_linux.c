#include <assert.h>
#include <gtk/gtk.h>
#include <webkit/webkit.h>
#include "../desktop.h"

static int notifications;
void ovMaterialEnvironmentChanged(uintptr_t handle) { assert(handle == 1); notifications++; }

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

// The web view shows the page's colour before WebKit draws, and the menu bar stays as the desktop's theme draws it.
static void testColors(GtkWidget *window, GtkWidget *web, GtkWidget *menubar) {
    ovApplyMaterial(window, OVOpaque, false, false);
    GtkWidget *plain = gtk_window_new();
    GtkWidget *plainMenubar = newMenubar();
    gtk_window_set_child(GTK_WINDOW(plain), plainMenubar);
    gtk_window_set_default_size(GTK_WINDOW(plain), 200, 100);
    gtk_window_present(GTK_WINDOW(plain));
    Pixel theme = pixelOf(plain, plainMenubar);
    gtk_window_destroy(GTK_WINDOW(plain));

    webkit_web_view_set_background_color(WEBKIT_WEB_VIEW(web), &(GdkRGBA){ 1, 0, 0, 1 });
    gtk_window_present(GTK_WINDOW(window));
    assert(same(pixelOf(window, web), (Pixel){ .b = 0, .g = 0, .r = 255, .a = 255 }));
    assert(same(pixelOf(window, menubar), theme));
    gtk_widget_add_css_class(window, "ov-material-clear");
    assert(same(pixelOf(window, menubar), theme));
    gtk_widget_remove_css_class(window, "ov-material-clear");
    gtk_widget_set_visible(window, FALSE);
}

int main(void) {
    if (!gtk_init_check()) return 77;
    GtkWidget *window = gtk_window_new();
    GtkWidget *box = gtk_box_new(GTK_ORIENTATION_VERTICAL, 0);
    GtkWidget *web = webkit_web_view_new();
    gtk_window_set_child(GTK_WINDOW(window), box);
    GtkWidget *menubar = newMenubar();
    gtk_window_set_default_size(GTK_WINDOW(window), 200, 200);
    gtk_widget_set_vexpand(web, TRUE);
    gtk_box_append(GTK_BOX(box), menubar);
    gtk_box_append(GTK_BOX(box), web);
    GdkRGBA color = {0};
    webkit_web_view_set_background_color(WEBKIT_WEB_VIEW(web), &color);
    GdkDisplay *display = gtk_widget_get_display(window);
    gboolean compositor = gdk_display_is_rgba(display) && gdk_display_is_composited(display);
    gboolean decorated = gtk_window_get_decorated(GTK_WINDOW(window));
    void *observer = ovObserveMaterial(window, 1);

    OVMaterialResult solid = ovApplyMaterial(window, OVOpaque, false, false);
    assert(solid.effective == OVOpaque && !gtk_widget_has_css_class(window, "ov-material-clear"));
    OVMaterialResult glass = ovApplyMaterial(window, OVGlass, true, false);
    assert(!glass.glassAvailable);
    if (solid.reason == OVAccessibility) {
        assert(glass.effective == OVOpaque && glass.reason == OVAccessibility);
    } else if (compositor) {
        assert(glass.effective == OVTranslucent && gtk_widget_has_css_class(window, "ov-material-clear"));
        color.alpha = 1;
        webkit_web_view_set_background_color(WEBKIT_WEB_VIEW(web), &color);
        OVMaterialResult failed = ovApplyMaterial(window, OVTranslucent, false, false);
        assert(failed.effective == OVInPage && failed.reason == OVWebViewUnavailable);
    } else {
        assert(glass.effective == OVInPage && glass.reason == OVNoCompositor);
    }
    OVMaterialResult forced = ovApplyMaterial(window, OVGlass, true, true);
    assert(forced.effective == OVOpaque && forced.reason == OVAccessibility);
    assert(!gtk_widget_has_css_class(window, "ov-material-clear"));
    assert(gtk_widget_get_parent(web) == box && gtk_window_get_child(GTK_WINDOW(window)) == box);
    assert(gtk_window_get_decorated(GTK_WINDOW(window)) == decorated);
    testColors(window, web, menubar);
    GtkSettings *settings = gtk_settings_get_for_display(display);
    // GtkSettings overrides are process-local. Don't change the desktop's setting.
    if (solid.reason != OVAccessibility) {
        g_object_set(settings, "gtk-theme-name", "HighContrast", NULL);
        assert(notifications == 1);
        assert(ovApplyMaterial(window, OVTranslucent, false, false).reason == OVAccessibility);
    }
    ovStopObservingMaterial(observer);
    int stopped = notifications;
    g_object_set(settings, "gtk-theme-name", "Adwaita", NULL);
    assert(notifications == stopped);
    gtk_window_destroy(GTK_WINDOW(window));
    return 0;
}
