//go:build darwin && cgo && wkperf && !production && !server

#import <AppKit/AppKit.h>
#import <WebKit/WebKit.h>
#include <math.h>
#include <time.h>
#include "wkperf_presentation_darwin.h"

extern void wkperfPresentationMark(uintptr_t handle, char *stage, WKPerfPresentationRecord *record);

// WKWebView.mm implements this via callAfterNextPresentationUpdate. This is
// a WebKit UI-process callback, not evidence of scanout or compositor timing.
@interface WKWebView (OmniviewWKPerfPresentation)
- (void)_doAfterNextPresentationUpdate:(void (^)(void))callback;
@end

enum { pendingLimit = 64, waitSeconds = 2 };

static uint64_t uptimeNS(void) {
    return clock_gettime_nsec_np(CLOCK_UPTIME_RAW);
}

static WKPerfPresentationState stateForWindow(NSWindow *window) {
    return (WKPerfPresentationState){
        .window_number = window.windowNumber,
        .display_id = [window.screen.deviceDescription[@"NSScreenNumber"] unsignedIntValue],
        .app_active = NSApp.active,
        .window_key = window.keyWindow,
        .window_visible = window.visible,
        .window_occlusion_visible = (window.occlusionState & NSWindowOcclusionStateVisible) != 0,
        .window_miniaturized = window.miniaturized,
    };
}

static void findPresentationView(NSView *view, WKWebView **found, unsigned int *count) {
    if ([view isKindOfClass:WKWebView.class]) {
        *found = (WKWebView *)view;
        ++*count;
    }
    for (NSView *child in view.subviews) {
        if (*count > 1)
            return;
        findPresentationView(child, found, count);
    }
}

@interface OmniviewWKPerfPresentation : NSObject {
@public
    uintptr_t handle;
    NSWindow *window;
    WKWebView *view;
    id eventMonitor;
    NSTimer *timer;
    BOOL scheduled, waiting, stalled, observedFirst, invokingSPI;
    uint64_t requestedNS;
    WKPerfPresentationRecord pending[pendingLimit];
    unsigned int pendingCount;
    WKPerfPresentationRecord drops;
}
- (void)requestUpdate;
- (void)updated;
- (void)timeout;
- (void)stop:(const char *)stage;
@end

// AppKit-thread only. Deferred blocks capture an integer, not a window,
// collector, or cgo handle value they can call after the collector stops.
static NSMutableDictionary<NSNumber *, OmniviewWKPerfPresentation *> *collectors;

@implementation OmniviewWKPerfPresentation

- (void)dealloc {
    [view release];
    [window release];
    [super dealloc];
}

- (void)clearTimer {
    [timer invalidate];
    [timer release];
    timer = nil;
}

- (void)emit:(const char *)stage at:(uint64_t)stamp {
    WKPerfPresentationRecord record = drops;
    record.at_ns = stamp;
    record.requested_ns = requestedNS;
    record.state = stateForWindow(window);
    wkperfPresentationMark(handle, (char *)stage, &record);
}

- (void)recordInput:(NSEvent *)event {
    if (stalled) {
        ++drops.dropped_stalled;
        return;
    }
    if (pendingCount == pendingLimit) {
        ++drops.dropped_capacity;
        return;
    }

    uint64_t observed = uptimeNS();
    double stamp = event.timestamp * 1e9;
    if (!isfinite(stamp) || stamp <= 0 || stamp > observed) {
        ++drops.dropped_clock;
        return;
    }
    pending[pendingCount++] = (WKPerfPresentationRecord){
        .input_ns = (uint64_t)stamp,
        .input_observed_ns = observed,
        .event_type = (uint32_t)event.type,
        .input_state = stateForWindow(window),
    };
    if (waiting || scheduled)
        return;

    // Let AppKit continue normal event delivery. Do not forward or alter input.
    scheduled = YES;
    uintptr_t token = handle;
    CFRunLoopPerformBlock(CFRunLoopGetMain(), kCFRunLoopCommonModes, ^{
        [collectors[@(token)] requestUpdate];
    });
    CFRunLoopWakeUp(CFRunLoopGetMain());
}

- (void)requestUpdate {
    scheduled = NO;
    if (waiting)
        return;
    if (view.window != window || ![view respondsToSelector:@selector(_doAfterNextPresentationUpdate:)]) {
        [self stop:"host.presentation.view_lost"];
        return;
    }
    waiting = YES;
    requestedNS = uptimeNS();
    uintptr_t token = handle;
    timer = [[NSTimer timerWithTimeInterval:waitSeconds repeats:NO block:^(NSTimer *unused) {
        [collectors[@(token)] timeout];
    }] retain];
    [NSRunLoop.mainRunLoop addTimer:timer forMode:NSRunLoopCommonModes];
    // WebKit can complete inline when it has no running process/drawing area.
    // Such completions are not eligible for the input latency sample.
    invokingSPI = YES;
    @try {
        [view _doAfterNextPresentationUpdate:^{
            [collectors[@(token)] updated];
        }];
    } @catch (NSException *unused) {
        [self stop:"host.presentation.spi_failed"];
    } @finally {
        OmniviewWKPerfPresentation *current = collectors[@(token)];
        if (current)
            current->invokingSPI = NO;
    }
}

