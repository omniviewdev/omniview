//go:build darwin && cgo && !ios && !server && !purego

#import <AppKit/AppKit.h>
#import "center_darwin.h"

extern void ovFrontChanged(int process);

int ovFrontProcess(void) {
    @autoreleasepool {
        return NSWorkspace.sharedWorkspace.frontmostApplication.processIdentifier;
    }
}

void ovWatchFront(void) {
    [NSWorkspace.sharedWorkspace.notificationCenter
        addObserverForName:NSWorkspaceDidActivateApplicationNotification
                    object:nil
                     queue:nil
                usingBlock:^(NSNotification *change) {
                    NSRunningApplication *front = change.userInfo[NSWorkspaceApplicationKey];
                    ovFrontChanged(front.processIdentifier);
                }];
}
