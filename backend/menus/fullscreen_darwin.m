//go:build darwin && cgo && !ios && !server && !purego

#import <AppKit/AppKit.h>

// ovFollowFullScreen runs on the main thread. The items of the app's own stay on: each has a target that answers its action.
void ovFollowFullScreen(const char *title) {
    [NSApp.mainMenu itemWithTitle:@(title)].submenu.autoenablesItems = YES;
}
