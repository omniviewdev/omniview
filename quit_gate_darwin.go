//go:build ui_next && darwin && cgo && !ios && !server && !purego

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>
#import <CoreServices/CoreServices.h>

static bool ovSystemQuit(void) {
    NSAppleEventDescriptor *event = NSAppleEventManager.sharedAppleEventManager.currentAppleEvent;
    return event.eventID == kAEQuitApplication &&
        ([event paramDescriptorForKeyword:kAEQuitReason] != nil ||
         [event attributeDescriptorForKeyword:kAEQuitReason] != nil);
}
*/
import "C"

import "github.com/wailsapp/wails/v3/pkg/application"

func installQuitGate(options *application.Options) *quitGate {
	gate := new(quitGate)
	gate.approve = options.ShouldQuit
	options.ShouldQuit = func() bool { return gate.shouldQuit(bool(C.ovSystemQuit())) }
	return gate
}
