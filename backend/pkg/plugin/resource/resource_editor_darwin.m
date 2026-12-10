//go:build !ios && cgo && !server

#import <AppKit/AppKit.h>
#import <WebKit/WebKit.h>
#include <stdint.h>

extern void *ovInlineSlotCreate(void *window, void *editor, const char *sessionID);
extern int ovInlineSlotSet(void *slot, double x, double y, double width, double height, double viewportWidth, double viewportHeight, int inspector, double panelHeight);
extern void ovInlineSlotHide(void *slot);
extern int ovInlineSlotVisible(void *slot);
extern int ovInlineSlotCanActivate(void *slot);
extern void ovInlineSlotClose(void *slot);

extern void ovInlineEditorWithdraw(uintptr_t handle);
extern void ovInlineEditorVisibility(uintptr_t handle, int visible);
extern void ovInlineEditorRelayout(uintptr_t handle);
extern void ovInlineEditorMessage(uintptr_t handle, const char *bytes, size_t length, int activated);
extern void *ovInlineEditorAsset(uintptr_t handle, const char *path, size_t *length);

static NSString *const OVEntry = @"ovkit://editor/index.html";
static NSString *const OVHandler = @"ovInlineEditor";
static NSString *const OVCSP = @"default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; worker-src 'self'; font-src 'self' data:; img-src 'self' data:; connect-src 'self'; frame-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; object-src 'none'";

@interface OVInlineEditor : NSObject <WKScriptMessageHandler, WKURLSchemeHandler, WKNavigationDelegate, WKUIDelegate>
@property(nonatomic, strong) NSWindow *owner;
@property(nonatomic, strong) WKWebView *view;
@property(nonatomic) uintptr_t handle;
@property(nonatomic) void *slot;
@property(nonatomic) BOOL navigated;
@property(nonatomic) BOOL retired;
- (BOOL)visible;
- (void)close;
@end

@implementation OVInlineEditor

- (BOOL)visible {
	return !self.retired && self.slot && self.owner.isVisible && self.owner.isKeyWindow && !self.owner.isMiniaturized && ovInlineSlotVisible(self.slot);
}

- (void)refreshVisibility:(NSNotification *)notification {
	if (!self.retired) ovInlineEditorVisibility(self.handle, [self visible]);
}

- (void)invalidateSlot:(NSNotification *)notification {
	if (!self.retired) ovInlineEditorVisibility(self.handle, 0);
}

- (void)relayoutSlot:(NSNotification *)notification {
	if (!self.retired) ovInlineEditorRelayout(self.handle);
}

- (void)withdraw:(NSNotification *)notification {
	if (self.retired) return;
	self.retired = YES;
	ovInlineEditorWithdraw(self.handle);
	if (self.slot) ovInlineSlotHide(self.slot);
}

- (void)close {
	self.retired = YES;
	[NSNotificationCenter.defaultCenter removeObserver:self];
	if (self.slot) {
		ovInlineSlotClose(self.slot);
		self.slot = NULL;
	}
	WKWebView *view = self.view;
	[view.configuration.userContentController removeScriptMessageHandlerForName:OVHandler];
	view.navigationDelegate = nil;
	view.UIDelegate = nil;
	[view stopLoading];
	self.view = nil;
	self.owner = nil;
}

- (void)webView:(WKWebView *)web decidePolicyForNavigationAction:(WKNavigationAction *)action decisionHandler:(void (^)(WKNavigationActionPolicy))decision {
	BOOL allowed = !self.retired && web == self.view && action.targetFrame.mainFrame && !self.navigated &&
		[action.request.URL.absoluteString isEqualToString:OVEntry];
	if (allowed) self.navigated = YES;
	decision(allowed ? WKNavigationActionPolicyAllow : WKNavigationActionPolicyCancel);
}

- (void)webView:(WKWebView *)web didFailProvisionalNavigation:(WKNavigation *)navigation withError:(NSError *)error {
	if (web == self.view && error.code != NSURLErrorCancelled) [self withdraw:nil];
}

