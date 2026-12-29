//go:build darwin && !server && cgo

#import <AppKit/AppKit.h>
#import <Foundation/Foundation.h>
#import <WebKit/WebKit.h>
#include "native_darwin.h"

// Stop counting after the second match: ambiguous windows must never be mutated.
static void findWebView(NSView *view, WKWebView **found, unsigned int *count) {
    if (view == nil || *count > 1) {
        return;
    }
    if ([view isKindOfClass:[WKWebView class]]) {
        *found = (WKWebView *)view;
        ++*count;
    }
    for (NSView *child in view.subviews) {
        findWebView(child, found, count);
        if (*count > 1) {
            return;
        }
    }
}

// The Go caller synchronously dispatches both handle lookup and this complete
// operation to the main thread. No native objects escape the autorelease pool.
void omniviewSetInspectable(void *handle, bool enabled) {
    @autoreleasepool {
        if (![NSThread isMainThread] || handle == NULL) {
            return;
        }
        if (@available(macOS 13.3, *)) {
            @try {
                NSWindow *window = (NSWindow *)handle;
                if (![window isKindOfClass:[NSWindow class]]) {
                    return;
                }
                WKWebView *webView = nil;
                unsigned int count = 0;
                findWebView(window.contentView, &webView, &count);
                if (count == 1) {
                    webView.inspectable = enabled;
                }
            } @catch (NSException *exception) {
                NSLog(@"Native inspection policy failed: %@", exception.reason);
            }
        }
    }
}
