//go:build !ios && cgo && !server

#import <AppKit/AppKit.h>
#import <WebKit/WebKit.h>
#include <math.h>

static NSString *const OVInlineSlotRelayout = @"OVInlineSlotRelayout";
static NSString *const OVInlineObserverName = @"ovInlineShellLayout";

// Read the real top layer and aperture in an isolated world. Plugins cannot replace the DOM
// methods used by this observer or post to its native handler. It only attests to presentation;
// neither a DOM measurement nor a call from the shell supplies the native frame or write authority.
static NSString *const OVInlineShellObserver = @"(() => {"
	"globalThis.ovInlineStop?.();"
	"const send = window.webkit.messageHandlers.ovInlineShellLayout;"
	"const aperture = '[data-page-layer=\"shown\"] [data-shell-part=\"inlineDetailSlot\"][data-inline-session]';"
	"const inspect = '[data-shell-part=\"frame\"][data-rail][data-sidebar]';"
	"const popovers = '[popover]:popover-open:not([role=\"tooltip\"])';"
	"const modal = 'dialog[open], [data-ov-menu-popup]:not([popover]), [data-ov-part=\"popover\"]:not([popover])';"
	"let outlet, last, frame;"
	"const publish = (next) => { const key = JSON.stringify(next); if (key !== last) { last = key; send.postMessage(next); } };"
	"const resize = new ResizeObserver(schedule);"
	"resize.observe(document.documentElement);"
	"function schedule() { if (!frame) frame = requestAnimationFrame(read); }"
	"const layerOn = () => document.querySelector(modal) || (CSS.supports('selector(:popover-open)') && document.querySelector(popovers));"
	"function read() {"
	"  frame = 0;"
	"  const matches = Array.from(document.querySelectorAll(aperture)).filter(node => node.getClientRects().length !== 0);"
	"  const next = matches.length === 1 ? matches[0] : null;"
	"  if (outlet !== next) { if (outlet) resize.unobserve(outlet); outlet = next; if (outlet) resize.observe(outlet); }"
	"  const shell = outlet?.closest('[data-shell-part=\"window\"]');"
	"  const pane = outlet?.closest(inspect);"
	"  const session = outlet?.getAttribute('data-inline-session');"
	"  if (!shell || !pane || document.hidden || outlet.closest('[hidden], [inert]') || !outlet.getClientRects().length ||"
	"      session?.length !== 36 || shell.hasAttribute('data-resizing') || layerOn()) { publish([]); return; }"
	"  const panel = shell.querySelector('[data-shell-part=\"panel\"]:not([hidden])');"
	"  if (panel?.hasAttribute('data-maximized')) { publish([]); return; }"
	"  const {x, y, width, height} = outlet.getBoundingClientRect();"
	"  publish([x, y, width, height, innerWidth, innerHeight, Number(pane.hasAttribute('data-inspector')), panel?.getBoundingClientRect().height ?? 0, session]);"
	"}"
	"const before = (event) => {"
	"  if (event.newState === 'open' && event.target.matches('dialog, [popover]:not([role=\"tooltip\"])')) publish([]);"
	"  schedule();"
	"};"
	"const hidden = () => { if (document.hidden) publish([]); schedule(); };"
	"const changes = new MutationObserver(() => { if (layerOn()) publish([]); schedule(); });"
	"changes.observe(document.body, {childList:true, subtree:true, attributes:true, attributeFilter:["
	"  'open','hidden','inert','popover','class','style','data-inline-session','data-inspector','data-rail','data-sidebar','data-resizing','data-maximized','data-page-layer']});"
	"document.addEventListener('beforetoggle', before, true);"
	"document.addEventListener('toggle', schedule, true);"
	"document.addEventListener('visibilitychange', hidden);"
	"window.addEventListener('resize', schedule);"
	"const pagehide = () => publish([]);"
	"window.addEventListener('pagehide', pagehide);"
	"window.addEventListener('pageshow', schedule);"
	"globalThis.ovInlineStop = () => {"
	"  document.removeEventListener('beforetoggle', before, true);"
	"  document.removeEventListener('toggle', schedule, true);"
	"  document.removeEventListener('visibilitychange', hidden);"
	"  window.removeEventListener('resize', schedule);"
	"  window.removeEventListener('pagehide', pagehide);"
	"  window.removeEventListener('pageshow', schedule);"
	"  changes.disconnect(); resize.disconnect(); if (frame) cancelAnimationFrame(frame);"
	"};"
	"read();"
	"})()";

