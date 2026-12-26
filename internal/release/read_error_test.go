package release

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

// brokenBody gives part of a body, then a read error, as a connection cut
// off midway.
type brokenBody struct{ io.Reader }

func (b *brokenBody) Read(p []byte) (int, error) {
	if n, err := b.Reader.Read(p); err != io.EOF {
		return n, err
	}
	return 0, errors.New("connection reset")
}

func (b *brokenBody) Close() error { return nil }

type bodyTransport string

func (t bodyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: &brokenBody{strings.NewReader(string(t))}, Request: req}, nil
}

// A body cut off midway is reported as a read error, not as JSON that
// does not parse.
func TestLatestReportsReadError(t *testing.T) {
	client := &http.Client{Transport: bodyTransport(`{"tag_name":"v0.5`)}
	_, err := Latest(context.Background(), client, "x")
	if err == nil || !strings.Contains(err.Error(), "connection reset") {
		t.Fatalf("err = %v", err)
	}
}
