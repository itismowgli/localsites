//go:build darwin && cgo

package secrets

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <stdlib.h>
#include <Security/Security.h>
#pragma clang diagnostic ignored "-Wdeprecated-declarations"

// lsFixedCert: 1 when this program is signed with a certificate (its designated requirement names a
// certificate), 0 when ad hoc or unsigned. Ad hoc builds change identity on every build, so items made by
// one would be refused to the next.
static int lsFixedCert(void) {
	SecCodeRef self = NULL;
	SecStaticCodeRef st = NULL;
	SecRequirementRef req = NULL;
	CFStringRef text = NULL;
	int ok = 0;
	if (SecCodeCopySelf(kSecCSDefaultFlags, &self) != errSecSuccess) return 0;
	if (SecCodeCopyStaticCode(self, kSecCSDefaultFlags, &st) == errSecSuccess &&
	    SecCodeCopyDesignatedRequirement(st, kSecCSDefaultFlags, &req) == errSecSuccess &&
	    SecRequirementCopyString(req, kSecCSDefaultFlags, &text) == errSecSuccess) {
		ok = CFStringFind(text, CFSTR("certificate leaf"), 0).location != kCFNotFound;
	}
	if (text) CFRelease(text);
	if (req) CFRelease(req);
	if (st) CFRelease(st);
	CFRelease(self);
	return ok;
}

// A prompt would hang the background service and surprise the CLI: turn every one into an error.
// The setting is process-wide.
static void lsNoPrompt(void) { SecKeychainSetUserInteractionAllowed(false); }
static void lsPrompt(void) { SecKeychainSetUserInteractionAllowed(true); }

// path "" means the default (login) keychain; only tests pass a file.
static OSStatus lsOpen(const char *path, SecKeychainRef *kc) {
	*kc = NULL;
	return (path && *path) ? SecKeychainOpen(path, kc) : errSecSuccess;
}

static OSStatus lsGet(const char *path, const char *svc, const char *acct, void **data, UInt32 *n, SecKeychainItemRef *item) {
	SecKeychainRef kc; OSStatus s = lsOpen(path, &kc);
	if (s) return s;
	s = SecKeychainFindGenericPassword(kc, (UInt32)strlen(svc), svc, (UInt32)strlen(acct), acct, n, data, item);
	if (kc) CFRelease(kc);
	return s;
}

static OSStatus lsAdd(const char *path, const char *svc, const char *acct, const void *pw, UInt32 n) {
	SecKeychainRef kc; OSStatus s = lsOpen(path, &kc);
	if (s) return s;
	s = SecKeychainAddGenericPassword(kc, (UInt32)strlen(svc), svc, (UInt32)strlen(acct), acct, n, pw, NULL);
	if (kc) CFRelease(kc);
	return s;
}

static OSStatus lsSet(const char *path, const char *svc, const char *acct, const void *pw, UInt32 n) {
	OSStatus s = lsAdd(path, svc, acct, pw, n);
	if (s != errSecDuplicateItem) return s;
	SecKeychainItemRef item = NULL;
	s = lsGet(path, svc, acct, NULL, NULL, &item);
	if (s) return s;
	s = SecKeychainItemModifyAttributesAndData(item, NULL, n, pw);
	CFRelease(item);
	return s;
}

static OSStatus lsDelete(const char *path, const char *svc, const char *acct) {
	SecKeychainItemRef item = NULL;
	OSStatus s = lsGet(path, svc, acct, NULL, NULL, &item);
	if (s) return s;
	s = SecKeychainItemDelete(item);
	CFRelease(item);
	return s;
}