@class OVInlineSlot;

@interface OVInlineOverlayObserver : NSObject <WKScriptMessageHandler>
@property(nonatomic, weak) WKWebView *shell;
@property(nonatomic, strong) WKContentWorld *world;
@property(nonatomic, strong) NSHashTable<OVInlineSlot *> *slots;
@property(nonatomic, copy) NSArray *sample;
- (void)stop;
@end
static NSString *const OVInlineSlotInvalidated = @"OVInlineSlotInvalidated";

@interface OVInlineSlotView : NSView
@property(nonatomic) BOOL freshPointer;
@end

@implementation OVInlineSlotView
- (void)mouseMoved:(NSEvent *)event {
	if (NSEvent.pressedMouseButtons == 0 && NSPointInRect([self convertPoint:event.locationInWindow fromView:nil], self.bounds)) {
		self.freshPointer = YES;
	}
}
@end

// The inset is the detail ViewFrame's own layout. The adjoining tracks are the real shell's, not margins submitted by the renderer.
static const CGFloat OVInlineLeft = 5 + 45 + 244 + 5 + 12;
static const CGFloat OVInlineTop = 40 + 12 + 112;
static const CGFloat OVInlineRight = 5 + 20;
static const CGFloat OVInlineInspector = 5 + 360;
static const CGFloat OVInlineBottom = 32 + 5 + 12;

@interface OVInlineSlot : NSObject
@property(nonatomic, weak) NSWindow *window;
@property(nonatomic, weak) WKWebView *shell;
@property(nonatomic, strong) WKWebView *editor;
@property(nonatomic, strong) OVInlineSlotView *view;
@property(nonatomic, copy) NSString *sessionID;
@property(nonatomic, strong) NSMutableIndexSet *keys;
@property(nonatomic) NSUInteger buttons;
@property(nonatomic, strong) id monitor;
@property(nonatomic, strong) OVInlineOverlayObserver *overlay;
@property(nonatomic) BOOL resumeFocus;
@property(nonatomic) BOOL hasPresented;
- (BOOL)visible;
- (BOOL)focused;
- (void)invalidate;
- (void)hide;
- (BOOL)entryGesture;
@end

static WKWebView *ovInlineShell(NSView *view) {
	if ([view isKindOfClass:OVInlineSlotView.class]) return nil;
	if ([view isKindOfClass:WKWebView.class]) return (WKWebView *)view;
	for (NSView *child in view.subviews) {
		WKWebView *shell = ovInlineShell(child);
		if (shell != nil) return shell;
	}
	return nil;
}

static NSMapTable<NSWindow *, OVInlineSlot *> *ovInlineVisibleSlots(void) {
	static NSMapTable<NSWindow *, OVInlineSlot *> *slots;
	if (slots == nil) slots = NSMapTable.weakToWeakObjectsMapTable;
	return slots;
}

@implementation OVInlineSlot
// This is native input evidence, not a flag supplied by a renderer or a claim about which resource it opened.
static BOOL ovInlineTabChord(NSEvent *event) {
	NSEventModifierFlags mods = event.modifierFlags & (NSEventModifierFlagCommand | NSEventModifierFlagControl | NSEventModifierFlagOption);
	return event.keyCode == 48 && mods == NSEventModifierFlagControl;
}

static BOOL ovInlinePaletteChord(NSEvent *event) {
	NSEventModifierFlags mods = event.modifierFlags & (NSEventModifierFlagCommand | NSEventModifierFlagControl | NSEventModifierFlagOption | NSEventModifierFlagShift);
	return event.keyCode == 40 && mods == NSEventModifierFlagCommand;
}

- (BOOL)focused {
	NSResponder *responder = self.window.firstResponder;
	return [responder isKindOfClass:NSView.class] && [(NSView *)responder isDescendantOf:self.editor];
}

