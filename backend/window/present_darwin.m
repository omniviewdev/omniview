//go:build darwin && cgo && !ios && !server && !purego

#import <AppKit/AppKit.h>
#import <WebKit/WebKit.h>

// A window is shown after this long even if its page has said nothing.
static const int64_t holdLimitMilliseconds = 250;

// Three of the page's own animation frames. WebKit runs them only for a window
// that is on screen and sends this process each frame's layers as the frame
// finishes. The first frame is the one that matters: the answer comes after the
// third, so that it cannot overtake the layers of the first.
static NSString *const threeFrames =
    @"for (let frame = 0; frame < 3; frame++) { await new Promise(done => requestAnimationFrame(done)); }";

// ovWebViewIn is the web view in a window's content, for swipe_darwin.m too.
WKWebView *ovWebViewIn(NSView *view) {
    if ([view isKindOfClass:WKWebView.class]) return (WKWebView *)view;
    for (NSView *child in view.subviews) {
        WKWebView *found = ovWebViewIn(child);
        if (found) return found;
    }
    return nil;
}

// ovHoldUntilPainted runs on the native thread, before the window is ordered in.
void ovHoldUntilPainted(void *pointer) {
    if (@available(macOS 11.0, *)) {
        NSWindow *window = (__bridge NSWindow *)pointer;
        WKWebView *web = ovWebViewIn(window.contentView);
        if (window.visible || !web) return;
        CGFloat alpha = window.alphaValue;
        window.alphaValue = 0;
        __block BOOL restored = NO;
        void (^restore)(void) = ^{
            if (restored) return;
            restored = YES;
            window.alphaValue = alpha;
        };
        [web callAsyncJavaScript:threeFrames arguments:nil inFrame:nil inContentWorld:WKContentWorld.defaultClientWorld
               completionHandler:^(id result, NSError *error) { restore(); }];
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, holdLimitMilliseconds * NSEC_PER_MSEC), dispatch_get_main_queue(), restore);
    }
}

// ovEndPathPanel runs on the native thread.
void ovEndPathPanel(void *pointer) {
    NSWindow *window = (__bridge NSWindow *)pointer;
    NSWindow *sheet = window.attachedSheet;
    // NSOpenPanel is one too. A sheet of another kind asks something else, and is left.
    if (![sheet isKindOfClass:NSSavePanel.class]) return;
    [(NSSavePanel *)sheet cancel:nil];
    if (window.attachedSheet == sheet) [window endSheet:sheet returnCode:NSModalResponseCancel];
}

// ovPresent runs on the native thread.
bool ovPresent(void *pointer) {
    NSWindow *window = (__bridge NSWindow *)pointer;
    return NSApp.hidden || window.visible || window.miniaturized;
}
