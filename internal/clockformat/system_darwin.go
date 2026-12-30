//go:build darwin && cgo && !ios && !server && !purego

package clockformat

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation
#include <Foundation/Foundation.h>
#include <stdlib.h>

static char *clockRegion(void) {
    @autoreleasepool {
        NSString *code = [NSLocale autoupdatingCurrentLocale].countryCode;
        return code == nil ? NULL : strdup(code.UTF8String);
    }
}

static char *clockPattern(void) {
    @autoreleasepool {
        NSString *pattern = [NSDateFormatter dateFormatFromTemplate:@"j" options:0 locale:[NSLocale autoupdatingCurrentLocale]];
        return pattern == nil ? NULL : strdup(pattern.UTF8String);
    }
}
*/
import "C"

import "unsafe"

func system() string { return tag(taken(C.clockRegion()), taken(C.clockPattern())) }

func taken(text *C.char) string {
	if text == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(text))
	return C.GoString(text)
}
