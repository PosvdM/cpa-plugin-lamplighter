package store

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// A record appended after a write that broke off in the middle of a line
// is a line of its own: the scan skips only the broken line.
func TestAppendAfterABrokenLine(t *testing.T) {
	h := &History{Dir: t.TempDir()}
	at := time.Date(2026, 12, 14, 2, 0, 0, 0, time.UTC)
	first := Record{Kind: "s", Time: at.Unix(), Group: "g", Window: "w", Remaining: 40}
	if err := h.Append(first); err != nil {
		t.Fatal(err)
	}
	path := h.fileFor(at)
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	file.WriteString(`{"k":"s","t":17972`)
	file.Close()
	second := Record{Kind: "s", Time: at.Unix() + 60, Group: "g", Window: "w", Remaining: 30}
	if err := h.Append(second); err != nil {
		t.Fatal(err)
	}
	got, err := h.Query(at.Add(-time.Hour), at.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []Record{first, second}) {
		t.Fatalf("records %+v", got)
	}
}

// A write broken off in the middle of a line leaves that line; the retry
// writes the record again as a line of its own, and the record is read
// once.
func TestAppendRetryAfterAShortWrite(t *testing.T) {
	h := &History{Dir: t.TempDir()}
	at := time.Date(2026, 12, 14, 2, 0, 0, 0, time.UTC)
	first := Record{Kind: "s", Time: at.Unix(), Group: "g", Window: "w", Remaining: 40}
	if err := h.Append(first); err != nil {
		t.Fatal(err)
	}
	h.write = func(file *os.File, lines []byte) (int, error) {
		n, _ := file.Write(lines[:len(lines)/2])
		return n, errors.New("disk full")
	}
	second := Record{Kind: "s", Time: at.Unix() + 60, Group: "g", Window: "w", Remaining: 30}
	if err := h.Append(second); err == nil {
		t.Fatal("short write succeeded")
	}
	h.write = nil
	if err := h.Append(second); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(h.fileFor(at))
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n"); len(lines) != 3 {
		t.Fatalf("lines %q", lines)
	}
	got, err := h.Query(at.Add(-time.Hour), at.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []Record{first, second}) {
		t.Fatalf("records %+v", got)
	}
}
