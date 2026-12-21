//go:build windows

package secrets

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows Credential Manager (generic credentials, kept for this Windows user by DPAPI). Items are named
// "LocalSites/<key>".

const (
	credTypeGeneric         = 1
	credPersistLocalMachine = 2
	maxCredBlob             = 2560 // CRED_MAX_CREDENTIAL_BLOB_SIZE
)

var (
	advapi        = windows.NewLazySystemDLL("advapi32.dll")
	procCredWrite = advapi.NewProc("CredWriteW")
	procCredRead  = advapi.NewProc("CredReadW")
	procCredDel   = advapi.NewProc("CredDeleteW")
	procCredFree  = advapi.NewProc("CredFree")
)

// credential is CREDENTIALW.
type credential struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        windows.Filetime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

type credStore struct{}

func credTarget(key string) (*uint16, error) {
	if !keyRe.MatchString(key) {
		return nil, fmt.Errorf("invalid secret name %q", key)
	}
	return windows.UTF16PtrFromString(service + "/" + key)
}

func (credStore) Get(key string) (string, error) {
	target, err := credTarget(key)
	if err != nil {
		return "", err
	}
	var p *credential
	r, _, e := procCredRead.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0, uintptr(unsafe.Pointer(&p)))
	if r == 0 {
		if errors.Is(e, windows.ERROR_NOT_FOUND) {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("credential manager: couldn't read %s (%v)", key, e)
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(p)))
	if p.CredentialBlobSize == 0 {
		return "", nil
	}
	return string(unsafe.Slice(p.CredentialBlob, p.CredentialBlobSize)), nil
}

func (credStore) Set(key, value string) error {
	target, err := credTarget(key)
	if err != nil {
		return err
	}
	if len(value) > maxCredBlob {
		return fmt.Errorf("credential manager: a secret can be at most %d bytes", maxCredBlob)
	}
	user, _ := windows.UTF16PtrFromString(service)
	blob := []byte(value)
	defer clear(blob)
	c := credential{Type: credTypeGeneric, TargetName: target, Persist: credPersistLocalMachine, UserName: user, CredentialBlobSize: uint32(len(blob))}
	if len(blob) > 0 {
		c.CredentialBlob = &blob[0]
	}
	if r, _, e := procCredWrite.Call(uintptr(unsafe.Pointer(&c)), 0); r == 0 {
		return fmt.Errorf("credential manager: couldn't write %s (%v)", key, e)
	}
	return nil
}

func (credStore) Delete(key string) error {
	target, err := credTarget(key)
	if err != nil {
		return err
	}
	if r, _, e := procCredDel.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0); r == 0 && !errors.Is(e, windows.ERROR_NOT_FOUND) {
		return fmt.Errorf("credential manager: couldn't delete %s (%v)", key, e)
	}
	return nil
}

// newWinStore is linuxStore's logic (keyring when it works, owner-only file otherwise, secrets move over
// on first read) with Credential Manager as the keyring.
func newWinStore(file *fileStore) Store {
	return &linuxStore{file: file, ssOpen: func() (Store, error) { return credStore{}, nil }}
}