- (void)webView:(WKWebView *)web didFailNavigation:(WKNavigation *)navigation withError:(NSError *)error {
	if (web == self.view && error.code != NSURLErrorCancelled) [self withdraw:nil];
}

- (void)webViewWebContentProcessDidTerminate:(WKWebView *)web {
	if (web == self.view) [self withdraw:nil];
}

- (WKWebView *)webView:(WKWebView *)web createWebViewWithConfiguration:(WKWebViewConfiguration *)config forNavigationAction:(WKNavigationAction *)action windowFeatures:(WKWindowFeatures *)features {
	return nil;
}

- (void)userContentController:(WKUserContentController *)controller didReceiveScriptMessage:(WKScriptMessage *)message {
	if (self.retired || message.webView != self.view || !message.frameInfo.mainFrame ||
		![message.name isEqualToString:OVHandler] || ![message.frameInfo.request.URL.absoluteString isEqualToString:OVEntry] ||
		![self.view.URL.absoluteString isEqualToString:OVEntry] || ![message.body isKindOfClass:NSString.class]) return;
	NSString *packet = message.body;
	size_t length = [packet lengthOfBytesUsingEncoding:NSUTF8StringEncoding];
	if (length == 0) return;
	BOOL activated = [self visible] && ovInlineSlotCanActivate(self.slot);
	if (length > (2 << 20)) {
		if (activated) ovInlineEditorMessage(self.handle, NULL, length, 1);
		return;
	}
	ovInlineEditorMessage(self.handle, packet.UTF8String, length, activated);
}

static NSString *ovInlineEditorMIME(NSString *extension) {
	if ([extension isEqualToString:@"html"]) return @"text/html; charset=utf-8";
	if ([extension isEqualToString:@"js"] || [extension isEqualToString:@"mjs"]) return @"text/javascript; charset=utf-8";
	if ([extension isEqualToString:@"css"]) return @"text/css; charset=utf-8";
	if ([extension isEqualToString:@"woff2"]) return @"font/woff2";
	if ([extension isEqualToString:@"ttf"]) return @"font/ttf";
	if ([extension isEqualToString:@"svg"]) return @"image/svg+xml";
	if ([extension isEqualToString:@"png"]) return @"image/png";
	if ([extension isEqualToString:@"wasm"]) return @"application/wasm";
	return nil;
}

- (void)webView:(WKWebView *)web startURLSchemeTask:(id<WKURLSchemeTask>)task {
	NSURLComponents *url = [NSURLComponents componentsWithURL:task.request.URL resolvingAgainstBaseURL:NO];
	NSString *path = url.path;
	NSString *mime = ovInlineEditorMIME(path.pathExtension);
	size_t length = 0;
	void *bytes = NULL;
	if (!self.retired && web == self.view && [task.request.HTTPMethod isEqualToString:@"GET"] &&
		[url.scheme isEqualToString:@"ovkit"] && [url.host isEqualToString:@"editor"] &&
		url.user == nil && url.password == nil && url.port == nil && url.query == nil && url.fragment == nil &&
		[path hasPrefix:@"/"] && [url.percentEncodedPath isEqualToString:path] && mime != nil) {
		bytes = ovInlineEditorAsset(self.handle, [path substringFromIndex:1].UTF8String, &length);
	}
	if (!bytes) {
		[task didFailWithError:[NSError errorWithDomain:NSURLErrorDomain code:NSURLErrorResourceUnavailable userInfo:nil]];
		return;
	}
	NSData *data = [NSData dataWithBytesNoCopy:bytes length:length freeWhenDone:YES];
	NSHTTPURLResponse *response = [[NSHTTPURLResponse alloc] initWithURL:task.request.URL statusCode:200 HTTPVersion:@"HTTP/1.1" headerFields:@{
		@"Content-Type": mime, @"Content-Length": [@(length) stringValue], @"Content-Security-Policy": OVCSP,
		@"Access-Control-Allow-Origin": @"*", @"X-Content-Type-Options": @"nosniff", @"Cache-Control": @"no-store",
	}];
	[task didReceiveResponse:response];
	[task didReceiveData:data];
	[task didFinish];
}

- (void)webView:(WKWebView *)web stopURLSchemeTask:(id<WKURLSchemeTask>)task {}

