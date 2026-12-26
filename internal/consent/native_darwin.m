//go:build !server && !mcp && !ios && cgo && !purego && !private_mac_apis

#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#import <objc/runtime.h>
#include <stdbool.h>

static WKWebView *(*originalInit)(WKWebView *, SEL, NSRect, WKWebViewConfiguration *);
static void (*originalSetInspectable)(WKWebView *, SEL, BOOL);
static NSString *allowedDocument;

static WKWebView *initConsentWebView(WKWebView *view, SEL sel, NSRect frame, WKWebViewConfiguration *configuration) {
    configuration.websiteDataStore = WKWebsiteDataStore.nonPersistentDataStore;
    configuration.preferences.javaScriptCanOpenWindowsAutomatically = NO;
    if (@available(macOS 15.0, *)) {
        // The person types the name themselves: macOS puts the handle of Writing Tools over the edge of the field.
        // WebKit's header declares the property only for a deployment target of 15, and ours is older.
        [configuration setValue:@(NSWritingToolsBehaviorNone) forKey:@"writingToolsBehavior"];
    }
    return originalInit(view, sel, frame, configuration);
}

static void keepConsentWebViewPrivate(WKWebView *view, SEL sel, BOOL inspectable) {
    originalSetInspectable(view, sel, NO);
}

static void decideConsentNavigation(id delegate, SEL sel, WKWebView *view, WKNavigationAction *action,
                                    void (^decisionHandler)(WKNavigationActionPolicy)) {
    BOOL allow = action.targetFrame.isMainFrame && !view.configuration.websiteDataStore.isPersistent &&
        [action.request.URL.absoluteString isEqualToString:allowedDocument];
    decisionHandler(allow ? WKNavigationActionPolicyAllow : WKNavigationActionPolicyCancel);
}

void omniviewHideConsentFromDock(void) {
    // Wails sets the policy again when launch finishes. Setting it before the
    // run loop starts is what keeps the Dock from ever showing this process.
    [NSApplication.sharedApplication setActivationPolicy:NSApplicationActivationPolicyAccessory];
}

bool omniviewIsolateConsentWebView(const char *document) {
    @autoreleasepool {
        // Wails does not expose WKWebView's data store or a navigation policy.
        // Install these public WebKit hooks only before Wails starts in the
        // one-purpose child process. Refuse unknown Wails delegate layouts.
        Class delegate = objc_getClass("WebviewWindowDelegate");
        Method init = class_getInstanceMethod(WKWebView.class, @selector(initWithFrame:configuration:));
        SEL decide = @selector(webView:decidePolicyForNavigationAction:decisionHandler:);
        if (delegate == Nil || init == NULL || !class_addMethod(delegate, decide, (IMP)decideConsentNavigation, "v@:@@@?")) {
            return false;
        }
        allowedDocument = [[NSString alloc] initWithUTF8String:document];
        originalInit = (void *)method_setImplementation(init, (IMP)initConsentWebView);

        // Wails dev builds enable inspection unconditionally on macOS 13.3+.
        // Disable it at construction, before the window can load the prompt.
        Method inspect = class_getInstanceMethod(WKWebView.class, sel_registerName("setInspectable:"));
        if (inspect != NULL) {
            originalSetInspectable = (void *)method_setImplementation(inspect, (IMP)keepConsentWebViewPrivate);
        }
        return true;
    }
}

// A window on the screen that nobody sees and nothing reaches: WebKit then draws its page as it draws one that is seen. It is not made key, so no key goes to it,
// and the clicks over it go to what is under it. Called on the main thread.
void omniviewConsentCover(void *window) {
    NSWindow *covered = (NSWindow *)window;
    covered.alphaValue = 0;
    covered.ignoresMouseEvents = YES;
    covered.accessibilityHidden = YES;
    [covered orderFrontRegardless];
}

void omniviewConsentOffScreen(void *window) {
    [(NSWindow *)window orderOut:nil];
}

void omniviewConsentUncover(void *window) {
    NSWindow *covered = (NSWindow *)window;
    covered.ignoresMouseEvents = NO;
    covered.accessibilityHidden = NO;
    covered.alphaValue = 1;
}

// The host's own Escape, for a page that drew nothing and may hear no key. Called on the main thread. An Escape in the first moment was meant for what the person
// had in front before.
void omniviewConsentEscapeCloses(bool closes) {
    static id escape = nil;
    static bool offered = false;
    static NSTimeInterval since = 0;
    offered = closes;
    since = NSProcessInfo.processInfo.systemUptime;
    if (escape == nil) {
        escape = [[NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskKeyDown handler:^NSEvent *(NSEvent *event) {
            if (!offered || event.keyCode != 53) {
                return event;
            }
            if (!event.isARepeat && NSProcessInfo.processInfo.systemUptime - since >= 0.7) {
                [event.window performClose:nil];
            }
            return nil;
        }] retain];
    }
}

// While the dialog is open its loop is nested in a block of the main queue, which therefore runs no other: only blocks of the run loop do.
static void onModalLoop(void (^block)(void)) {
    CFRunLoopPerformBlock(CFRunLoopGetMain(), (__bridge CFTypeRef)NSModalPanelRunLoopMode, block);
    CFRunLoopWakeUp(CFRunLoopGetMain());
}

void omniviewRaiseSystemDialog(void) {
    onModalLoop(^{
        [NSApp activateIgnoringOtherApps:YES];
        [NSApp.modalWindow makeKeyAndOrderFront:nil];
    });
}

bool omniviewSystemDialogShown(void) {
    static bool first = true;
    static id escape = nil;
    __block bool shown = false;
    dispatch_semaphore_t answered = dispatch_semaphore_create(0);
    onModalLoop(^{
        shown = NSApp.modalWindow.isVisible;
        if (shown && first) {
            first = false;
            // A process that never had a window is behind every other, and Escape has no button of its own beside Return.
            NSApp.modalWindow.level = NSFloatingWindowLevel;
            [NSApp activateIgnoringOtherApps:YES];
            [NSApp.modalWindow makeKeyAndOrderFront:nil];
            escape = [[NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskKeyDown handler:^NSEvent *(NSEvent *event) {
                if (event.keyCode != 53) {
                    return event;
                }
                [NSApp stopModalWithCode:NSAlertFirstButtonReturn]; // Wails adds the last button first: Keep running.
                return nil;
            }] retain];
        }
        dispatch_semaphore_signal(answered);
    });
    // The block may still run after this: it holds what it uses.
    bool inTime = dispatch_semaphore_wait(answered, dispatch_time(DISPATCH_TIME_NOW, NSEC_PER_SEC)) == 0;
    dispatch_release(answered);
    return inTime && shown;
}