// lsNames returns the account names saved under svc, one per line (caller frees). Asks for attributes only.
static OSStatus lsNames(const char *path, const char *svc, char **out) {
	*out = NULL;
	SecKeychainRef kc; OSStatus s = lsOpen(path, &kc);
	if (s) return s;
	CFMutableDictionaryRef q = CFDictionaryCreateMutable(NULL, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	CFStringRef service = CFStringCreateWithCString(NULL, svc, kCFStringEncodingUTF8);
	CFDictionarySetValue(q, kSecClass, kSecClassGenericPassword);
	CFDictionarySetValue(q, kSecAttrService, service);
	CFDictionarySetValue(q, kSecMatchLimit, kSecMatchLimitAll);
	CFDictionarySetValue(q, kSecReturnAttributes, kCFBooleanTrue);
	if (kc) {
		CFArrayRef list = CFArrayCreate(NULL, (const void **)&kc, 1, &kCFTypeArrayCallBacks);
		CFDictionarySetValue(q, kSecMatchSearchList, list);
		CFRelease(list);
	}
	CFArrayRef found = NULL;
	s = SecItemCopyMatching(q, (CFTypeRef *)&found);
	if (s == errSecSuccess) {
		CFMutableStringRef names = CFStringCreateMutable(NULL, 0);
		for (CFIndex i = 0; i < CFArrayGetCount(found); i++) {
			CFStringRef a = CFDictionaryGetValue(CFArrayGetValueAtIndex(found, i), kSecAttrAccount);
			if (a) { CFStringAppend(names, a); CFStringAppend(names, CFSTR("\n")); }
		}
		CFIndex n = CFStringGetMaximumSizeForEncoding(CFStringGetLength(names), kCFStringEncodingUTF8) + 1;
		*out = malloc(n);
		if (!*out || !CFStringGetCString(names, *out, n, kCFStringEncodingUTF8)) { free(*out); *out = NULL; s = errSecAllocate; }
		CFRelease(names);
	}
	if (found) CFRelease(found);
	CFRelease(service); CFRelease(q);
	if (kc) CFRelease(kc);
	return s;
}
*/
import "C"

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// nativeKC stores passwords by calling the Security framework directly. The items it makes can be read
// only by the program that made them (no ACL entry for /usr/bin/security or anything else), and by later
// versions of it when they are signed with the same certificate.
type nativeKC struct{ path string }

func newNative() nativeBackend {
	C.lsNoPrompt()
	return nativeKC{}
}

// withPrompts lets macOS ask the person during fn (the app only, after it has explained why).
func withPrompts(fn func()) {
	C.lsPrompt()
	defer C.lsNoPrompt()
	fn()
}

func selfTrusted() bool { return C.lsFixedCert() == 1 }

const (
	errSecItemNotFound      = -25300
	errSecDuplicateItem     = -25299
	errSecAuthFailed        = -25293
	errSecInteractionNotAll = -25308
	errSecUserCanceled      = -128
)

// statusError describes a Security status without ever containing a secret.
func statusError(what string, st C.OSStatus) error {
	if st == errSecUserCanceled {
		return fmt.Errorf("keychain: couldn't %s: %w", what, ErrAskDenied)
	}
	var why string
	switch st {
	case errSecAuthFailed:
		why = "the keychain refused access to this item"
	case errSecInteractionNotAll:
		why = "the keychain is locked (unlock the login keychain in Keychain Access) or would need to ask you"
	default:
		why = "the keychain failed"
	}
	return fmt.Errorf("keychain: couldn't %s: %s (status %d)", what, why, int(st))
}

func (k nativeKC) args(key string) (path, svc, acct *C.char) {
	return C.CString(k.path), C.CString(nativeService), C.CString(key)
}

func free(p ...*C.char) {
	for _, c := range p {
		C.free(unsafe.Pointer(c))
	}
}

func (k nativeKC) Get(key string) (string, error) {
	p, s, a := k.args(key)
	defer free(p, s, a)
	var data unsafe.Pointer
	var n C.UInt32
	st := C.lsGet(p, s, a, &data, &n, nil)
	if st == errSecItemNotFound {
		return "", ErrNotFound
	}
	if st != 0 {
		return "", statusError("read "+key, st)
	}
	defer C.SecKeychainItemFreeContent(nil, data)
	return string(C.GoBytes(data, C.int(n))), nil
}

func (k nativeKC) put(key, value string, fn func(p, s, a *C.char, pw unsafe.Pointer, n C.UInt32) C.OSStatus) error {
	p, s, a := k.args(key)
	defer free(p, s, a)
	pw := C.CBytes([]byte(value))
	defer C.free(pw)
	st := fn(p, s, a, pw, C.UInt32(len(value)))
	if st == errSecDuplicateItem {
		return ErrExists
	}
	if st != 0 {
		return statusError("save "+key, st)
	}
	return nil
}

func (k nativeKC) Add(key, value string) error {
	return k.put(key, value, func(p, s, a *C.char, pw unsafe.Pointer, n C.UInt32) C.OSStatus { return C.lsAdd(p, s, a, pw, n) })
}

func (k nativeKC) Set(key, value string) error {
	return k.put(key, value, func(p, s, a *C.char, pw unsafe.Pointer, n C.UInt32) C.OSStatus { return C.lsSet(p, s, a, pw, n) })
}

func (k nativeKC) Delete(key string) error {
	p, s, a := k.args(key)
	defer free(p, s, a)
	if st := C.lsDelete(p, s, a); st != 0 && st != errSecItemNotFound {
		return statusError("delete "+key, st)
	}
	return nil
}

// Names lists the saved items, without their values.
func (k nativeKC) Names() ([]string, error) {
	p, s := C.CString(k.path), C.CString(nativeService)
	defer free(p, s)
	var out *C.char
	st := C.lsNames(p, s, &out)
	if st == errSecItemNotFound {
		return nil, nil
	}
	if st != 0 {
		return nil, statusError("list the saved passwords", st)
	}
	defer free(out)
	return strings.Fields(C.GoString(out)), nil
}

// fileLock serialises the app, the service and the CLI while they move or change items. flock goes away
// with the process, so a crash can't leave it held.
func fileLock(dir string) func() (func(), error) {
	return func() (func(), error) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(filepath.Join(dir, "secrets.lock"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			f.Close()
			return nil, err
		}
		return func() { f.Close() }, nil // closing releases the lock
	}
}