@end

void *ovInlineEditorCreate(void *window, uintptr_t handle, const char *sessionID) {
	@autoreleasepool {
		NSWindow *owner = (__bridge NSWindow *)window;
		if (!owner || !owner.isVisible || owner.isMiniaturized) return NULL;
		OVInlineEditor *editor = [[OVInlineEditor alloc] init];
		editor.owner = owner;
		editor.handle = handle;
		WKWebViewConfiguration *config = [[WKWebViewConfiguration alloc] init];
		config.websiteDataStore = WKWebsiteDataStore.nonPersistentDataStore;
		config.preferences.javaScriptCanOpenWindowsAutomatically = NO;
		config.preferences.tabFocusesLinks = YES;
		[config setURLSchemeHandler:editor forURLScheme:@"ovkit"];
		[config.userContentController addScriptMessageHandler:editor name:OVHandler];
		WKWebView *view = [[WKWebView alloc] initWithFrame:NSZeroRect configuration:config];
		editor.view = view;
		view.navigationDelegate = editor;
		view.UIDelegate = editor;
		if (@available(macOS 13.3, *)) view.inspectable = NO;
		editor.slot = ovInlineSlotCreate(window, (__bridge void *)view, sessionID);
		if (!editor.slot) {
			[editor close];
			return NULL;
		}
		NSNotificationCenter *center = NSNotificationCenter.defaultCenter;
		[center addObserver:editor selector:@selector(withdraw:) name:NSWindowWillCloseNotification object:owner];
		[center addObserver:editor selector:@selector(refreshVisibility:) name:NSWindowDidBecomeKeyNotification object:owner];
		[center addObserver:editor selector:@selector(invalidateSlot:) name:NSWindowDidResignKeyNotification object:owner];
		[center addObserver:editor selector:@selector(invalidateSlot:) name:NSWindowWillMiniaturizeNotification object:owner];
		[center addObserver:editor selector:@selector(invalidateSlot:) name:@"OVInlineSlotInvalidated" object:view];
		[center addObserver:editor selector:@selector(relayoutSlot:) name:@"OVInlineSlotRelayout" object:view];
		[view loadRequest:[NSURLRequest requestWithURL:[NSURL URLWithString:OVEntry]]];
		return (__bridge_retained void *)editor;
	}
}

int ovInlineEditorPlace(void *value, double x, double y, double width, double height, double viewportWidth, double viewportHeight, int inspector, double panelHeight) {
	OVInlineEditor *editor = (__bridge OVInlineEditor *)value;
	if (editor.retired || !editor.slot) return 0;
	int shown = ovInlineSlotSet(editor.slot, x, y, width, height, viewportWidth, viewportHeight, inspector, panelHeight);
	[editor refreshVisibility:nil];
	return shown;
}

void ovInlineEditorHide(void *value) {
	OVInlineEditor *editor = (__bridge OVInlineEditor *)value;
	if (!editor.retired && editor.slot) {
		ovInlineEditorVisibility(editor.handle, 0);
		ovInlineSlotHide(editor.slot);
	}
}

int ovInlineEditorSend(void *value, const void *bytes, size_t length) {
	@autoreleasepool {
		OVInlineEditor *editor = (__bridge OVInlineEditor *)value;
		if (editor.retired || ![editor.view.URL.absoluteString isEqualToString:OVEntry]) return 0;
		NSData *data = [NSData dataWithBytesNoCopy:(void *)bytes length:length freeWhenDone:NO];
		id packet = [NSJSONSerialization JSONObjectWithData:data options:0 error:NULL];
		if (!packet) return 0;
		[editor.view callAsyncJavaScript:@"window.dispatchEvent(new CustomEvent('ov-inline-editor', {detail: packet}));"
			arguments:@{@"packet": packet} inFrame:nil inContentWorld:WKContentWorld.pageWorld completionHandler:nil];
		return 1;
	}
}

void ovInlineEditorClose(void *value) {
	@autoreleasepool {
		OVInlineEditor *editor = (__bridge_transfer OVInlineEditor *)value;
		[editor close];
	}
}
