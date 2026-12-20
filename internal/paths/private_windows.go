package paths

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// private makes dir, or closes it when it is already there: only this user and Windows itself can open it and
// what is in it. File modes such as 0700 do nothing on Windows.
func private(dir string) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	me := user.User.Sid
	want, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;" + me.String() + ")")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: want} // private from its first moment
	sa.Length = uint32(unsafe.Sizeof(sa))
	if err := windows.CreateDirectory(name, &sa); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return &os.PathError{Op: "mkdir", Path: dir, Err: err}
	}
	const parts = windows.OWNER_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION
	closed := func() (bool, error) {
		sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, parts)
		if err != nil {
			return false, err
		}
		if sd == nil { // a drive without access rules, such as a USB stick
			return false, nil
		}
		owner, _, err := sd.Owner()
		if err != nil {
			return false, err
		}
		// an administrator's folders can belong to the administrators; anyone else could open it again at any time
		if owner == nil || !owner.Equals(me) && !owner.IsWellKnown(windows.WinBuiltinAdministratorsSid) && !owner.IsWellKnown(windows.WinLocalSystemSid) {
			return false, fmt.Errorf("%s belongs to another user of this computer, so LocalSites won't keep your data there", dir)
		}
		ctl, _, err := sd.Control()
		return err == nil && ctl&windows.SE_DACL_PROTECTED != 0 && rules(sd) == rules(want), err
	}
	ok, err := closed()
	if err != nil || ok {
		return err
	}
	acl, _, err := want.DACL()
	if err != nil {
		return err
	}
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		return fmt.Errorf("couldn't keep other users out of %s: %w", dir, err)
	}
	if ok, err = closed(); err == nil && !ok {
		err = fmt.Errorf("couldn't keep other users out of %s: its drive may not support that", dir)
	}
	return err
}

// rules is who may open it, as text: "(A;OICI;FA;;;SY)(A;OICI;FA;;;S-1-5-21-…)".
func rules(sd *windows.SECURITY_DESCRIPTOR) string {
	s := sd.String()
	if i := strings.Index(s, "D:"); i >= 0 {
		s = s[i:]
	}
	if i := strings.Index(s, "("); i >= 0 {
		return s[i:]
	}
	return ""
}
