package egress

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/quota"
)

func mustTransport(t *testing.T, e *Egress, proxyURL string) *http.Transport {
	t.Helper()
	transport, err := e.transport(proxyURL)
	if err != nil {
		t.Fatalf("%s: %v", proxyURL, err)
	}
	return transport
}

// Spellings of one exit share a transport.
func TestSameExitSharesTransport(t *testing.T) {
	for _, spellings := range [][]string{
		{"direct", "DIRECT", "none", "None"},
		{"http://proxy:8080", "HTTP://Proxy:8080", "http://PROXY:8080"},
		{"socks5://User:Pass@proxy:1080", "SOCKS5://User:Pass@PROXY:1080"},
		{"http://[fe80::ab%25Eth0]:8080", "http://[FE80::AB%25Eth0]:8080"},
	} {
		e := &Egress{}
		first := mustTransport(t, e, spellings[0])
		for _, other := range spellings[1:] {
			if mustTransport(t, e, other) != first {
				t.Errorf("%s and %s have different transports", spellings[0], other)
			}
		}
	}
}

// Addresses that may name different exits or logins keep their own
// transport, and each transport sends its own address.
func TestDifferentExitsKeepTheirTransport(t *testing.T) {
	e := &Egress{}
	seen := map[*http.Transport]string{}
	for _, address := range []string{
		"direct",
		"http://proxy:8080", "https://proxy:8080", "socks5://proxy:8080", "socks5h://proxy:8080",
		"http://proxy:8081", "http://proxy2:8080",
		"http://user:pass@proxy:8080", "http://User:pass@proxy:8080", "http://user:Pass@proxy:8080",
		"http://user@proxy:8080", "http://user:@proxy:8080",
		"http://user:a%2Fb@proxy:8080", "http://user:a%252Fb@proxy:8080",
		"http://proxy:8080/path", "http://proxy:8080/Path", "http://proxy:8080/a%2Fb", "http://proxy:8080/a/b",
		"http://proxy:8080/?k=v", "http://proxy:8080/?k=V",
		"http://[fe80::1%25eth0]:8080", "http://[fe80::1%25Eth0]:8080",
		"http://i.example:8080", "http://%C4%B0.example:8080", // İ, whose lower case in Go is i
	} {
		transport := mustTransport(t, e, address)
		if other, ok := seen[transport]; ok {
			t.Errorf("%q and %q share a transport", address, other)
		}
		seen[transport] = address
		if transport.Proxy == nil {
			// A direct connection, or SOCKS, which dials the proxy itself.
			if strings.HasPrefix(address, "http") {
				t.Errorf("%q sends directly", address)
			}
			continue
		}
		proxy, err := transport.Proxy(httptest.NewRequest(http.MethodGet, "https://example.com", nil))
		if err != nil || proxy.String() != address {
			t.Errorf("%q sends through %v, %v", address, proxy, err)
		}
	}
}

// The cache keeps the transports used last.
func TestTransportCacheIsBounded(t *testing.T) {
	e := &Egress{}
	kept := mustTransport(t, e, "http://kept:8080")
	dropped := mustTransport(t, e, "http://dropped:8080")
	for i := range 200 {
		mustTransport(t, e, fmt.Sprintf("http://proxy%d:8080", i))
		if mustTransport(t, e, "http://kept:8080") != kept {
			t.Fatalf("a transport in use was dropped after %d others", i+1)
		}
	}
	if len(e.transports) > maxTransports {
		t.Fatalf("%d transports cached", len(e.transports))
	}
	if mustTransport(t, e, "http://dropped:8080") == dropped {
		t.Fatal("the transport used longest ago was kept")
	}
}

// A request in progress ends normally when its transport leaves the cache.
func TestDroppedTransportFinishesItsRequest(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.Write([]byte("proxied"))
	}))
	defer proxy.Close()
	e := &Egress{}
	type result struct {
		body string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := e.Do(context.Background(), proxy.URL, quota.Request{Method: "GET", URL: "http://upstream.invalid/usage"})
		done <- result{string(resp.Body), err}
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the request did not reach the proxy")
	}
	for i := range 200 {
		mustTransport(t, e, fmt.Sprintf("http://proxy%d:8080", i))
	}
	close(release)
	if got := <-done; got.err != nil || got.body != "proxied" {
		t.Fatalf("got %+v", got)
	}
}
