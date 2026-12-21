//go:build darwin && cgo

package codesign

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <sys/socket.h>
#include <sys/un.h>
#include <string.h>
#include <stdlib.h>
#include <bsm/libbsm.h>
#include <Security/Security.h>

#ifndef LOCAL_PEERTOKEN
#define LOCAL_PEERTOKEN 0x006
#endif

typedef struct { char cdhash[128]; char path[1024]; char ident[256]; int matches; } lsInfo;

static SecRequirementRef lsSelfReq = NULL; // our designated requirement, when signed with a certificate

static void lsInitSelf(void) {
	SecCodeRef self = NULL;
	SecStaticCodeRef st = NULL;
	SecRequirementRef req = NULL;
	CFStringRef text = NULL;
	if (SecCodeCopySelf(kSecCSDefaultFlags, &self) != errSecSuccess) return;
	if (SecCodeCopyStaticCode(self, kSecCSDefaultFlags, &st) == errSecSuccess &&
	    SecCodeCopyDesignatedRequirement(st, kSecCSDefaultFlags, &req) == errSecSuccess &&
	    SecRequirementCopyString(req, kSecCSDefaultFlags, &text) == errSecSuccess) {
		CFRange r = CFStringFind(text, CFSTR("certificate leaf"), 0);
		if (r.location != kCFNotFound) { lsSelfReq = req; req = NULL; }
	}
	if (text) CFRelease(text);
	if (req) CFRelease(req);
	if (st) CFRelease(st);
	CFRelease(self);
}

// lsFill reads cdhash, identifier and path of a code object (dynamic or static) into o.
static int lsFill(SecStaticCodeRef code, SecStaticCodeRef pathOf, lsInfo *o) {
	CFDictionaryRef d = NULL;
	if (SecCodeCopySigningInformation(code, kSecCSSigningInformation, &d) != errSecSuccess) return 0;
	int ok = 0;
	CFDataRef uniq = CFDictionaryGetValue(d, kSecCodeInfoUnique);
	CFStringRef id = CFDictionaryGetValue(d, kSecCodeInfoIdentifier);
	if (uniq && CFDataGetLength(uniq) > 0 && CFDataGetLength(uniq) <= 64) {
		const UInt8 *b = CFDataGetBytePtr(uniq);
		for (CFIndex i = 0; i < CFDataGetLength(uniq); i++) sprintf(o->cdhash + 2*i, "%02x", b[i]);
		ok = 1;
	}
	if (id) CFStringGetCString(id, o->ident, sizeof(o->ident), kCFStringEncodingUTF8);
	CFRelease(d);
	CFURLRef url = NULL;
	if (ok && SecCodeCopyPath(pathOf, kSecCSDefaultFlags, &url) == errSecSuccess) {
		CFURLGetFileSystemRepresentation(url, true, (UInt8 *)o->path, sizeof(o->path));
		CFRelease(url);
	}
	return ok;
}

// lsPeer: 0 on success. Fails when the peer's signature isn't strictly valid.
static int lsPeer(int fd, lsInfo *o) {
	memset(o, 0, sizeof(*o));
	audit_token_t tok;
	socklen_t len = sizeof(tok);
	if (getsockopt(fd, SOL_LOCAL, LOCAL_PEERTOKEN, &tok, &len) != 0) return 1;
	CFDataRef data = CFDataCreate(NULL, (const UInt8 *)&tok, sizeof(tok));
	const void *keys[] = { kSecGuestAttributeAudit };
	const void *vals[] = { data };
	CFDictionaryRef attrs = CFDictionaryCreate(NULL, keys, vals, 1, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	SecCodeRef code = NULL;
	int rc = 2;
	if (SecCodeCopyGuestWithAttributes(NULL, attrs, kSecCSDefaultFlags, &code) == errSecSuccess) {
		rc = 3;
		if (SecCodeCheckValidity(code, kSecCSStrictValidate, NULL) == errSecSuccess) {
			SecStaticCodeRef st = NULL;
			rc = 4;
			if (SecCodeCopyStaticCode(code, kSecCSDefaultFlags, &st) == errSecSuccess) {
				rc = lsFill((SecStaticCodeRef)code, st, o) ? 0 : 5;
				if (rc == 0 && lsSelfReq) o->matches = SecCodeCheckValidity(code, kSecCSStrictValidate, lsSelfReq) == errSecSuccess;
				CFRelease(st);
			}
		}
		CFRelease(code);
	}
	CFRelease(attrs);
	CFRelease(data);
	return rc;
}

// lsBundle: 0 on success. Fails when the folder's signature isn't valid (strict, all parts, all architectures).
static int lsBundle(const char *path, lsInfo *o) {
	memset(o, 0, sizeof(*o));
	CFURLRef url = CFURLCreateFromFileSystemRepresentation(NULL, (const UInt8 *)path, strlen(path), true);
	SecStaticCodeRef st = NULL;
	int rc = 1;
	if (SecStaticCodeCreateWithPath(url, kSecCSDefaultFlags, &st) == errSecSuccess) {
		SecCSFlags f = kSecCSStrictValidate | kSecCSCheckAllArchitectures | kSecCSCheckNestedCode;
		rc = 2;
		if (SecStaticCodeCheckValidity(st, f, NULL) == errSecSuccess) {
			rc = lsFill(st, st, o) ? 0 : 3;
			if (rc == 0 && lsSelfReq) o->matches = SecStaticCodeCheckValidity(st, f, lsSelfReq) == errSecSuccess;
		}
		CFRelease(st);
	}
	CFRelease(url);
	return rc;
}
*/
import "C"

import (
	"errors"
	"fmt"
	"net"
	"sync"
	"unsafe"
)

var once sync.Once

func info(o *C.lsInfo) Info {
	return Info{CDHash: C.GoString(&o.cdhash[0]), Path: C.GoString(&o.path[0]), Identifier: C.GoString(&o.ident[0]), MatchesUs: o.matches == 1}
}

// Peer checks the program on the other end of the unix connection c by the kernel's audit token for it.
// Unsigned programs, or ones whose signature isn't strictly valid, are an error.
func Peer(c net.Conn) (Info, error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return Info{}, errors.New("not a unix connection")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return Info{}, err
	}
	once.Do(func() { C.lsInitSelf() })
	var o C.lsInfo
	rc := C.int(-1)
	if err := raw.Control(func(fd uintptr) { rc = C.lsPeer(C.int(fd), &o) }); err != nil {
		return Info{}, err
	}
	if rc != 0 {
		return Info{}, fmt.Errorf("the other program isn't validly signed (step %d)", int(rc))
	}
	return info(&o), nil
}

// Bundle checks the signature of the app folder at path without running it.
func Bundle(path string) (Info, error) {
	once.Do(func() { C.lsInitSelf() })
	p := C.CString(path)
	defer C.free(unsafe.Pointer(p))
	var o C.lsInfo
	if rc := C.lsBundle(p, &o); rc != 0 {
		return Info{}, fmt.Errorf("%s isn't validly signed (step %d)", path, int(rc))
	}
	return info(&o), nil
}