- (BOOL)entryGesture {
	NSEvent *event = NSApp.currentEvent;
	if (event.window != self.window) return NO;
	NSTimeInterval age = NSProcessInfo.processInfo.systemUptime - event.timestamp;
	if (age < 0 || age > 0.6) return NO;
	WKWebView *shell = self.shell;
	NSPoint point;
	if (event.type == NSEventTypeLeftMouseDown || event.type == NSEventTypeLeftMouseUp) {
		point = [shell convertPoint:event.locationInWindow fromView:nil];
	} else if ((event.type == NSEventTypeKeyDown || event.type == NSEventTypeKeyUp) &&
		(event.keyCode == 36 || event.keyCode == 49 || event.keyCode == 76)) {
		id<NSAccessibility> target = [shell accessibilityFocusedUIElement];
		if (![target respondsToSelector:@selector(accessibilityFrame)] ||
			![[target accessibilityRole] isEqualToString:NSAccessibilityRadioButtonRole]) return NO;
		NSRect frame = [target accessibilityFrame];
		NSPoint center = [self.window convertPointFromScreen:NSMakePoint(NSMidX(frame), NSMidY(frame))];
		point = [shell convertPoint:center fromView:nil];
	} else {
		return NO;
	}
	NSRect viewport = shell.bounds;
	CGFloat y = shell.isFlipped ? point.y - NSMinY(viewport) : NSMaxY(viewport) - point.y;
	return point.x >= NSMinX(viewport) + OVInlineLeft && point.x < NSMaxX(viewport) - OVInlineRight &&
		y >= OVInlineTop - 40 && y < OVInlineTop;
}

- (BOOL)visible {
	NSWindow *owner = self.window;
	return owner != nil && owner.isVisible && !owner.isMiniaturized && owner.attachedSheet == nil &&
		self.view.window == owner && !self.view.isHiddenOrHasHiddenAncestor && self.shell.window == owner &&
		!self.shell.isHiddenOrHasHiddenAncestor && [ovInlineVisibleSlots() objectForKey:owner] == self;
}

- (void)invalidate {
	[self.keys removeAllIndexes];
	self.buttons = 0;
	self.view.freshPointer = NO;
	[NSNotificationCenter.defaultCenter postNotificationName:OVInlineSlotInvalidated object:self.editor];
}

- (void)hide {
	if (self.view.isHidden) return;
	NSWindow *owner = self.window;
	BOOL focused = [self focused];
	self.view.hidden = YES;
	self.editor.accessibilityHidden = YES;
	if (owner != nil && [ovInlineVisibleSlots() objectForKey:owner] == self) [ovInlineVisibleSlots() removeObjectForKey:owner];
	if (focused) [owner makeFirstResponder:self.shell];
	[self invalidate];
	NSAccessibilityPostNotification(owner, NSAccessibilityLayoutChangedNotification);
}

- (void)shellResized:(NSNotification *)notification {
	self.resumeFocus |= [self focused];
	[self hide];
}

- (void)ownerBlurred:(NSNotification *)notification {
	self.resumeFocus = NO;
	if ([self visible]) [self invalidate];
}

- (void)ownerCovered:(NSNotification *)notification {
	self.resumeFocus = NO;
	[self hide];
}

