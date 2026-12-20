package services

import (
	"crypto/tls"
	"encoding/pem"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/localsites/localsites/internal/ca"
)

// The root password only goes to our own MySQL, not to whoever listens on its port.
func TestMySQLOnlyOurs(t *testing.T) {
	s := httptest.NewTLSServer(nil)
	defer s.Close()
	m := MySQL{DataDir: t.TempDir()}
	dial := func() error {
		c, err := tls.Dial("tcp", s.Listener.Addr().(*net.TCPAddr).String(), m.onlyOurs())
		if err == nil {
			c.Close()
		}
		return err
	}
	if err := dial(); err == nil {
		t.Fatal("accepted a server before ours has a certificate")
	}
	cert := filepath.Join(m.DataDir, "server-cert.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := dial(); err != nil {
		t.Fatal(err)
	}
	a, err := ca.Load(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.WritePair(cert, filepath.Join(m.DataDir, "server-key.pem"), "localhost"); err != nil {
		t.Fatal(err)
	}
	if err := dial(); err == nil || !strings.Contains(err.Error(), "another program") {
		t.Fatalf("accepted someone else's server: %v", err)
	}
}
