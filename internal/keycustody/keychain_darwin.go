//go:build darwin && !ios && cgo && !server

package keycustody

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation

#include <CoreFoundation/CoreFoundation.h>
#include <Security/Security.h>
#include <limits.h>
#include <pwd.h>
#include <stdio.h>
#include <string.h>
#include <unistd.h>

// The statuses that keychain.go tells apart, as it spells them: a value that the SDK changes stops the build.
_Static_assert(errSecSuccess == 0, "errSecSuccess");
_Static_assert(errSecUserCanceled == -128, "errSecUserCanceled");
_Static_assert(errSecAuthFailed == -25293, "errSecAuthFailed");
_Static_assert(errSecDuplicateItem == -25299, "errSecDuplicateItem");
_Static_assert(errSecItemNotFound == -25300, "errSecItemNotFound");
_Static_assert(errSecInteractionNotAllowed == -25308, "errSecInteractionNotAllowed");
_Static_assert(errSecInteractionRequired == -25315, "errSecInteractionRequired");
_Static_assert(errSecInDarkWake == -25320, "errSecInDarkWake");
_Static_assert(errSecInvalidOwnerEdit == -25244, "errSecInvalidOwnerEdit");

// A keychain is chosen by its file, whether it is locked is a flag of its status, and whether a call may prompt is the process's
// setting. All three are the SecKeychain API, which the operating system has deprecated since 10.10 and still has, and the SecItem
// API has no other way to say any of them (see keychain.go): these six functions are the only deprecated ones that this file uses,
// and the warning is silenced for them alone. They are weak references, so that a system that drops one starts the host all the
// same: the custody then answers errSecUnimplemented.
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
extern OSStatus SecKeychainOpen(const char *pathName, SecKeychainRef *keychain) __attribute__((weak_import));
extern OSStatus SecKeychainGetStatus(SecKeychainRef keychainRef, SecKeychainStatus *keychainStatus) __attribute__((weak_import));
extern OSStatus SecKeychainUnlock(SecKeychainRef keychain, UInt32 passwordLength, const void *password, Boolean usePassword)
	__attribute__((weak_import));
extern OSStatus SecKeychainGetUserInteractionAllowed(Boolean *state) __attribute__((weak_import));
extern OSStatus SecKeychainSetUserInteractionAllowed(Boolean state) __attribute__((weak_import));
_Static_assert(kSecUnlockStateStatus == 1, "kSecUnlockStateStatus");

// The calls that the three operations make into the keychain, and the one that reads the state of a keychain, as variables: the
// tests of this package put recorders in their place for the length of a test (noteCalls), and nothing else does.
static OSStatus (*itemAdd)(CFDictionaryRef, CFTypeRef *) = SecItemAdd;
static OSStatus (*itemCopy)(CFDictionaryRef, CFTypeRef *) = SecItemCopyMatching;
static OSStatus (*itemDelete)(CFDictionaryRef) = SecItemDelete;
static OSStatus (*keychainFlags)(SecKeychainRef, SecKeychainStatus *) = SecKeychainGetStatus;

// interactionAllowed reads, and allowInteraction changes, the process's setting of whether the keychain may wait for a person.
// Go makes the setting for the length of a call and puts it back (quietly), so that an item whose access list does not admit the
// caller answers errSecAuthFailed where it would have asked a person.
static OSStatus interactionAllowed(Boolean *allowed) {
	if (SecKeychainGetUserInteractionAllowed == NULL) {
		return errSecUnimplemented;
	}
	return SecKeychainGetUserInteractionAllowed(allowed);
}

static OSStatus allowInteraction(Boolean allowed) {
	if (SecKeychainSetUserInteractionAllowed == NULL) {
		return errSecUnimplemented;
	}
	return SecKeychainSetUserInteractionAllowed(allowed);
}