- (NSEvent *)event:(NSEvent *)event {
	if (event.window != self.window) return event;
	if (![self visible]) {
		if (event.type == NSEventTypeLeftMouseDown || event.type == NSEventTypeRightMouseDown || event.type == NSEventTypeOtherMouseDown) {
			self.resumeFocus = NO;
		} else if (self.hasPresented && event.type == NSEventTypeKeyDown && !event.isARepeat && ovInlineTabChord(event)) {
			self.resumeFocus = YES;
		} else if (event.type == NSEventTypeKeyDown &&
			(event.keyCode == 36 || event.keyCode == 48 || event.keyCode == 49 || event.keyCode == 76)) {
			self.resumeFocus = NO;
		}
		return event;
	}
	if (event.type == NSEventTypeKeyDown || event.type == NSEventTypeKeyUp) {
		if (![self focused]) return event;
		BOOL down = event.type == NSEventTypeKeyDown;
		if (down && !event.isARepeat) {
			[self.keys addIndex:event.keyCode];
			if (ovInlinePaletteChord(event) || ovInlineTabChord(event)) self.resumeFocus = YES;
		}
		BOOL fresh = [self.keys containsIndex:event.keyCode];
		if (!down) [self.keys removeIndex:event.keyCode];
		return fresh ? event : nil;
	}

	// Only a press started over the stable native slot can end there. A press inherited
	// from the shell, a drag across a divider, and a press on a just-moved view cannot click Apply.
	BOOL inside = NSPointInRect([self.view convertPoint:event.locationInWindow fromView:nil], self.view.bounds);
	NSUInteger bit = (NSUInteger)1 << event.buttonNumber;
	switch (event.type) {
	case NSEventTypeLeftMouseDown: case NSEventTypeRightMouseDown: case NSEventTypeOtherMouseDown:
		if (!inside) {
			self.resumeFocus = NO;
			return event;
		}
		if (!self.view.freshPointer) return nil;
		self.buttons |= bit;
		return event;
	case NSEventTypeLeftMouseUp: case NSEventTypeRightMouseUp: case NSEventTypeOtherMouseUp: {
		BOOL fresh = (self.buttons & bit) != 0;
		self.buttons &= ~bit;
		return !inside || fresh ? event : nil;
	}
	default:
		return !inside || (self.buttons & bit) != 0 ? event : nil;
	}
}
@end

static NSMapTable<WKWebView *, OVInlineOverlayObserver *> *ovInlineObservers(void) {
	static NSMapTable<WKWebView *, OVInlineOverlayObserver *> *observers;
	if (observers == nil) observers = NSMapTable.weakToWeakObjectsMapTable;
	return observers;
}

@implementation OVInlineOverlayObserver
- (void)userContentController:(WKUserContentController *)controller didReceiveScriptMessage:(WKScriptMessage *)message {
	if (message.webView != self.shell || !message.frameInfo.mainFrame || ![message.body isKindOfClass:NSArray.class]) return;
	NSArray *sample = message.body;
	if (sample.count != 0) {
		if (sample.count != 9 || ![sample.lastObject isKindOfClass:NSString.class]) return;
		for (NSUInteger index = 0; index < 8; index++) {
			id value = sample[index];
			if (![value isKindOfClass:NSNumber.class] || !isfinite([value doubleValue])) return;
		}
	}
	if ([sample isEqualToArray:self.sample]) return;
	self.sample = sample;
	// Visibility notifications can synchronously close or attach an editor.
	for (OVInlineSlot *slot in self.slots.allObjects) {
		BOOL matches = [slot.sessionID isEqualToString:sample.lastObject];
		[slot hide];
		if (matches) {
			[NSNotificationCenter.defaultCenter postNotificationName:OVInlineSlotRelayout object:slot.editor];
		}
	}
}

- (void)stop {
	WKWebView *shell = self.shell;
	if (shell == nil) return;
	if (@available(macOS 11.0, *)) {
		[shell evaluateJavaScript:@"globalThis.ovInlineStop?.()" inFrame:nil inContentWorld:self.world completionHandler:nil];
		[shell.configuration.userContentController removeScriptMessageHandlerForName:OVInlineObserverName contentWorld:self.world];
	}
	[ovInlineObservers() removeObjectForKey:shell];
}
@end

API_AVAILABLE(macos(11.0))
static OVInlineOverlayObserver *ovInlineObserveShell(WKWebView *shell) {
	OVInlineOverlayObserver *observer = [ovInlineObservers() objectForKey:shell];
	if (observer != nil) return observer;
	observer = [[OVInlineOverlayObserver alloc] init];
	observer.shell = shell;
	observer.slots = NSHashTable.weakObjectsHashTable;
	observer.world = [WKContentWorld worldWithName:@"Omniview Inline Layout"];
	[shell.configuration.userContentController addScriptMessageHandler:observer contentWorld:observer.world name:OVInlineObserverName];
	[ovInlineObservers() setObject:observer forKey:shell];
	[shell evaluateJavaScript:OVInlineShellObserver inFrame:nil inContentWorld:observer.world completionHandler:nil];
	return observer;
}

