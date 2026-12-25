package platform

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLookupOutside(t *testing.T) {
	system := net.DefaultResolver
	defer func() { net.DefaultResolver = system }()
	LookupOutside()
	got, err := net.LookupHost("localhost")
	if err != nil || !slices.Contains(got, "127.0.0.1") {
		t.Fatalf("localhost: %v %v", got, err)
	}
	start := time.Now()
	var none *net.DNSError
	if _, err := net.LookupHost("nothing-here.invalid"); !errors.As(err, &none) || !none.IsNotFound {
		t.Fatalf("a name that doesn't exist: %v", err)
	}
	if took := time.Since(start); took > 8*time.Second {
		t.Fatalf("a missing name took %v", took)
	}
	addrs, err := askTool(t.Context(), "localhost") // not from the hosts file, which Go reads itself
	if err != nil || len(addrs) == 0 || !addrs[0].IsLoopback() {
		t.Fatalf("the tool: %v %v", addrs, err)
	}
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	if res, err := http.Get(strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)); err != nil || res.StatusCode != 404 {
		t.Fatalf("a request by name: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Nanosecond)
	defer cancel()
	if _, err := net.DefaultResolver.LookupHost(ctx, "example.com"); err == nil {
		t.Fatal("the time limit was ignored")
	}
}
