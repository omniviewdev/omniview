#import <AppKit/AppKit.h>
#import <WebKit/WebKit.h>
#include <assert.h>
#include "../native_darwin.h"

void ovGlassEnvironmentChanged(uintptr_t handle) { assert(handle == 1); }

int main(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        if (NSScreen.screens.count == 0) return 77;
        NSWindow *window = [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 480, 320)
            styleMask:(NSWindowStyleMaskTitled | NSWindowStyleMaskResizable)
            backing:NSBackingStoreBuffered defer:NO];
        window.opaque = NO; // Wails' WebviewWindow initializer
        window.backgroundColor = NSColor.blackColor;
        NSView *root = window.contentView;
        WKWebView *web = [[WKWebView alloc] initWithFrame:root.bounds];
        web.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
        [root addSubview:web];
        NSView *dragOverlay = [[NSView alloc] initWithFrame:root.bounds];
        [root addSubview:dragOverlay];
        NSButton *closeButton = [window standardWindowButton:NSWindowCloseButton];
        [window makeFirstResponder:web];
        NSResponder *responder = window.firstResponder;
        void *pointer = (__bridge void *)window;
        void *observer = ovObserveEnvironment(pointer, 1);

        OVGlassResult solid = ovApplyGlass(pointer, false, false);
        assert(!solid.shown && window.opaque && root.subviews.count == 2);
        OVGlassResult glass = ovApplyGlass(pointer, true, false);
        if (solid.reason == OVAccessibility) {
            assert(!glass.shown && glass.reason == OVAccessibility);
        } else if (@available(macOS 26.0, *)) {
            if (solid.available) {
                assert(glass.shown && !window.opaque);
                NSView *effect = root.subviews.firstObject;
                assert([effect isKindOfClass:NSClassFromString(@"NSGlassEffectView")]);
                assert(root.subviews.count == 3 && web.superview == root && root.subviews.lastObject == dragOverlay);
                assert(window.firstResponder == responder);
                [window setContentSize:NSMakeSize(600, 380)];
                [root layoutSubtreeIfNeeded];
                assert(NSEqualSizes(web.bounds.size, root.bounds.size) && NSEqualRects(effect.frame, web.frame));
                ovApplyGlass(pointer, false, false);
                assert(root.subviews.count == 2 && window.opaque);
                ovApplyGlass(pointer, true, false);
                assert(root.subviews.count == 3 && root.subviews.firstObject == effect); // reuse, never stack
            } else {
                assert(!glass.shown && glass.reason == OVWebViewUnavailable);
            }
        } else {
            assert(!glass.shown && glass.reason == OVUnsupported && window.opaque);
        }
        OVGlassResult forced = ovApplyGlass(pointer, true, true);
        assert(!forced.shown && forced.reason == OVAccessibility && window.opaque);
        assert(root.subviews.count == 2 && root.subviews.firstObject == web && root.subviews.lastObject == dragOverlay);
        assert(closeButton == [window standardWindowButton:NSWindowCloseButton]);
        // The system has an accent in each appearance; graphite is a gray, but never black.
        assert(ovAccent(true) != 0 && ovAccent(false) != 0);
        ovStopObservingEnvironment(observer);
    }
    return 0;
}
