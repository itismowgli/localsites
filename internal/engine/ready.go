package engine

import (
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

// WaitServed waits until url answers through the front door the browser uses (system DNS and trust), so
// "Open in browser" right after switching a project on doesn't land on "This site can't be reached" while
// Valet or the built-in front door is still setting the address up. Any HTTP answer counts; after timeout
// it gives up quietly and the browser opens anyway.
func WaitServed(url string, timeout time.Duration) bool {
	client := &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		req, _ := http.NewRequest(http.MethodHead, url, nil)
		if res, err := client.Do(req); err == nil {
			res.Body.Close()
			return true
		}
	}
	return false
}

// WaitSiteServed waits (up to timeout, at most 30 seconds) for a project's address to answer. A project that
// is switched off has no address and is never ready.
func (e *Engine) WaitSiteServed(folder string, timeout time.Duration) (bool, error) {
	s, err := e.site(folder)
	if err != nil {
		return false, err
	}
	if s.URL == "" {
		return false, nil
	}
	if os.Getenv("LOCALSITES_HOME") != "" { // test sandboxes' addresses aren't in the system's DNS
		return true, nil
	}
	return WaitServed(s.URL, min(max(timeout, 0), 30*time.Second)), nil
}

// waitReady blocks until every PHP pool socket accepts connections and Apache serves each
// domain from its own virtual host (not the "No site here" default), or the timeout passes.
func waitReady(apachePort int, sockets, domains []string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for _, sock := range sockets {
		for {
			c, err := net.DialTimeout("unix", sock, 500*time.Millisecond)
			if err == nil {
				c.Close()
				break
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("PHP pool %s is not accepting connections", sock)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{
		Proxy: nil,
		// Internal hop to our own Apache on 127.0.0.1; its certificate is checked by the front door.
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		DisableKeepAlives: true,
	}}
	url := fmt.Sprintf("https://127.0.0.1:%d/", apachePort)
	for _, d := range domains {
		for {
			req, _ := http.NewRequest(http.MethodHead, url, nil)
			req.Host = d
			res, err := client.Do(req)
			if err == nil {
				io.Copy(io.Discard, res.Body)
				res.Body.Close()
				if res.Header.Get("X-LocalSites-Default") == "" {
					break
				}
			}
			if time.Now().After(deadline) {
				if err != nil {
					return fmt.Errorf("Apache is not answering: %v", err)
				}
				return fmt.Errorf("Apache has not loaded %s yet", d)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	return nil
}

// removeStaleSockets deletes the listen sockets named in a php-fpm config. A crashed master leaves
// them behind and a new master refuses to start while they exist. Read at launch time, so pools
// added after the first start are covered too.
func removeStaleSockets(fpmConf string) {
	b, err := os.ReadFile(fpmConf)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok && strings.TrimSpace(k) == "listen" {
			_ = os.Remove(strings.Trim(strings.TrimSpace(v), `"`))
		}
	}
}
