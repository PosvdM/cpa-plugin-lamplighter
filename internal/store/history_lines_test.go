package store

import (
	"bytes"
	"context"
	"os"
	"reflect"
	"testing"
	"time"
)

// A line longer than maxHistoryLine, such as a block of zero bytes left
// by a crash, is skipped: the records around it are still read.
func TestScanSkipsAnOverlongLine(t *testing.T) {
	h := &History{Dir: t.TempDir()}
	at := time.Date(2026, 12, 14, 2, 0, 0, 0, time.UTC)
	first := Record{Kind: "s", Time: at.Unix(), Group: "g", Window: "w", Remaining: 40}
	if err := h.Append(first); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(h.fileFor(at), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	file.Write(bytes.Repeat([]byte{0}, 1100*1024))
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
	window, err := h.QueryWindow(context.Background(), at.Add(-time.Hour), at.Add(time.Hour), nil)
	if err != nil || len(window.Records) != 2 {
		t.Fatalf("window %+v, %v", window, err)
	}
}

// A last line without its newline is read.
func TestScanReadsALastLineWithoutNewline(t *testing.T) {
	h := &History{Dir: t.TempDir()}
	at := time.Date(2026, 12, 14, 2, 0, 0, 0, time.UTC)
	if err := os.MkdirAll(h.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"k":"s","t":1797213600,"g":"g","w":"w","r":40}`
	if err := os.WriteFile(h.fileFor(at), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := h.Query(at.Add(-time.Hour), at.Add(time.Hour))
	if err != nil || len(got) != 1 || got[0].Remaining != 40 {
		t.Fatalf("records %+v, %v", got, err)
	}
}

// Only samples and events count: a JSON line without a kind or a time,
// such as {}, is neither a predecessor nor a record.
func TestQueryWindowReadsOnlySamplesAndEvents(t *testing.T) {
	h := &History{Dir: t.TempDir()}
	at := time.Date(2026, 12, 14, 2, 0, 0, 0, time.UTC)
	sample := Record{Kind: "s", Time: at.Unix(), Group: "g", Window: "w", Remaining: 40}
	if err := h.Append(sample); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(h.fileFor(at), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	file.WriteString("{}\n" + `{"k":"x","t":1797213600,"g":"g","w":"w"}` + "\n" + `{"k":"s","g":"g","w":"v","r":10}` + "\n")
	file.Close()
	for _, from := range []time.Time{at.Add(-time.Hour), at.Add(time.Hour)} {
		window, err := h.QueryWindow(context.Background(), from, at.Add(2*time.Hour), nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(window.Records)+len(window.Before) != 1 {
			t.Fatalf("from %v: records %+v, before %+v", from, window.Records, window.Before)
		}
	}
}
