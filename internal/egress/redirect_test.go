package egress

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/quota"
)

// A redirect to another host is not followed: its response is returned, and
// the account header does not reach the other host. A redirect on the same
// host is followed.
func TestRedirects(t *testing.T) {
	var leaked bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = r.Header.Get("Chatgpt-Account-Id") != ""
		w.Write([]byte("other"))
	}))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/away":
			http.Redirect(w, r, other.URL+"/x", http.StatusFound)
		case "/here":
			http.Redirect(w, r, "/usage", http.StatusFound)
		default:
			w.Write([]byte("usage"))
		}
	}))
	defer server.Close()
	header := http.Header{"Chatgpt-Account-Id": {"acc"}}
	resp, err := (&Egress{}).Do(context.Background(), "direct", quota.Request{Method: "GET", URL: server.URL + "/away", Header: header})
	if err != nil || resp.Status != http.StatusFound || leaked {
		t.Fatalf("away: status %d, leaked %v, err %v", resp.Status, leaked, err)
	}
	resp, err = (&Egress{}).Do(context.Background(), "direct", quota.Request{Method: "GET", URL: server.URL + "/here", Header: header})
	if err != nil || resp.Status != 200 || string(resp.Body) != "usage" {
		t.Fatalf("here: %+v, %v", resp, err)
	}
}

// A redirect from HTTPS to plain HTTP is not followed, also on the same
// host: the headers and the URL would go out unencrypted. Its response is
// returned.
func TestRedirectFromHTTPSToHTTP(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/plain" {
			http.Redirect(w, r, "http://"+r.Host+"/usage", http.StatusFound)
			return
		}
		w.Write([]byte("usage"))
	}))
	defer server.Close()
	e := &Egress{transports: map[string]*cachedTransport{"direct": {Transport: server.Client().Transport.(*http.Transport)}}}
	resp, err := e.Do(context.Background(), "direct", quota.Request{Method: "GET", URL: server.URL + "/plain", Header: http.Header{"Chatgpt-Account-Id": {"acc"}}})
	if err != nil || resp.Status != http.StatusFound {
		t.Fatalf("status %d, err %v", resp.Status, err)
	}
}

func TestSameHostRedirect(t *testing.T) {
	for _, c := range []struct {
		from, to string
		want     error
	}{
		{"https://hooks.example/key/a", "https://hooks.example/key/b", nil},
		{"http://hooks.example/key/a", "http://hooks.example/key/b", nil},
		{"https://hooks.example/key/a", "http://hooks.example/key/b", ErrRedirectInsecure},
		{"HTTPS://hooks.example/key/a", "http://hooks.example/key/b", ErrRedirectInsecure},
		{"https://hooks.example/key/a", "https://other.example/key/b", ErrRedirectAway},
	} {
		from, _ := url.Parse(c.from)
		to, _ := url.Parse(c.to)
		err := SameHostRedirect(&http.Request{URL: to}, []*http.Request{{URL: from}})
		if c.want == nil && err != nil || c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s -> %s: %v, want %v", c.from, c.to, err, c.want)
		}
		if err != nil && strings.Contains(err.Error(), "key") {
			t.Errorf("%s -> %s: %v names the path", c.from, c.to, err)
		}
	}
}
