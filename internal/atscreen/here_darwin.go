//go:build darwin && cgo && !ios

package atscreen

/*
#cgo LDFLAGS: -framework CoreGraphics -framework CoreFoundation
#include <ApplicationServices/ApplicationServices.h>

static bool omniviewFlag(CFDictionaryRef session, CFStringRef key, bool none) {
	CFTypeRef value = CFDictionaryGetValue(session, key);
	if (value != NULL && CFGetTypeID(value) == CFBooleanGetTypeID()) {
		return CFBooleanGetValue(value);
	}
	int number = 0;
	if (value != NULL && CFGetTypeID(value) == CFNumberGetTypeID() && CFNumberGetValue(value, kCFNumberIntType, &number)) {
		return number != 0;
	}
	return none;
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
