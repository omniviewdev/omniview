//go:build darwin && cgo && wkperf && !production && !server

#import <AppKit/AppKit.h>
#import <WebKit/WebKit.h>
#include <stdint.h>

extern void wkperfInspectorReady(uintptr_t handle);
extern void wkperfInspectorSent(uintptr_t handle);
extern void wkperfInspectorFailed(uintptr_t handle, char *reason);
extern void wkperfInspectorFrame(uintptr_t handle, char *data, int length);

// Declarations from WebKit's private headers. Every SPI is checked before use.
@interface WKWebView (OmniviewWKPerfInspector)
- (id)_inspector;
@end

@interface NSObject (OmniviewWKPerfInspector)
- (BOOL)isConnected;
- (id)delegate;
- (void)setDelegate:(id)delegate;
- (void)connect;
- (void)close;
- (WKWebView *)extensionHostWebView;
@end

@interface WKPreferences (OmniviewWKPerfInspector)
@property (nonatomic, setter=_setDeveloperExtrasEnabled:) BOOL _developerExtrasEnabled;
@end

@interface WKUserContentController (OmniviewWKPerfInspector)
- (void)_removeUserScript:(WKUserScript *)script;
@end

static NSString *const handlerName = @"omniviewWKPerfInspector";

static void findInspectedView(NSView *view, WKWebView **found, unsigned int *count) {
    if ([view isKindOfClass:WKWebView.class]) {
        *found = (WKWebView *)view;
        ++*count;
    }
    for (NSView *child in view.subviews) {
        if (*count > 1)
            return;
        findInspectedView(child, found, count);
    }
}

@interface OmniviewWKPerfInspector : NSObject <WKScriptMessageHandler> {
@public
    uintptr_t handle;
    id inspector;
    WKPreferences *preferences;
    WKWebView *frontend;
    WKUserContentController *content;
    WKUserScript *script;
    BOOL priorDeveloperExtras;
    BOOL ownsInspector;
    BOOL installedHandler;
}
- (void)disconnect;
@end

// All access, including native-to-Go callbacks, stays on the AppKit thread.
static OmniviewWKPerfInspector *activeConnection;

@implementation OmniviewWKPerfInspector

- (void)disconnect {
    handle = 0;
    if (installedHandler)
        [content removeScriptMessageHandlerForName:handlerName];
    if (script)
        [content _removeUserScript:script];
    if (ownsInspector) {
        [inspector setDelegate:nil];
        [inspector close];
        preferences._developerExtrasEnabled = priorDeveloperExtras;
    }
}

- (void)dealloc {
    [script release];
    [content release];
    [frontend release];
    [preferences release];
    [inspector release];
    [super dealloc];
}

- (void)inspectorFrontendLoaded:(id)loaded {
    if (!handle || loaded != inspector)
        return;
    [frontend evaluateJavaScript:@"typeof window.omniviewWKPerfSendToBackend === 'function' && typeof InspectorFrontendHost.sendMessageToBackend === 'function'"
                completionHandler:^(id result, NSError *error) {
        if (!handle)
            return;
        if (error || ![result isEqual:@YES])
            wkperfInspectorFailed(handle, "WebKit Inspector frontend does not expose the bridge hooks");
        else
            wkperfInspectorReady(handle);
    }];
}

- (void)userContentController:(WKUserContentController *)controller didReceiveScriptMessage:(WKScriptMessage *)message {
    if (!handle || message.webView != frontend || !message.frameInfo.isMainFrame ||
        ![message.frameInfo.request.URL.scheme isEqualToString:@"inspector-resource"] ||
        ![message.body isKindOfClass:NSString.class])
        return;
    NSString *body = message.body;
    NSUInteger length = [body lengthOfBytesUsingEncoding:NSUTF8StringEncoding];
    if (length == 0 || length > (128UL << 20)) {
        wkperfInspectorFailed(handle, "native WebKit Inspector message exceeded the recorder limit");
        return;
    }
    const char *data = body.UTF8String;
    if (data)
        wkperfInspectorFrame(handle, (char *)data, (int)length);
}

@end