// loginKeychain opens the login keychain by its file in the home directory that the account has in the user database, which
// no HOME in the environment changes, or the keychain file at override when there is one, and reads its status flags. A file that
// is not there is errSecNoSuchKeychain: SecItemAdd given a keychain that does not exist makes the item in the default keychain,
// and a search that is limited to one does not look in the others, so a keychain that cannot be opened must never reach either.
static OSStatus loginKeychain(const char *override, SecKeychainRef *keychain, SecKeychainStatus *flags) {
	if (SecKeychainOpen == NULL || keychainFlags == NULL) {
		return errSecUnimplemented;
	}
	char path[PATH_MAX];
	if (override != NULL && override[0] != '\0') {
		if (strlen(override) >= sizeof path) {
			return errSecNoSuchKeychain;
		}
		strcpy(path, override);
	} else {
		struct passwd account;
		struct passwd *found = NULL;
		char scratch[4096];
		if (getpwuid_r(getuid(), &account, scratch, sizeof scratch, &found) != 0 || found == NULL || account.pw_dir == NULL ||
		    account.pw_dir[0] != '/') {
			return errSecNoSuchKeychain;
		}
		int written = snprintf(path, sizeof path, "%s/Library/Keychains/login.keychain-db", account.pw_dir);
		if (written < 0 || (size_t)written >= sizeof path) {
			return errSecNoSuchKeychain;
		}
	}
	SecKeychainRef opened = NULL;
	OSStatus status = SecKeychainOpen(path, &opened);
	if (status != errSecSuccess) {
		return status;
	}
	status = keychainFlags(opened, flags);
	if (status != errSecSuccess) {
		CFRelease(opened);
		return status;
	}
	*keychain = opened;
	return errSecSuccess;
}

// keychainLocked says whether the keychain is locked. It asks nothing of a person: the lock is a flag of the keychain's status.
static OSStatus keychainLocked(const char *override, int *locked) {
	SecKeychainRef keychain = NULL;
	SecKeychainStatus flags = 0;
	OSStatus status = loginKeychain(override, &keychain, &flags);
	if (status != errSecSuccess) {
		return status;
	}
	CFRelease(keychain);
	*locked = (flags & kSecUnlockStateStatus) == 0;
	return errSecSuccess;
}

// keychainUnlock unlocks the keychain: with no password given, the keychain shows the dialog that asks the user for it.
static OSStatus keychainUnlock(const char *override) {
	if (SecKeychainUnlock == NULL) {
		return errSecUnimplemented;
	}
	SecKeychainRef keychain = NULL;
	SecKeychainStatus flags = 0;
	OSStatus status = loginKeychain(override, &keychain, &flags);
	if (status != errSecSuccess) {
		return status;
	}
	status = SecKeychainUnlock(keychain, 0, NULL, false);
	CFRelease(keychain);
	return status;
}

// The queries. Each of the three operations has one function that builds the whole of its query, and passes what it builds to the
// SecItem call as it is, so that what a query holds is read in one place and is seen by the tests (noteCalls). Every query names
// the item by its class, its service AND its account: a query that left out the account would name every item of the service, and
// a delete by it would remove one that is another store's.

