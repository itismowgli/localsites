//go:build darwin

package api

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <libproc.h>
#include <sys/proc_info.h>
#include <Security/Security.h>

#ifndef LOCAL_PEERPID
#define LOCAL_PEERPID 0x002
#endif

static int lsPeerPID(int fd) {
	pid_t pid = 0;
	socklen_t len = sizeof(pid);
	if (getsockopt(fd, 0, LOCAL_PEERPID, &pid, &len) != 0) return -1;
	return (int)pid;
}

static int lsProc(int pid, char *path, int plen) {
	struct proc_bsdinfo bi;
	if (proc_pidpath(pid, path, plen) <= 0) return -1;
	if (proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &bi, sizeof(bi)) != (int)sizeof(bi)) return -1;
	return (int)bi.pbi_ppid;
}

static void lsCopy(CFStringRef s, char *out, int n) {
	out[0] = 0;
	if (s && CFGetTypeID(s) == CFStringGetTypeID()) CFStringGetCString(s, out, n, kCFStringEncodingUTF8);
}

// lsSign: 1 when the app or program at path has a valid signature that names a developer team.
static int lsSign(const char *path, char *team, char *ident, char *name, int n) {
	team[0] = ident[0] = name[0] = 0;
	CFURLRef url = CFURLCreateFromFileSystemRepresentation(NULL, (const UInt8 *)path, strlen(path), true);
	if (!url) return 0;
	CFBundleRef b = CFBundleCreate(NULL, url);
	if (b) {
		CFStringRef v = CFBundleGetValueForInfoDictionaryKey(b, CFSTR("CFBundleDisplayName"));
		if (!v) v = CFBundleGetValueForInfoDictionaryKey(b, CFSTR("CFBundleName"));
		lsCopy(v, name, n);
		CFRelease(b);
	}
	int ok = 0;
	SecStaticCodeRef st = NULL;
	if (SecStaticCodeCreateWithPath(url, kSecCSDefaultFlags, &st) == errSecSuccess) {
		if (SecStaticCodeCheckValidity(st, kSecCSDefaultFlags, NULL) == errSecSuccess) {
			CFDictionaryRef info = NULL;
			if (SecCodeCopySigningInformation(st, kSecCSSigningInformation, &info) == errSecSuccess) {
				lsCopy(CFDictionaryGetValue(info, kSecCodeInfoTeamIdentifier), team, n);
				lsCopy(CFDictionaryGetValue(info, kSecCodeInfoIdentifier), ident, n);
				ok = team[0] != 0 && ident[0] != 0;
				CFRelease(info);
			}
		}
		CFRelease(st);
	}
	CFRelease(url);
	return ok;
}
*/
import "C"

import (
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"
)

const gateOS = true

const askInApp = true

const provenCLIOnly = false

const terminalAnswers = false

var installedPrograms []string // the CLI is a link to the app, so the app's own file covers both

func peerPID(c net.Conn) (int, error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0, errors.New("not a unix socket")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, err
	}
	pid := -1
	if err := raw.Control(func(fd uintptr) { pid = int(C.lsPeerPID(C.int(fd))) }); err != nil {
		return 0, err
	}
	if pid <= 0 {
		return 0, errors.New("no peer pid")
	}
	return pid, nil
}

func procInfo(pid int) (string, int, error) {
	buf := make([]byte, 4096) // PROC_PIDPATHINFO_MAXSIZE
	ppid := int(C.lsProc(C.int(pid), (*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf))))
	if ppid < 0 {
		return "", 0, errors.New("process not found")
	}
	return C.GoString((*C.char)(unsafe.Pointer(&buf[0]))), ppid, nil
}

var (
	callerCache   = map[string]cachedCaller{}
	callerCacheMu sync.Mutex
)

type cachedCaller struct {
	c  Caller
	at time.Time
}

// programCaller checks the signature (slow for big apps, so the answer is kept for a minute).
func programCaller(path string) Caller {
	callerCacheMu.Lock()
	cc, ok := callerCache[path]
	callerCacheMu.Unlock()
	if ok && time.Since(cc.at) < time.Minute {
		return cc.c
	}
	var team, ident, name [256]C.char
	cp := C.CString(path)
	defer C.free(unsafe.Pointer(cp))
	valid := C.lsSign(cp, &team[0], &ident[0], &name[0], 256) == 1
	c := Caller{ID: "path:" + path, Name: C.GoString(&name[0]), Path: path}
	if c.Name == "" {
		c.Name = strings.TrimSuffix(filepath.Base(path), ".app")
	}
	if valid {
		c.Team = C.GoString(&team[0])
		c.ID, c.Verified = "mac:"+c.Team+":"+C.GoString(&ident[0]), true
	}
	callerCacheMu.Lock()
	callerCache[path] = cachedCaller{c, time.Now()}
	callerCacheMu.Unlock()
	return c
}
