package notify

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type cutBody struct{ io.Reader }

func (b *cutBody) Read(p []byte) (int, error) {
	if n, err := b.Reader.Read(p); err != io.EOF {
		return n, err
	}
	return 0, errors.New("connection reset")
}

func (b *cutBody) Close() error { return nil }

type cutTransport string

func (t cutTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: &cutBody{strings.NewReader(string(t))}, Request: req}, nil
}

// A body cut off midway is reported as a read error, not as an answer
// that is wrong.
func TestFetchResetRecordsReportsReadError(t *testing.T) {
	client := &http.Client{Transport: cutTransport(`{"ok":true,"data":{"ite`)}
	_, err := FetchResetRecords(context.Background(), DidCodexReset, client, "x")
	if err == nil || !strings.Contains(err.Error(), "connection reset") {
		t.Fatalf("err = %v", err)
	}
}