- (void)updated {
    uint64_t callbackNS = uptimeNS();
    if (!waiting)
        return;
    [self clearTimer];
    waiting = NO;
    BOOL wasStalled = stalled;
    stalled = NO;
    if (view.window != window) {
        [self stop:"host.presentation.view_lost"];
        return;
    }
    if (invokingSPI) {
        drops.dropped_inline += pendingCount;
        pendingCount = 0;
        [self emit:"host.presentation.callback_inline" at:callbackNS];
        requestedNS = 0;
        return;
    }

    // Take one timestamp and visibility snapshot for the entire callback.
    BOOL first = !observedFirst;
    observedFirst = YES;
    WKPerfPresentationState callbackState = stateForWindow(window);
    if (first || wasStalled || pendingCount) {
        WKPerfPresentationRecord record = drops;
        record.at_ns = callbackNS;
        record.requested_ns = requestedNS;
        record.state = callbackState;
        wkperfPresentationMark(handle, first ? "host.presentation.first_callback" :
                               wasStalled ? "host.presentation.late_callback" : "host.presentation.callback", &record);
    }
    for (unsigned int i = 0; i < pendingCount; ++i) {
        WKPerfPresentationRecord *record = &pending[i];
        record->at_ns = callbackNS;
        record->requested_ns = requestedNS;
        record->state = callbackState;
        wkperfPresentationMark(handle, "host.presentation.input_to_callback", record);
    }
    pendingCount = 0;
    requestedNS = 0;
}

- (void)timeout {
    if (!waiting || stalled)
        return;
    [self clearTimer];
    stalled = YES;
    drops.dropped_timeout += pendingCount;
    pendingCount = 0;
    // Do not add more WebKit callbacks to an outstanding stalled request.
    [self emit:"host.presentation.callback_timeout" at:uptimeNS()];
}

- (void)stop:(const char *)stage {
    NSNumber *key = @(handle);
    if (collectors[key] != self)
        return;
    // Keep self alive until after removal and final emission.
    [self retain];
    [collectors removeObjectForKey:key];
    [NSNotificationCenter.defaultCenter removeObserver:self];
    if (eventMonitor) {
        [NSEvent removeMonitor:eventMonitor];
        eventMonitor = nil;
    }
    [self clearTimer];
    drops.dropped_detach += pendingCount;
    pendingCount = 0;
    [self emit:stage at:uptimeNS()];
    [self release];
}

- (void)windowClosed:(NSNotification *)note {
    [self stop:"host.presentation.detached"];
}

@end

const char *wkperfPresentationAttach(void *nativeWindow, uintptr_t handle) {
    if (![(id)nativeWindow isKindOfClass:NSWindow.class])
        return "NSWindow unavailable";
    NSWindow *window = nativeWindow;
    WKWebView *view = nil;
    unsigned int count = 0;
    findPresentationView(window.contentView, &view, &count);
    if (count != 1 || view.window != window)
        return "expected exactly one attached WKWebView in the owned NSWindow";
    if (![view respondsToSelector:@selector(_doAfterNextPresentationUpdate:)])
        return "WebKit presentation callback SPI unavailable";

    if (!collectors)
        collectors = [[NSMutableDictionary alloc] init];
    OmniviewWKPerfPresentation *collector = [[OmniviewWKPerfPresentation alloc] init];
    collector->handle = handle;
    collector->window = [window retain];
    collector->view = [view retain];
    collectors[@(handle)] = collector;

    [NSNotificationCenter.defaultCenter addObserver:collector selector:@selector(windowClosed:)
                                               name:NSWindowWillCloseNotification object:window];
    NSEventMask mask = NSEventMaskLeftMouseDown | NSEventMaskRightMouseDown | NSEventMaskOtherMouseDown | NSEventMaskScrollWheel;
    collector->eventMonitor = [NSEvent addLocalMonitorForEventsMatchingMask:mask handler:^NSEvent *(NSEvent *event) {
        OmniviewWKPerfPresentation *current = collectors[@(handle)];
        if (current && event.window == current->window)
            [current recordInput:event];
        return event;
    }];
    [collector emit:"host.presentation.attached" at:uptimeNS()];
    if (!collector->eventMonitor)
        [collector emit:"host.presentation.input_monitor_unavailable" at:uptimeNS()];
    [collector requestUpdate];
    [collector release];
    return NULL;
}

void wkperfPresentationStopAll(void) {
    for (OmniviewWKPerfPresentation *collector in [collectors allValues])
        [collector stop:"host.presentation.detached"];
    [collectors release];
    collectors = nil;
}
