package daemon

import (
	"os"
	"runtime"
	"testing"
)

func TestOwnCertificateList(t *testing.T) {
	t.Setenv("SSL_CERT_FILE", "/tmp/false.pem")
	t.Setenv("SSL_CERT_DIR", "/tmp/false")
	useSystemCertificates()
	kept := os.Getenv("SSL_CERT_FILE") != "" || os.Getenv("SSL_CERT_DIR") != ""
	if want := runtime.GOOS == "linux"; kept != want {
		t.Fatalf("variables kept: %v, want %v", kept, want)
	}
}
