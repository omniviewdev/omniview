//go:build darwin && !ios && !server && cgo && !purego

#import <AppKit/AppKit.h>
#import <WebKit/WebKit.h>
#import <objc/runtime.h>
#include "native_darwin.h"

// The window owns its effects. Wails keeps its original WKWebView, delegates,
// drag overlay, toolbar and window buttons for the entire window lifetime.
@interface OVWindowMaterialState : NSObject
@property(nonatomic, weak) WKWebView *web;
@property(nonatomic, strong) NSColor *underPageColor;
@property(nonatomic, strong) NSView *glass;
@end
@implementation OVWindowMaterialState
@end

static char stateKey;

static BOOL requiresOpaque(void) {
    NSWorkspace *workspace = NSWorkspace.sharedWorkspace;
    return workspace.accessibilityDisplayShouldReduceTransparency || workspace.accessibilityDisplayShouldIncreaseContrast;
}

// This one key is the entire private API surface. Even the read is restricted
// to next-native builds running macOS 26+. An accepted write is not enough:
// if WebKit doesn't return the requested value the window stays solid.
static BOOL webBackground(WKWebView *web, NSNumber *draws) API_AVAILABLE(macos(26.0));
static BOOL webBackground(WKWebView *web, NSNumber *draws) {
    @try {
        id value = [web valueForKey:@"drawsBackground"];
        if (![value isKindOfClass:NSNumber.class]) return NO;
        if (!draws || [value isEqualToNumber:draws]) return YES;
        [web setValue:draws forKey:@"drawsBackground"];
        value = [web valueForKey:@"drawsBackground"];
        return [value isKindOfClass:NSNumber.class] && [value isEqualToNumber:draws];
    } @catch (NSException *exception) {
        return NO;
    }
}

// One pane of the system's regular glass under the page. It keeps the colors of the desktop and takes the glare of a white
// one, which the words on it need, and it is the same in front and behind another app. What the page paints over it is worked
// out from its measured colors: another style or material needs `DESKTOPS` in packages/kit/src/theme/grounds.ts read again.
static BOOL enterGlass(OVWindowMaterialState *state) API_AVAILABLE(macos(26.0));
static BOOL enterGlass(OVWindowMaterialState *state) {
#if __has_include(<AppKit/NSGlassEffectView.h>)
    WKWebView *web = state.web;
    if (!state.glass) {
        NSGlassEffectView *glass = [[NSGlassEffectView alloc] initWithFrame:web.frame];
        glass.style = NSGlassEffectViewStyleRegular;
        glass.cornerRadius = 0; // the window clips the corners
        glass.contentView = [NSView new];
        state.glass = glass;
    }
    state.glass.frame = web.frame;
    state.glass.autoresizingMask = web.autoresizingMask;
    if (state.glass.superview != web.superview) [web.superview addSubview:state.glass positioned:NSWindowBelow relativeTo:web];
    return YES;
#else
    return NO;
#endif
}

static void restoreSolid(NSWindow *window, OVWindowMaterialState *state) API_AVAILABLE(macos(26.0));
static void restoreSolid(NSWindow *window, OVWindowMaterialState *state) {
    // Wails marks even MacBackdropNormal windows nonopaque at construction.
    window.opaque = YES;
    // Seen before the first paint and at the edge of a resize: the system's own ground, light or dark with the window's scheme.
    window.backgroundColor = NSColor.windowBackgroundColor;
    if (!state) return;
    [state.glass removeFromSuperview];
    webBackground(state.web, @YES);
#if MAC_OS_X_VERSION_MAX_ALLOWED >= 120000
    state.web.underPageBackgroundColor = state.underPageColor;
#endif
}

// What the system draws of the window: its buttons, and the desktop behind the page.
void ovWindowScheme(void *pointer, int scheme) {
    NSWindow *window = (__bridge NSWindow *)pointer;
    window.appearance = scheme == 0 ? nil : [NSAppearance appearanceNamed:scheme == 1 ? NSAppearanceNameAqua : NSAppearanceNameDarkAqua];
}

