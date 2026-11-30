package engine

import (
	"net"
	"net/http"
	"testing"
	"time"
)

// Opening a project right after switching it on waits until its address answers.
func TestWaitServedWaitsForALateServer(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close() // nothing listens yet: like Valet's nginx while it restarts
	go func() {
		time.Sleep(700 * time.Millisecond)
		l2, err := net.Listen("tcp", addr)
		if err != nil {
			return
		}
		_ = http.Serve(l2, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	}()
	start := time.Now()
	if !WaitServed("http://"+addr+"/", 5*time.Second) {
		t.Fatal("the server came up")
	}
	if d := time.Since(start); d < 600*time.Millisecond || d > 4*time.Second {
		t.Fatalf("waited %v, want until the server is up", d)
	}
	start = time.Now()
	if WaitServed("http://127.0.0.1:1/", 400*time.Millisecond) { // never comes up: gives up after the timeout
		t.Error("nothing answers there")
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("did not give up: %v", d)
	}
}
