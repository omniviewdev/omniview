//go:build darwin && cgo && !ios && !server && !purego

#import <AppKit/AppKit.h>
#import <WebKit/WebKit.h>

// How far the fingers go, in points, before a gesture is a swipe sideways or something else.
static const CGFloat decideAfter = 6;

typedef NS_ENUM(NSInteger, OVSwipe) { OVSwipeNone, OVSwipeUndecided, OVSwipeSideways };

static id monitor;
static OVSwipe swipe;
static CGFloat across, down;
static __weak WKWebView *page;

extern WKWebView *ovWebViewIn(NSView *view);

// say tells the page a step. The names are those of ui-next/shell/swipe.ts.
static void say(NSString *phase, NSEvent *event) {
    WKWebView *web = page;
    NSSize size = web.bounds.size;
    if (!web || size.width <= 0 || size.height <= 0) return;
    NSPoint at = [web convertPoint:event.locationInWindow fromView:nil];
    CGFloat y = web.flipped ? at.y : size.height - at.y;
    [web evaluateJavaScript:[NSString stringWithFormat:
        @"window.dispatchEvent(new CustomEvent('omniview:swipe',{detail:{phase:'%@',x:%f,y:%f,dx:%f}}))",
        phase, at.x / size.width, y / size.height, across]
          completionHandler:nil];
}

static void follow(NSEvent *event) {
    // What the trackpad sends once the fingers left it. A wheel has no phases at all.
    if (event.momentumPhase != NSEventPhaseNone) return;
    NSEventPhase phase = event.phase;
    if (phase & NSEventPhaseBegan) {
        if (swipe == OVSwipeSideways) say(@"cancel", event);
        across = down = 0;
        page = event.window.attachedSheet ? nil : ovWebViewIn(event.window.contentView);
        // Swipe between pages, in System Settings.
        swipe = page && NSEvent.isSwipeTrackingFromScrollEventsEnabled ? OVSwipeUndecided : OVSwipeNone;
    }
    if (swipe == OVSwipeNone) return;
    if (phase & (NSEventPhaseBegan | NSEventPhaseChanged)) {
        across += event.scrollingDeltaX;
        down += event.scrollingDeltaY;
        if (swipe == OVSwipeSideways && fabs(down) > fabs(across)) {
            // It became a scroll, and stays one.
            say(@"cancel", event);
            swipe = OVSwipeNone;
        } else if (swipe == OVSwipeSideways) {
            say(@"move", event);
        } else if (MAX(fabs(across), fabs(down)) >= decideAfter) {
            swipe = fabs(across) > 2 * fabs(down) ? OVSwipeSideways : OVSwipeNone;
            if (swipe == OVSwipeSideways) say(@"begin", event);
        }
    }
    if (phase & (NSEventPhaseEnded | NSEventPhaseCancelled)) {
        if (swipe == OVSwipeSideways) say(phase & NSEventPhaseEnded ? @"end" : @"cancel", event);
        swipe = OVSwipeNone;
    }
}

// ovWatchSwipes runs on the main thread. The events go on to where they went.
void ovWatchSwipes(void) {
    if (monitor) return;
    monitor = [NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskScrollWheel handler:^NSEvent *(NSEvent *event) {
        follow(event);
        return event;
    }];
}