void *ovInlineSlotCreate(void *ownerPointer, void *editorPointer, const char *sessionID) {
	NSWindow *owner = (__bridge NSWindow *)ownerPointer;
	WKWebView *editor = (__bridge WKWebView *)editorPointer;
	WKWebView *shell = ovInlineShell(owner.contentView);
	NSView *parent = shell.superview;
	if (editor == nil || parent == nil || editor.superview != nil) return NULL;

	OVInlineSlot *slot = [[OVInlineSlot alloc] init];
	if (@available(macOS 11.0, *)) {
		slot.overlay = ovInlineObserveShell(shell);
		[slot.overlay.slots addObject:slot];
	} else {
		return NULL;
	}
	slot.window = owner;
	slot.shell = shell;
	slot.editor = editor;
	slot.keys = NSMutableIndexSet.indexSet;
	slot.sessionID = [NSString stringWithUTF8String:sessionID];
	slot.view = [[OVInlineSlotView alloc] initWithFrame:NSZeroRect];
	slot.view.hidden = YES;
	slot.view.wantsLayer = YES;
	slot.view.layer.masksToBounds = YES;
	editor.accessibilityHidden = YES;
	editor.frame = slot.view.bounds;
	editor.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
	[slot.view addSubview:editor];
	NSTrackingArea *tracking = [[NSTrackingArea alloc] initWithRect:NSZeroRect options:NSTrackingMouseMoved | NSTrackingActiveInKeyWindow | NSTrackingInVisibleRect owner:slot.view userInfo:nil];
	[slot.view addTrackingArea:tracking];
	[parent addSubview:slot.view positioned:NSWindowAbove relativeTo:shell];

	NSNotificationCenter *centre = NSNotificationCenter.defaultCenter;
	shell.postsFrameChangedNotifications = YES;
	[centre addObserver:slot selector:@selector(shellResized:) name:NSViewFrameDidChangeNotification object:shell];
	[centre addObserver:slot selector:@selector(ownerBlurred:) name:NSWindowDidResignKeyNotification object:owner];
	[centre addObserver:slot selector:@selector(ownerCovered:) name:NSWindowWillCloseNotification object:owner];
	[centre addObserver:slot selector:@selector(ownerCovered:) name:NSWindowWillMiniaturizeNotification object:owner];
	[centre addObserver:slot selector:@selector(ownerCovered:) name:NSWindowWillBeginSheetNotification object:owner];

	NSEventMask keys = NSEventMaskKeyDown | NSEventMaskKeyUp;
	NSEventMask pointer = NSEventMaskLeftMouseDown | NSEventMaskLeftMouseUp | NSEventMaskLeftMouseDragged |
		NSEventMaskRightMouseDown | NSEventMaskRightMouseUp | NSEventMaskRightMouseDragged |
		NSEventMaskOtherMouseDown | NSEventMaskOtherMouseUp | NSEventMaskOtherMouseDragged;
	__weak OVInlineSlot *weakSlot = slot;
	slot.monitor = [NSEvent addLocalMonitorForEventsMatchingMask:keys | pointer handler:^NSEvent *(NSEvent *event) {
		OVInlineSlot *surface = weakSlot;
		return surface == nil ? event : [surface event:event];
	}];
	if (slot.monitor == nil) {
		[centre removeObserver:slot];
		[slot.overlay.slots removeObject:slot];
		if (slot.overlay.slots.count == 0) [slot.overlay stop];
		[editor removeFromSuperview];
		[slot.view removeFromSuperview];
		return NULL;
	}
	return (__bridge_retained void *)slot;
}

static BOOL ovInlineEqual(CGFloat actual, CGFloat expected) {
	return isfinite(actual) && fabs(actual - expected) <= 1;
}

