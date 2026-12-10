//go:build !ios && cgo && !server

package resource

/*
#cgo CFLAGS: -x objective-c -fobjc-arc -fblocks
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>
#include <stdint.h>

extern void ovResourceReviewAnswer(uintptr_t handle, int accepted);

static void *ovResourceReviewShow(void *nativeParent, const char *detail, size_t length, uintptr_t handle) {
	@autoreleasepool {
		NSWindow *parent = (__bridge NSWindow *)nativeParent;
		if (parent == nil || !parent.isVisible || parent.attachedSheet != nil) {
			return NULL;
		}
		NSAlert *alert = [[NSAlert alloc] init];
		alert.alertStyle = NSAlertStyleWarning;
		alert.messageText = @"Apply the reviewed changes?";
		alert.informativeText = [[NSString alloc] initWithBytes:detail length:length encoding:NSUTF8StringEncoding];
		[alert addButtonWithTitle:@"Cancel"];
		[alert addButtonWithTitle:@"Apply changes"].keyEquivalent = @"";
		[alert beginSheetModalForWindow:parent completionHandler:^(NSModalResponse response) {
			int accepted = response == NSAlertSecondButtonReturn;
			if (accepted) {
				// Hide the diff before Go can block on provider I/O. The
				// parent stays alive so its close hook can still revoke consent.
				[parent orderOut:nil];
			}
			ovResourceReviewAnswer(handle, accepted);
		}];
		return (__bridge_retained void *)alert;
	}
}

static void ovResourceReviewDismiss(void *value) {
	@autoreleasepool {
		NSAlert *alert = (__bridge_transfer NSAlert *)value;
		NSWindow *sheet = alert.window;
		NSWindow *parent = sheet.sheetParent;
		if (parent != nil) {
			[parent endSheet:sheet returnCode:NSModalResponseCancel];
		}
	}
}
*/
import "C"

import (
	"context"
	"runtime/cgo"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Start and dismiss the sheet on the UI thread. Wails MessageDialog would fall
// back to an app-modal alert if the review window closed before presentation.
func askResourceChangeConsent(ctx context.Context, review *resourceChangeReview, win *application.WebviewWindow, detail string) error {
	answer := make(chan bool, 1)
	handle := cgo.NewHandle(answer)
	sheet := application.InvokeSyncWithResult(func() unsafe.Pointer {
		if resourceReviewContextError(ctx, review) != nil {
			return nil
		}
		return C.ovResourceReviewShow(win.NativeWindow(), (*C.char)(unsafe.Pointer(unsafe.StringData(detail))), C.size_t(len(detail)), C.uintptr_t(handle))
	})
	if sheet == nil {
		handle.Delete()
		if err := resourceReviewContextError(ctx, review); err != nil {
			return err
		}
		return unavailableResourceChange()
	}
	defer application.InvokeSync(func() { C.ovResourceReviewDismiss(sheet) })
	return waitResourceReviewAssent(ctx, review, answer)
}

func waitResourceReviewAssent(ctx context.Context, review *resourceChangeReview, answer <-chan bool) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-review.lifetime.Done():
		return review.lifetime.Err()
	case accepted := <-answer:
		if !accepted {
			return context.Canceled
		}
		return resourceReviewContextError(ctx, review)
	}
}

//export ovResourceReviewAnswer
func ovResourceReviewAnswer(value C.uintptr_t, accepted C.int) {
	handle := cgo.Handle(value)
	answer := handle.Value().(chan bool)
	handle.Delete()
	answer <- accepted != 0
}