// itemQuery returns the query for the generic password item of the service and the account: never synchronizable.
static CFMutableDictionaryRef itemQuery(const char *service, const char *account) {
	CFMutableDictionaryRef query =
		CFDictionaryCreateMutable(kCFAllocatorDefault, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	CFStringRef serviceName = CFStringCreateWithCString(kCFAllocatorDefault, service, kCFStringEncodingUTF8);
	CFStringRef accountName = CFStringCreateWithCString(kCFAllocatorDefault, account, kCFStringEncodingUTF8);
	if (query == NULL || serviceName == NULL || accountName == NULL) {
		if (query != NULL) CFRelease(query);
		if (serviceName != NULL) CFRelease(serviceName);
		if (accountName != NULL) CFRelease(accountName);
		return NULL;
	}
	CFDictionarySetValue(query, kSecClass, kSecClassGenericPassword);
	CFDictionarySetValue(query, kSecAttrService, serviceName);
	CFDictionarySetValue(query, kSecAttrAccount, accountName);
	CFDictionarySetValue(query, kSecAttrSynchronizable, kCFBooleanFalse);
	CFRelease(serviceName);
	CFRelease(accountName);
	return query;
}

// searchQuery is itemQuery that looks in the keychain alone, and not in the others of the search list.
static CFMutableDictionaryRef searchQuery(const char *service, const char *account, SecKeychainRef keychain) {
	CFMutableDictionaryRef query = itemQuery(service, account);
	if (query == NULL) {
		return NULL;
	}
	const void *keychains[1] = {keychain};
	CFArrayRef list = CFArrayCreate(kCFAllocatorDefault, keychains, 1, &kCFTypeArrayCallBacks);
	if (list == NULL) {
		CFRelease(query);
		return NULL;
	}
	CFDictionarySetValue(query, kSecMatchSearchList, list);
	CFRelease(list);
	return query;
}

// readQuery asks for the data of the one item that searchQuery names.
static CFMutableDictionaryRef readQuery(const char *service, const char *account, SecKeychainRef keychain) {
	CFMutableDictionaryRef query = searchQuery(service, account, keychain);
	if (query == NULL) {
		return NULL;
	}
	CFDictionarySetValue(query, kSecReturnData, kCFBooleanTrue);
	CFDictionarySetValue(query, kSecMatchLimit, kSecMatchLimitOne);
	return query;
}

// removeQuery names the one item that is deleted: the item of the service and the account in the keychain, and no other.
static CFMutableDictionaryRef removeQuery(const char *service, const char *account, SecKeychainRef keychain) {
	return searchQuery(service, account, keychain);
}

// addQuery is the item to make in the keychain: its name, its label and its data.
static CFMutableDictionaryRef addQuery(const char *service, const char *account, const char *label, CFDataRef data,
                                       SecKeychainRef keychain) {
	CFMutableDictionaryRef query = itemQuery(service, account);
	CFStringRef text = CFStringCreateWithCString(kCFAllocatorDefault, label, kCFStringEncodingUTF8);
	if (query == NULL || text == NULL) {
		if (query != NULL) CFRelease(query);
		if (text != NULL) CFRelease(text);
		return NULL;
	}
	CFDictionarySetValue(query, kSecValueData, data);
	CFDictionarySetValue(query, kSecAttrLabel, text);
	CFDictionarySetValue(query, kSecUseKeychain, keychain);
	CFRelease(text);
	return query;
}

// takeData copies the data that SecItemCopyMatching returned into out, as much as capacity holds, and sets length to the length
// that the data has; and it releases result, whatever it is: the call made it for the caller to release. The memory is the
// system's, and not ours to zero.
static OSStatus takeData(CFTypeRef result, void *out, size_t capacity, size_t *length) {
	OSStatus status = errSecSuccess;
	if (result == NULL || CFGetTypeID(result) != CFDataGetTypeID()) {
		status = errSecInternalError;
	} else {
		CFIndex have = CFDataGetLength((CFDataRef)result);
		size_t copied = (size_t)have < capacity ? (size_t)have : capacity;
		*length = (size_t)have;
		if (copied > 0) {
			CFDataGetBytes((CFDataRef)result, CFRangeMake(0, (CFIndex)copied), (UInt8 *)out);
		}
	}
	if (result != NULL) {
		CFRelease(result);
	}
	return status;
}

// keychainAdd only replaces an existing item when asked to rotate a registry
// token. Credential keys always use add alone. Wipe the copy of the secret.
static OSStatus keychainAdd(const char *override, const char *service, const char *account, const char *label, const void *secret,
                            size_t secretLength, Boolean replace) {
	SecKeychainRef keychain = NULL;
	SecKeychainStatus flags = 0;
	CFMutableDictionaryRef query = NULL;
	CFMutableDataRef data = NULL;
	OSStatus status = loginKeychain(override, &keychain, &flags);
	if (status != errSecSuccess) {
		return status;
	}
	data = CFDataCreateMutable(kCFAllocatorDefault, 0);
	if (data == NULL) {
		status = errSecAllocate;
		goto done;
	}
	CFDataSetLength(data, (CFIndex)secretLength);
	if (CFDataGetLength(data) != (CFIndex)secretLength) {
		status = errSecAllocate;
		goto done;
	}
	memcpy(CFDataGetMutableBytePtr(data), secret, secretLength);
	query = addQuery(service, account, label, data, keychain);
	if (query == NULL) {
		status = errSecAllocate;
		goto done;
	}
	status = itemAdd(query, NULL);
	if (replace && status == errSecDuplicateItem) {
		CFRelease(query);
		query = searchQuery(service, account, keychain);
		CFMutableDictionaryRef update =
			CFDictionaryCreateMutable(kCFAllocatorDefault, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
		if (query != NULL && update != NULL) {
			CFDictionarySetValue(update, kSecValueData, data);
			status = SecItemUpdate(query, update);
		} else {
			status = errSecAllocate;
		}
		if (update != NULL) CFRelease(update);
	}
done:
	if (data != NULL) {
		if (CFDataGetLength(data) > 0) {
			memset_s(CFDataGetMutableBytePtr(data), (rsize_t)CFDataGetLength(data), 0, (rsize_t)CFDataGetLength(data));
		}
		CFRelease(data);
	}
	if (query != NULL) CFRelease(query);
	CFRelease(keychain);
	return status;
}

// keychainRead copies the secret of the item into out, as much as capacity holds, and sets length to the length that the item has.
static OSStatus keychainRead(const char *override, const char *service, const char *account, void *out, size_t capacity,
                             size_t *length) {
	SecKeychainRef keychain = NULL;
	SecKeychainStatus flags = 0;
	CFTypeRef result = NULL;
	*length = 0;
	OSStatus status = loginKeychain(override, &keychain, &flags);
	if (status != errSecSuccess) {
		return status;
	}
	CFMutableDictionaryRef query = readQuery(service, account, keychain);
	if (query == NULL) {
		status = errSecAllocate;
	} else {
		status = itemCopy(query, &result);
		if (status == errSecSuccess) {
			status = takeData(result, out, capacity, length);
		} else if (result != NULL) {
			CFRelease(result);
		}
		CFRelease(query);
	}
	CFRelease(keychain);
	return status;
}

// keychainRemove deletes the item of the service and the account, and no other.
static OSStatus keychainRemove(const char *override, const char *service, const char *account) {
	SecKeychainRef keychain = NULL;
	SecKeychainStatus flags = 0;
	OSStatus status = loginKeychain(override, &keychain, &flags);
	if (status != errSecSuccess) {
		return status;
	}
	CFMutableDictionaryRef query = removeQuery(service, account, keychain);
	if (query == NULL) {
		status = errSecAllocate;
	} else {
		status = itemDelete(query);
		CFRelease(query);
	}
	CFRelease(keychain);
	return status;
}

// What follows is for the tests of this package, which cannot use cgo themselves: it reports what the code above builds and does,
// with no keychain asked.

// describeName is how the tests spell the attribute that key names.
static const char *describeName(const void *key) {
	if (CFEqual(key, kSecClass)) return "class";
	if (CFEqual(key, kSecAttrService)) return "service";
	if (CFEqual(key, kSecAttrAccount)) return "account";
	if (CFEqual(key, kSecAttrSynchronizable)) return "synchronizable";
	if (CFEqual(key, kSecAttrLabel)) return "label";
	if (CFEqual(key, kSecValueData)) return "data";
	if (CFEqual(key, kSecUseKeychain)) return "keychain";
	if (CFEqual(key, kSecMatchSearchList)) return "searchList";
	if (CFEqual(key, kSecReturnData)) return "returnData";
	if (CFEqual(key, kSecMatchLimit)) return "limit";
	return "other";
}

// describeValue is how the tests spell value: a string as it is (but for the two constants that the tests name), a boolean as
// true or false, and data and a list by their length.
static void describeValue(const void *value, char *text, size_t size) {
	CFTypeID type = CFGetTypeID(value);
	if (type == CFStringGetTypeID()) {
		if (CFEqual(value, kSecClassGenericPassword)) {
			snprintf(text, size, "generic-password");
		} else if (CFEqual(value, kSecMatchLimitOne)) {
			snprintf(text, size, "one");
		} else if (!CFStringGetCString((CFStringRef)value, text, (CFIndex)size, kCFStringEncodingUTF8)) {
			snprintf(text, size, "?");
		}
	} else if (type == CFBooleanGetTypeID()) {
		snprintf(text, size, "%s", CFBooleanGetValue((CFBooleanRef)value) ? "true" : "false");
	} else if (type == CFDataGetTypeID()) {
		snprintf(text, size, "data(%ld)", (long)CFDataGetLength((CFDataRef)value));
	} else if (type == CFArrayGetTypeID()) {
		snprintf(text, size, "array(%ld)", (long)CFArrayGetCount((CFArrayRef)value));
	} else {
		snprintf(text, size, "object");
	}
}

// describeDictionary writes the attributes of a query, one to a line as name=value, and answers how many bytes it wrote, or -1.
static int describeDictionary(CFDictionaryRef dictionary, char *out, size_t capacity) {
	enum { maxAttributes = 16 };
	const void *keys[maxAttributes];
	const void *values[maxAttributes];
	CFIndex count = CFDictionaryGetCount(dictionary);
	size_t used = 0;
	if (count > maxAttributes || capacity == 0) {
		return -1;
	}
	CFDictionaryGetKeysAndValues(dictionary, keys, values);
	out[0] = '\0';
	for (CFIndex i = 0; i < count; i++) {
		char text[256];
		describeValue(values[i], text, sizeof text);
		int line = snprintf(out + used, capacity - used, "%s=%s\n", describeName(keys[i]), text);
		if (line < 0 || (size_t)line >= capacity - used) {
			return -1;
		}
		used += (size_t)line;
	}
	return (int)used;
}

// The recorders. noteCalls puts them in the place of the three calls into the keychain and of the read of its status: the keychain
// has the status flags that it is told (unlocked, unless a test says otherwise), and each call notes the query that it is given,
// and whether the keychain was allowed to prompt while it ran, and answers as it was told (a read that succeeds answers with 32
// bytes). noted holds the calls, one block for each, in order.
static char noted[4096];
static OSStatus notedAnswers[3];
static SecKeychainStatus notedFlagsValue;

static void note(const char *name, CFDictionaryRef query) {
	Boolean allowed = true;
	size_t used = strlen(noted);
	interactionAllowed(&allowed);
	int head = snprintf(noted + used, sizeof noted - used, "%s interaction=%s\n", name, allowed ? "allowed" : "refused");
	if (head < 0 || (size_t)head >= sizeof noted - used) {
		return;
	}
	used += (size_t)head;
	int body = describeDictionary(query, noted + used, sizeof noted - used);
	if (body < 0 || used + (size_t)body + 2 >= sizeof noted) {
		return;
	}
	used += (size_t)body;
	noted[used] = '\n';
	noted[used + 1] = '\0';
}

static OSStatus notedAdd(CFDictionaryRef query, CFTypeRef *result) {
	(void)result;
	note("add", query);
	return notedAnswers[0];
}

static OSStatus notedCopy(CFDictionaryRef query, CFTypeRef *result) {
	note("read", query);
	if (notedAnswers[1] == errSecSuccess) {
		const UInt8 key[32] = {1};
		*result = CFDataCreate(kCFAllocatorDefault, key, sizeof key);
	}
	return notedAnswers[1];
}

static OSStatus notedDelete(CFDictionaryRef query) {
	note("delete", query);
	return notedAnswers[2];
}

static OSStatus notedFlags(SecKeychainRef keychain, SecKeychainStatus *flags) {
	(void)keychain;
	*flags = notedFlagsValue;
	return errSecSuccess;
}

static void noteCalls(OSStatus add, OSStatus read, OSStatus remove, SecKeychainStatus flags) {
	noted[0] = '\0';
	notedAnswers[0] = add;
	notedAnswers[1] = read;
	notedAnswers[2] = remove;
	notedFlagsValue = flags;
	itemAdd = notedAdd;
	itemCopy = notedCopy;
	itemDelete = notedDelete;
	keychainFlags = notedFlags;
}

static void noteNoMore(void) {
	itemAdd = SecItemAdd;
	itemCopy = SecItemCopyMatching;
	itemDelete = SecItemDelete;
	keychainFlags = SecKeychainGetStatus;
}

static const char *notedCalls(void) { return noted; }

// takeDataProbe runs takeData over data (or over a string, when notData is set) that it holds one more reference to, and answers
// how many references the value has when takeData is done: one, if takeData gave back the one that it was handed.
static CFIndex takeDataProbe(const void *content, size_t size, int notData, void *out, size_t capacity, size_t *length,
                             OSStatus *status) {
	CFTypeRef value = NULL;
	*length = 0;
	if (notData) {
		value = CFStringCreateWithCString(kCFAllocatorDefault, "a string that is not data, and too long to be a tagged pointer", kCFStringEncodingUTF8);
	} else {
		value = CFDataCreate(kCFAllocatorDefault, (const UInt8 *)content, (CFIndex)size);
	}
	if (value == NULL) {
		*status = errSecAllocate;
		return -1;
	}
	CFRetain(value);
	*status = takeData(value, out, capacity, length);
	CFIndex references = CFGetRetainCount(value);
	CFRelease(value);
	return references;
}
*/
import "C"

import (
	"runtime"
	"strings"
	"unsafe"
)

// processGate is the gate that every custody of the process goes through: whether the keychain may wait for a person is a
// setting of the whole process in the operating system, so one gate serves them all.
var processGate = newGate() //nolint:gochecknoglobals // The setting that a call may not prompt is the process's, and so is the gate that keeps calls apart.

// ForProduction returns the key custody of a production instance on this platform: the login keychain of the user, when the
// marker is a production instance's. It does not touch the keychain: the first call that asks for a key does, and a build
// that cannot reach it answers as the keychain does.
func ForProduction(marker ProductionMarker) Custody {
	custody, err := newKeychain(systemKeychain{path: "", ui: nil, lock: nil}, marker, processGate)
	if err != nil {
		return Unavailable{}
	}
	return custody
}

// systemKeychain is the keychain of the operating system, through the SecItem calls of Security.framework.
type systemKeychain struct {
	// path is the keychain file to use in place of the login keychain. The tests of this package use it, to put a keychain of
	// their own, locked or not, where the login keychain is; the host never sets it.
	path string
	// ui is the process's setting of whether the keychain may wait for a person, which a call that may not prompt changes for its
	// length, and lock is the lock of the keychain file. nil is the operating system's for each; the tests of this package put
	// their own, to see what is done with them.
	ui   userInterface
	lock keychainLock
}

var _ keychainAPI = systemKeychain{path: "", ui: nil, lock: nil}

// userInterface is the process's setting of whether the keychain may wait for a person.
type userInterface interface {
	// allowed reports the setting, and the status of asking for it.
	allowed() (bool, int32)
	// allow changes the setting, and answers the status of the change.
	allow(allowed bool) int32
}

// systemInterface is the operating system's own setting.
type systemInterface struct{}

func (systemInterface) allowed() (bool, int32) {
	var allowed C.Boolean = 1
	status := C.interactionAllowed(&allowed)
	return allowed != 0, int32(status)
}

func (systemInterface) allow(allowed bool) int32 {
	var value C.Boolean
	if allowed {
		value = 1
	}
	return int32(C.allowInteraction(value))
}

// keychainLock is the lock of the keychain file that the system keychain uses.
type keychainLock interface {
	// locked says whether the keychain is locked, which asks nothing of a person, and the status of asking.
	locked() (bool, int32)
	// unlock unlocks the keychain, which shows the dialog that asks the user for its password, and answers the status of that.
	unlock() int32
}

// systemLock is the lock of the keychain file at path, or of the login keychain when path is empty, as the operating system has it.
type systemLock struct{ path string }

func (l systemLock) locked() (bool, int32) {
	path, freePath := cString(l.path)
	defer freePath()
	var locked C.int
	status := C.keychainLocked(path, &locked)
	return locked != 0, int32(status)
}

func (l systemLock) unlock() int32 {
	path, freePath := cString(l.path)
	defer freePath()
	return int32(C.keychainUnlock(path))
}

func (s systemKeychain) settings() userInterface {
	if s.ui != nil {
		return s.ui
	}
	return systemInterface{}
}

func (s systemKeychain) locks() keychainLock {
	if s.lock != nil {
		return s.lock
	}
	return systemLock{path: s.path}
}

// quietly makes call, with the keychain refusing to prompt for the length of it unless interactive, and puts the setting back as it
// was: an item that does not admit the program then answers errSecAuthFailed where it would have asked a person. A setting that
// cannot be made is a call that is not made, and the status of that is the answer: a call that may not prompt is never made with
// the keychain free to. The calls that read, change and restore the setting are made on one thread.
func quietly(ui userInterface, interactive bool, call func() int32) int32 {
	if interactive {
		return call()
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	previous, status := ui.allowed()
	if status != errSecSuccess {
		return status
	}
	if status = ui.allow(false); status != errSecSuccess {
		return status
	}
	defer ui.allow(previous)
	return call()
}

// guarded makes call, a call that asks the keychain for an item, once it has looked at the lock of the keychain, which is what
// keeps the unlock dialog to a person's own call.
//
// Refusing prompts for the length of a call (quietly) is not enough. Once the process has made a call that could prompt to a
// keychain, the keychain keeps what that call obtained to unlock it, and uses it when a later call asks it for an item while it is
// locked, whatever the setting is by then: the call shows the unlock dialog and waits for it. So a call that may not prompt does not
// ask a keychain that is locked for anything: it answers errSecInteractionNotAllowed at once, which classify takes for ErrLocked,
// and makes no call into the keychain. A call that may prompt unlocks a keychain that is locked first, which shows the dialog and
// is what the user's own action is for, and makes its call once the keychain is unlocked; the user who cancels it is
// errSecUserCanceled.
//
// What is left is the interval between the look at the lock and the call. A keychain that locks in it is asked for the item with
// prompts refused. In a process that has made no call that could prompt to that keychain, that answers errSecAuthFailed at once. In
// one that has, the keychain can still show its unlock dialog, and the call waits for it: that is one call (the gate lets one into
// the keychain at a time, and the rest wait outside for their own contexts), its caller is let go when its context ends, and the
// dialog is the user's own for their own keychain, which they unlock, or cancel and so answer errSecUserCanceled.
func (s systemKeychain) guarded(interactive bool, call func() int32) int32 {
	lock := s.locks()
	locked, status := lock.locked()
	if status != errSecSuccess {
		return status
	}
	if locked {
		if !interactive {
			return errSecInteractionNotAllowed
		}
		if status = lock.unlock(); status != errSecSuccess {
			return status
		}
	}
	return quietly(s.settings(), interactive, call)
}

// cString returns a C copy of s, and what frees it.
func cString(s string) (*C.char, func()) {
	copied := C.CString(s)
	return copied, func() { C.free(unsafe.Pointer(copied)) }
}

func (s systemKeychain) add(item keychainItem, secret []byte, interactive bool) int32 {
	return s.write(item, secret, interactive, false)
}

func (s systemKeychain) write(item keychainItem, secret []byte, interactive, replace bool) int32 {
	if len(secret) == 0 {
		return int32(C.errSecParam)
	}
	path, freePath := cString(s.path)
	defer freePath()
	service, freeService := cString(item.service)
	defer freeService()
	account, freeAccount := cString(item.account)
	defer freeAccount()
	label, freeLabel := cString(item.label)
	defer freeLabel()
	var update C.Boolean
	if replace {
		update = 1
	}
	return s.guarded(interactive, func() int32 {
		return int32(C.keychainAdd(path, service, account, label, unsafe.Pointer(&secret[0]), C.size_t(len(secret)), update))
	})
}

func (s systemKeychain) read(item keychainItem, buffer []byte, interactive bool) (int, int32) {
	if len(buffer) == 0 {
		return 0, int32(C.errSecParam)
	}
	path, freePath := cString(s.path)
	defer freePath()
	service, freeService := cString(item.service)
	defer freeService()
	account, freeAccount := cString(item.account)
	defer freeAccount()
	var length C.size_t
	status := s.guarded(interactive, func() int32 {
		return int32(C.keychainRead(path, service, account, unsafe.Pointer(&buffer[0]), C.size_t(len(buffer)), &length))
	})
	return int(length), status
}

func (s systemKeychain) remove(item keychainItem, interactive bool) int32 {
	path, freePath := cString(s.path)
	defer freePath()
	service, freeService := cString(item.service)
	defer freeService()
	account, freeAccount := cString(item.account)
	defer freeAccount()
	return s.guarded(interactive, func() int32 {
		return int32(C.keychainRemove(path, service, account))
	})
}

// The functions that follow are for the tests of this package, which cannot use cgo themselves: they report what the C code of
// this file builds and does, with no keychain asked.

// itemCall is one call that the system keychain made into the keychain, as recordItemCalls notes it.
type itemCall struct {
	// name is the call (add, read or delete), and interaction whether the keychain was allowed to prompt while it ran (allowed or
	// refused).
	name        string
	interaction string
	// attributes are the attributes of the query that it was given, by name.
	attributes map[string]string
}

// unlockedStatusFlags are the status flags of a keychain that is unlocked and may be read and written: kSecUnlockStateStatus (1),
// kSecReadPermStatus (2) and kSecWritePermStatus (4).
const unlockedStatusFlags uint32 = 7

// recordItemCalls runs run with the calls into the keychain, and the read of its status, replaced by ones that ask no keychain:
// the keychain is unlocked, and each call notes the query it is given and answers as told (a read that succeeds answers with 32
// bytes). It returns the calls that were made, in order.
func recordItemCalls(add, read, remove int32, run func()) []itemCall {
	return recordItemCallsOver(unlockedStatusFlags, add, read, remove, run)
}

// recordItemCallsOver is recordItemCalls over a keychain whose status flags are flags.
func recordItemCallsOver(flags uint32, add, read, remove int32, run func()) []itemCall {
	C.noteCalls(C.OSStatus(add), C.OSStatus(read), C.OSStatus(remove), C.SecKeychainStatus(flags))
	defer C.noteNoMore()
	run()
	var calls []itemCall
	noted := strings.TrimSpace(C.GoString(C.notedCalls()))
	if noted == "" {
		return nil
	}
	for _, block := range strings.Split(noted, "\n\n") {
		lines := strings.Split(block, "\n")
		name, interaction, _ := strings.Cut(lines[0], " ")
		attributes := make(map[string]string)
		for _, line := range lines[1:] {
			key, value, _ := strings.Cut(line, "=")
			attributes[key] = value
		}
		calls = append(calls, itemCall{name: name, interaction: strings.TrimPrefix(interaction, "interaction="), attributes: attributes})
	}
	return calls
}

// takenData is what takeData did with a value that it was handed.
type takenData struct {
	// copied is what it copied into the buffer that it was given, and length the length that the data has.
	copied []byte
	length int
	// status is what it answered, and references how many references the value has afterwards.
	status     int32
	references int
}

// takeDataOf runs takeData over data of the content, or over something that is not data, with a buffer of the capacity.
func takeDataOf(content []byte, capacity int, notData bool) takenData {
	buffer := make([]byte, capacity)
	var length C.size_t
	var status C.OSStatus
	var text C.int
	if notData {
		text = 1
	}
	references := C.takeDataProbe(unsafe.Pointer(&content[0]), C.size_t(len(content)), text, unsafe.Pointer(&buffer[0]), C.size_t(len(buffer)), //nolint:gosec // G103: Go memory that C reads and fills for the length of the call and keeps no hold of.
		&length, &status)
	return takenData{copied: buffer[:min(int(length), capacity)], length: int(length), status: int32(status), references: int(references)}
}