// The system's own material lies under the whole page: the page paints a tint over it where the window's ground is (`data-ov-glass`), and its sheets are solid.
OVGlassResult ovApplyGlass(void *pointer, bool wanted, bool highContrast) {
    NSWindow *window = (__bridge NSWindow *)pointer;
    BOOL forced = highContrast || requiresOpaque();
    if (@available(macOS 26.0, *)) {
        OVWindowMaterialState *state = objc_getAssociatedObject(window, &stateKey);
        WKWebView *web = state.web;
        if (!web) {
            // Wails creates its WKWebView directly under the content view. If
            // that contract changes, leave the unknown hierarchy alone.
            for (NSView *child in window.contentView.subviews) {
                if ([child isKindOfClass:WKWebView.class]) { web = (WKWebView *)child; break; }
            }
        }
        BOOL solid = forced || !wanted;
        BOOL supported = web != nil && webBackground(web, solid ? nil : @NO);
        if (solid || !supported) {
            if (!solid && !state && web) webBackground(web, @YES); // roll back even a partially accepted first write
            restoreSolid(window, state);
            return (OVGlassResult){ false, supported, forced ? OVAccessibility : supported ? OVSupported : OVWebViewUnavailable };
        }
        if (!state) {
            state = [OVWindowMaterialState new];
            state.web = web;
#if MAC_OS_X_VERSION_MAX_ALLOWED >= 120000
            state.underPageColor = web.underPageBackgroundColor;
#endif
            objc_setAssociatedObject(window, &stateKey, state, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
        }
#if MAC_OS_X_VERSION_MAX_ALLOWED >= 120000
        web.underPageBackgroundColor = NSColor.clearColor;
#endif
        window.opaque = NO;
        window.backgroundColor = NSColor.clearColor;
        if (!enterGlass(state)) { // built without the system's glass
            restoreSolid(window, state);
            return (OVGlassResult){ false, false, OVUnsupported };
        }
        return (OVGlassResult){ true, true, OVSupported };
    }
    // No undocumented WK call on older macOS.
    window.opaque = YES;
    window.backgroundColor = NSColor.windowBackgroundColor;
    return (OVGlassResult){ false, false, OVUnsupported };
}

uint32_t ovAccent(bool dark) {
    __block uint32_t rgb = 0;
    NSAppearance *appearance = [NSAppearance appearanceNamed:dark ? NSAppearanceNameDarkAqua : NSAppearanceNameAqua];
    [appearance performAsCurrentDrawingAppearance:^{
        NSColor *color = [NSColor.selectedContentBackgroundColor colorUsingColorSpace:NSColorSpace.sRGBColorSpace];
        for (NSNumber *part in @[ @(color.redComponent), @(color.greenComponent), @(color.blueComponent) ])
            rgb = rgb << 8 | (uint32_t)lround(MIN(MAX(part.doubleValue, 0), 1) * 255);
    }];
    return rgb;
}

@interface OVEnvironmentObserver : NSObject
@property(nonatomic, strong) id token;
@property(nonatomic, strong) id colors;
@property(nonatomic) uintptr_t handle;
@property(nonatomic) BOOL forced;
@end
@implementation OVEnvironmentObserver
@end

void *ovObserveEnvironment(void *window, uintptr_t handle) {
    OVEnvironmentObserver *observer = [OVEnvironmentObserver new];
    observer.handle = handle;
    observer.forced = requiresOpaque();
    __weak OVEnvironmentObserver *weakObserver = observer;
    observer.token = [NSWorkspace.sharedWorkspace.notificationCenter
        addObserverForName:NSWorkspaceAccessibilityDisplayOptionsDidChangeNotification object:nil
        queue:NSOperationQueue.mainQueue usingBlock:^(NSNotification *notification) {
            OVEnvironmentObserver *owner = weakObserver;
            BOOL forced = requiresOpaque();
            if (owner.handle != 0 && owner.forced != forced) {
                owner.forced = forced;
                ovGlassEnvironmentChanged(owner.handle);
            }
        }];
    observer.colors = [NSNotificationCenter.defaultCenter
        addObserverForName:NSSystemColorsDidChangeNotification object:nil
        queue:NSOperationQueue.mainQueue usingBlock:^(NSNotification *notification) {
            OVEnvironmentObserver *owner = weakObserver;
            if (owner.handle != 0) ovGlassEnvironmentChanged(owner.handle);
        }];
    return (__bridge_retained void *)observer;
}

void ovStopObservingEnvironment(void *pointer) {
    OVEnvironmentObserver *observer = (__bridge_transfer OVEnvironmentObserver *)pointer;
    observer.handle = 0;
    [NSWorkspace.sharedWorkspace.notificationCenter removeObserver:observer.token];
    [NSNotificationCenter.defaultCenter removeObserver:observer.colors];
}