int ovInlineSlotSet(void *pointer, double x, double y, double width, double height, double viewportWidth, double viewportHeight, int inspector, double panelHeight) {
	OVInlineSlot *slot = (__bridge OVInlineSlot *)pointer;
	NSWindow *window = slot.window;
	WKWebView *shell = slot.shell;
	NSRect viewport = shell.bounds;
	CGFloat paneWidth = NSWidth(viewport) - OVInlineLeft - OVInlineRight - (inspector ? OVInlineInspector : 0);
	CGFloat paneHeight = NSHeight(viewport) - OVInlineTop - OVInlineBottom - panelHeight;
	if (window == nil || !window.isVisible || window.isMiniaturized || window.attachedSheet != nil ||
		shell.window != window || shell.isHiddenOrHasHiddenAncestor || shell.superview != slot.view.superview ||
		!ovInlineEqual(viewportWidth, NSWidth(viewport)) || !ovInlineEqual(viewportHeight, NSHeight(viewport)) ||
		!isfinite(panelHeight) || (panelHeight != 0 && (panelHeight < 119 || panelHeight > NSHeight(viewport) - 311)) ||
		paneWidth < 320 || paneHeight < 90 || !ovInlineEqual(x, OVInlineLeft) || !ovInlineEqual(y, OVInlineTop) ||
		!ovInlineEqual(width, paneWidth) || !ovInlineEqual(height, paneHeight)) {
		[slot hide];
		return 0;
	}
	NSArray *sample = slot.overlay.sample;
	if (sample.count != 9 || ![slot.sessionID isEqualToString:sample[8]] || !ovInlineEqual(x, [sample[0] doubleValue]) ||
		!ovInlineEqual(y, [sample[1] doubleValue]) || !ovInlineEqual(width, [sample[2] doubleValue]) ||
		!ovInlineEqual(height, [sample[3] doubleValue]) || !ovInlineEqual(viewportWidth, [sample[4] doubleValue]) ||
		!ovInlineEqual(viewportHeight, [sample[5] doubleValue]) || inspector != [sample[6] intValue] ||
		!ovInlineEqual(panelHeight, [sample[7] doubleValue])) {
		[slot hide];
		return 0;
	}
	OVInlineSlot *prior = [ovInlineVisibleSlots() objectForKey:window];
	if (prior != nil && prior != slot) return 0;

	CGFloat localY = shell.isFlipped ? NSMinY(viewport) + OVInlineTop : NSMaxY(viewport) - OVInlineTop - paneHeight;
	NSRect frame = [shell convertRect:NSMakeRect(NSMinX(viewport) + OVInlineLeft, localY, paneWidth, paneHeight) toView:shell.superview];
	BOOL newlyShown = slot.view.isHidden;
	if (!NSEqualRects(frame, slot.view.frame) && !newlyShown) {
		[slot invalidate];
	}
	slot.view.frame = frame;
	[ovInlineVisibleSlots() setObject:slot forKey:window];
	slot.view.hidden = NO;
	slot.editor.accessibilityHidden = NO;
	BOOL takeFocus = newlyShown && window.isKeyWindow && (slot.resumeFocus || (!slot.hasPresented && [slot entryGesture]));
	BOOL focused = takeFocus && [window makeFirstResponder:slot.editor];
	slot.hasPresented = YES;
	if (newlyShown) slot.resumeFocus = NO;
	if (newlyShown) NSAccessibilityPostNotification(window, NSAccessibilityLayoutChangedNotification);
	return focused ? 3 : 1;
}

void ovInlineSlotHide(void *pointer) {
	OVInlineSlot *slot = (__bridge OVInlineSlot *)pointer;
	[slot hide];
}

int ovInlineSlotVisible(void *pointer) {
	return [(__bridge OVInlineSlot *)pointer visible];
}

int ovInlineSlotCanActivate(void *pointer) {
	OVInlineSlot *slot = (__bridge OVInlineSlot *)pointer;
	return [slot visible] && slot.window.isKeyWindow && !slot.window.inLiveResize && [slot focused];
}

void ovInlineSlotClose(void *pointer) {
	OVInlineSlot *slot = (__bridge_transfer OVInlineSlot *)pointer;
	[slot hide];
	[NSNotificationCenter.defaultCenter removeObserver:slot];
	if (slot.monitor != nil) [NSEvent removeMonitor:slot.monitor];
	[slot.overlay.slots removeObject:slot];
	if (slot.overlay.slots.count == 0) [slot.overlay stop];
	[slot.editor removeFromSuperview];
	[slot.view removeFromSuperview];
}
