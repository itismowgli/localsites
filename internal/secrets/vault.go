package secrets

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// vault keeps every password in one file, encrypted with AES-256-GCM under a key held elsewhere (the
// keychain). File layout: "LSV" | version byte | 12-byte nonce | ciphertext of a JSON map. The header is
// authenticated too. A file that can't be opened is an error, never an empty store.
type vault struct {
	file string
	aead cipher.AEAD
	mu   sync.Mutex // in-process; fileLock covers other processes where it is implemented
}

var vaultMagic = []byte{'L', 'S', 'V', 1}

const vaultHeader = 4

func NewVault(file string, key []byte) (Store, error) {
	if len(key) != 32 {
		return nil, errors.New("vault: key must be 32 bytes")
	}
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(b)
	if err != nil {
		return nil, err
	}
	return &vault{file: file, aead: g}, nil
}

// load returns the stored map; a missing file is an empty map, anything else unreadable is an error.
func (v *vault) load() (map[string]string, error) {
	raw, err := os.ReadFile(v.file)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("vault: %w", err)
	}
	n := v.aead.NonceSize()
	if len(raw) < vaultHeader+n+v.aead.Overhead() || !bytes.Equal(raw[:vaultHeader], vaultMagic) {
		return nil, errors.New("vault: file is damaged or not a LocalSites vault")
	}
	plain, err := v.aead.Open(nil, raw[vaultHeader:vaultHeader+n], raw[vaultHeader+n:], raw[:vaultHeader])
	if err != nil {
		return nil, errors.New("vault: can't open (wrong key, or the file was changed)")
	}
	defer clear(plain)
	m := map[string]string{}
	if err := json.Unmarshal(plain, &m); err != nil {
		return nil, errors.New("vault: contents are damaged")
	}
	return m, nil
}

func (v *vault) save(m map[string]string) error {
	plain, err := json.Marshal(m)
	if err != nil {
		return err
	}
	defer clear(plain)
	nonce := make([]byte, v.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	out := append(append([]byte{}, vaultMagic...), nonce...)
	out = v.aead.Seal(out, nonce, plain, vaultMagic)
	f, err := os.CreateTemp(filepath.Dir(v.file), ".passwords-*.tmp") // CreateTemp makes it 0600
	if err != nil {
		return err
	}
	_, werr := f.Write(out)
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(f.Name(), v.file)
	}
	if werr != nil {
		os.Remove(f.Name())
	}
	return werr
}

// do runs fn under both locks; fn's map is saved when write is true.
func (v *vault) do(write bool, fn func(map[string]string) error) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	dir := filepath.Dir(v.file)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	unlock, err := fileLock(dir)()
	if err != nil {
		return err
	}
	defer unlock()
	m, err := v.load()
	if err != nil {
		return err
	}
	if err := fn(m); err != nil {
		return err
	}
	if write {
		return v.save(m)
	}
	return nil
}

func (v *vault) Get(key string) (s string, err error) {
	if err := checkKey(key); err != nil {
		return "", err
	}
	err = v.do(false, func(m map[string]string) error {
		val, ok := m[key]
		if !ok {
			return ErrNotFound
		}
		s = val
		return nil
	})
	return s, err
}

func (v *vault) Set(key, value string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	return v.do(true, func(m map[string]string) error { m[key] = value; return nil })
}

func (v *vault) Delete(key string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	return v.do(true, func(m map[string]string) error { delete(m, key); return nil })
}
