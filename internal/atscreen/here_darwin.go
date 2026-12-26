//go:build darwin && cgo && !ios

package atscreen

/*
#cgo LDFLAGS: -framework CoreGraphics -framework CoreFoundation
#include <ApplicationServices/ApplicationServices.h>

static bool omniviewFlag(CFDictionaryRef session, CFStringRef key, bool none) {
	CFTypeRef value = CFDictionaryGetValue(session, key);
	return value != NULL && CFGetTypeID(value) == CFBooleanGetTypeID() ? CFBooleanGetValue(value) : none;
}

static bool omniviewAtScreen(void) {
	CFDictionaryRef session = CGSessionCopyCurrentDictionary();
	if (session == NULL) {
		return true;
	}
	bool here = omniviewFlag(session, kCGSessionOnConsoleKey, true) && !omniviewFlag(session, CFSTR("CGSSessionScreenIsLocked"), false);
	CFRelease(session);
	return here;
}
*/
import "C"

func here() bool { return bool(C.omniviewAtScreen()) }
