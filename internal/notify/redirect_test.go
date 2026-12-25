package notify

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// redirectServers returns a server that redirects /away to another host and
// /here to /ok on itself, and reports whether the other host got a request.
func redirectServers(t *testing.T, ok string) (*httptest.Server, *bool) {
	t.Helper()
	reached := new(bool)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*reached = true
		w.Write([]byte(ok))
	}))
	t.Cleanup(other.Close)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/away"):
			http.Redirect(w, r, other.URL+"/x", http.StatusTemporaryRedirect)
		case strings.HasPrefix(r.URL.Path, "/here"):
			http.Redirect(w, r, "/ok", http.StatusTemporaryRedirect)
		default:
			w.Write([]byte(ok))
		}
	}))
	t.Cleanup(server.Close)
	return server, reached
}

// Webhook and Bark do not follow a redirect to another host, which would
// take the custom headers along; the engine's client is used as given
// otherwise. A redirect on the same host is followed.
func TestNotifyRejectsRedirectToAnotherHost(t *testing.T) {
	client := &http.Client{Timeout: 5 * time.Second}
	server, reached := redirectServers(t, `{"code":200}`)
	w, err := webhookFromYAML(t, "webhook:\n  url: "+server.URL+"/away\n  headers:\n    X-Api-Key: k-123456789\n")
	if err != nil {
		t.Fatal(err)
	}
	w.Client = client
	if _, err := w.Deliver(context.Background(), testMessage); err == nil || *reached {
		t.Fatalf("webhook: err %v, other host reached %v", err, *reached)
	}
	b := &Bark{URL: server.URL + "/away/devicekey", Client: client}
	if err := b.Send(context.Background(), testMessage); err == nil || *reached || strings.Contains(err.Error(), "devicekey") {
		t.Fatalf("bark: err %v, other host reached %v", err, *reached)
	}
	w, _ = webhookFromYAML(t, "webhook:\n  url: "+server.URL+"/here\n")
	w.Client = client
	if _, err := w.Deliver(context.Background(), testMessage); err != nil {
		t.Fatalf("webhook same host: %v", err)
	}
	b = &Bark{URL: server.URL + "/here/devicekey", Client: client}
	if err := b.Send(context.Background(), testMessage); err != nil {
		t.Fatalf("bark same host: %v", err)
	}
	if client.CheckRedirect != nil {
		t.Fatal("the caller's client changed")
	}
}

// plainRedirect answers a request for an HTTPS URL with a redirect to the
// same URL over plain HTTP, and a request over plain HTTP with ok; plain
// reports whether a request went over plain HTTP.
type plainRedirect struct {
	ok    string
	plain bool
}

func (p *plainRedirect) RoundTrip(r *http.Request) (*http.Response, error) {
	header := http.Header{}
	status := http.StatusOK
	if r.URL.Scheme == "https" {
		next := *r.URL
		next.Scheme = "http"
		header.Set("Location", next.String())
		status = http.StatusTemporaryRedirect
	} else {
		p.plain = true
	}
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(p.ok)), Request: r}, nil
}

// Webhook and Bark do not follow a redirect from HTTPS to plain HTTP on
// the same host, which would send the headers and the key in the URL
// unencrypted.
func TestNotifyRejectsRedirectToPlainHTTP(t *testing.T) {
	rt := &plainRedirect{ok: `{"code":200}`}
	client := &http.Client{Transport: rt, Timeout: 5 * time.Second}
	w, err := webhookFromYAML(t, "webhook:\n  url: https://hooks.example/push\n  headers:\n    X-Api-Key: k-123456789\n")
	if err != nil {
		t.Fatal(err)
	}
	w.Client = client
	if _, err := w.Deliver(context.Background(), testMessage); err == nil || rt.plain {
		t.Fatalf("webhook: err %v, sent over plain HTTP %v", err, rt.plain)
	}
	b := &Bark{URL: "https://bark.example/devicekey", Client: client}
	if err := b.Send(context.Background(), testMessage); err == nil || rt.plain || strings.Contains(err.Error(), "devicekey") {
		t.Fatalf("bark: err %v, sent over plain HTTP %v", err, rt.plain)
	}
}
