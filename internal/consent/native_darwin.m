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