static const char *attachInspector(OmniviewWKPerfInspector *bridge, void *window, const char *source) {
    if (![(id)window isKindOfClass:NSWindow.class])
        return "main NSWindow is unavailable";
    WKWebView *view = nil;
    unsigned int count = 0;
    findInspectedView([(NSWindow *)window contentView], &view, &count);
    if (count != 1)
        return "expected one WKWebView in the main window";
    if (![view respondsToSelector:@selector(_inspector)])
        return "WKWebView does not expose the native Inspector SPI";
    id inspector = [view _inspector];
    if (![inspector respondsToSelector:@selector(isConnected)] ||
        ![inspector respondsToSelector:@selector(delegate)] ||
        ![inspector respondsToSelector:@selector(setDelegate:)] ||
        ![inspector respondsToSelector:@selector(connect)] ||
        ![inspector respondsToSelector:@selector(close)] ||
        ![inspector respondsToSelector:@selector(extensionHostWebView)])
        return "native WebKit Inspector SPI is unavailable";
    if ([inspector isConnected] || [inspector delegate] || [inspector extensionHostWebView])
        return "close the existing Web Inspector before recording";
    WKPreferences *preferences = view.configuration.preferences;
    if (![preferences respondsToSelector:@selector(_developerExtrasEnabled)] ||
        ![preferences respondsToSelector:@selector(_setDeveloperExtrasEnabled:)])
        return "WebKit developer extras SPI is unavailable";

    bridge->inspector = [inspector retain];
    bridge->preferences = [preferences retain];
    bridge->priorDeveloperExtras = preferences._developerExtrasEnabled;
    bridge->ownsInspector = YES;
    preferences._developerExtrasEnabled = YES;
    [inspector setDelegate:bridge];
    // connect creates the frontend view synchronously, but loads its document
    // later on the main run loop. Install the tap before target discovery.
    [inspector connect];
    bridge->frontend = [[inspector extensionHostWebView] retain];
    if (!bridge->frontend || bridge->frontend == view)
        return "WebKit did not create a separate Inspector frontend";
    bridge->content = [bridge->frontend.configuration.userContentController retain];
    if (![bridge->content respondsToSelector:@selector(_removeUserScript:)])
        return "WebKit Inspector user script SPI is unavailable";
    [bridge->content addScriptMessageHandler:bridge name:handlerName];
    bridge->installedHandler = YES;
    bridge->script = [[WKUserScript alloc] initWithSource:[NSString stringWithUTF8String:source]
                                           injectionTime:WKUserScriptInjectionTimeAtDocumentStart
                                        forMainFrameOnly:YES];
    [bridge->content addUserScript:bridge->script];
    return NULL;
}

void wkperfInspectorClose(uintptr_t handle) {
    @autoreleasepool {
        OmniviewWKPerfInspector *bridge = activeConnection;
        if (!bridge || bridge->handle != handle)
            return;
        activeConnection = nil;
        [bridge disconnect];
        [bridge release];
    }
}

void wkperfInspectorCloseActive(void) {
    if (activeConnection)
        wkperfInspectorClose(activeConnection->handle);
}

const char *wkperfInspectorOpen(void *window, uintptr_t handle, const char *source) {
    @autoreleasepool {
        if (!NSThread.isMainThread)
            return "native WebKit Inspector requires the AppKit thread";
        if (activeConnection)
            return "native WebKit Inspector already has a recorder";
        activeConnection = [[OmniviewWKPerfInspector alloc] init];
        activeConnection->handle = handle;
        const char *error;
        @try {
            error = attachInspector(activeConnection, window, source);
        } @catch (NSException *exception) {
            error = "WebKit refused to attach its native Inspector frontend";
        }
        if (error)
            wkperfInspectorClose(handle);
        return error;
    }
}

void wkperfInspectorSend(uintptr_t handle, const char *payload, size_t length) {
    @autoreleasepool {
        OmniviewWKPerfInspector *bridge = activeConnection;
        if (!bridge || bridge->handle != handle || ![bridge->inspector isConnected]) {
            wkperfInspectorFailed(handle, "native WebKit Inspector disconnected");
            return;
        }
        NSString *command = [[[NSString alloc] initWithBytes:payload length:length encoding:NSUTF8StringEncoding] autorelease];
        if (!command) {
            wkperfInspectorFailed(handle, "WebKit Inspector commands require UTF-8 JSON");
            return;
        }
        [bridge->frontend callAsyncJavaScript:@"window.omniviewWKPerfSendToBackend(command)"
                                    arguments:@{@"command": command}
                                      inFrame:nil
                               inContentWorld:WKContentWorld.pageWorld
                            completionHandler:^(id result, NSError *error) {
            if (!bridge->handle)
                return;
            if (error)
                wkperfInspectorFailed(handle, "native WebKit Inspector rejected the command");
            else
                wkperfInspectorSent(handle);
        }];
    }
}
