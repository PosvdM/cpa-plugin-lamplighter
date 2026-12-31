package redact

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// A JSON text, alone or within other text, still parses after Text, with
// every string and field where it was.
func TestTextKeepsEveryJSONTextValid(t *testing.T) {
	quote := func(s string) string {
		raw, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	hex := strings.Repeat("0123456789", 4)
	same := func(s string) [2]string { return [2]string{s, s} }
	for _, c := range [][2]string{
		same(`["invalid token:", 401, "invalid_grant"]`),
		same(`{"message":"invalid token:",":status":"401"}`),
		same(`["token=", true, "x"]`),
		same(`["token:",{"a":[null]},".x"]`),
		same(`{"a":"token='","b":"it's"}`),
		same(`{"a":"token:\"","b":"x\"y"}`),
		same(`{"e":"{\"m\":\"token:\",\":status\":\"401\"}"}`),
		same("[\"token:\",\r\n\t401 , \"<b>\\u00e9\\/\"]"),
		{`["token:", 401, "x", {"password":"p w"}]`, `["token:", 401, "x", {"password":"…"}]`},
		{`{"m":"token:",":password":"hunter2"}`, `{"m":"token:",":password":"…"}`},
		{`{"token:":"mysecret99"}`, `{"token:":"…"}`},
		{`{"token=":"mysecret99"}`, `{"token=":"…"}`},
		{`{"api_key ":"mysecret99"}`, `{"api_key ":"…"}`},
		{`{"to\u006ben:":"mysecret99"}`, `{"to\u006ben:":"…"}`},
		{`{"m":"token: abc","n":[1]}`, `{"m":"token: …","n":[1]}`},
		{`{"to\u006ben":"abc","my token":-1.5e3,"secret":["a",2]}`, `{"to\u006ben":"…","my token":"…","secret":["a",2]}`},
		{`{"n":1` + hex + `}`, `{"n":"…"}`},
		{`[1` + hex + `]`, `["…"]`},
		{`{"e":"{\"url\":\"https://x.io/p?a=1\",\"mail\":\"rob@x.io\"}"}`, `{"e":"{\"url\":\"https://x.io/p\",\"mail\":\"***ob\"}"}`},
		{quote(`["token:", 401, "x"]`), quote(`["token:", 401, "x"]`)},
		{quote(quote(`{"password":"a\"b"}`)), quote(quote(`{"password":"…"}`))},
	} {
		in, want := c[0], c[1]
		for _, prefix := range []string{"", " "} {
			got := Text(prefix + in)
			if got != prefix+want {
				t.Errorf("Text(%s) = %s, want %s", prefix+in, got, prefix+want)
			}
			if !json.Valid([]byte(in)) || !json.Valid([]byte(got)) {
				t.Errorf("%s -> %s does not parse", in, got)
			}
			if again := Text(got); again != got {
				t.Errorf("%q -> %q -> %q", in, got, again)
			}
		}
		if in[0] == '"' {
			continue
		}
		got := Text("HTTP 400 [x]: " + in + " token=abc " + in + "\nBearer abc")
		if want := "HTTP 400 [x]: " + want + " token=… " + want + "\nBearer …"; got != want {
			t.Errorf("within text: got %s, want %s", got, want)
		}
	}
}

// Brackets inside a value or a URL are no JSON text of their own: the value
// is left out whole.
func TestTextLeavesOutValuesWithBrackets(t *testing.T) {
	for in, want := range map[string]string{
		`password='[1]tail' x`: `password='…' x`,
		// A nested body cut off inside a value, before a string with quotes.
		`{"e":"got {\"password\":\"my pa\\\"ss wo","hint":"see \"docs\""}`: `{"e":"got {\"password\":\"…","hint":"see \"docs\""}`,
		`{"e":"password='my pass wo","hint":"it's"}`:                       `{"e":"password='…","hint":"it's"}`,
		`{"password":"my [1] pass wo`:                                      `{"password":"…`,
		`password="a {"n":1} tail`:                                         `password="…"n":1} tail`,
		`{"password":"a[1]tail","x":`:                                      `{"password":"…","x":`,
		`GET https://x.io/p?q=[1]&sig=tail failed`:                         `GET https://x.io/p failed`,
		`{"m":"password='a {\"k\":\"v\"} tail'"}`:                          `{"m":"password='…'"}`,
		`{"error":{"token":"abc"},"password":"cut`:                         `{"error":{"token":"…"},"password":"…`,
		`{"error":["token:", 1, "x"],"password":"c`:                        `{"error":["token:", 1, "x"],"password":"…`,
	} {
		if got := Text(in); got != want {
			t.Errorf("Text(%s) = %s, want %s", in, got, want)
		}
	}
}

// The outer JSON type and array length survive redaction, even if strings
// contain fragments that are not valid JSON themselves.
func FuzzTextJSON(f *testing.F) {
	for _, s := range []string{`["token:", 401, "x"]`, `{"a":"token='","b":"it's"}`, `"{\"password\":\"x\"}"`, `{"a":"https://x.io/?q=\"","b":1}`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		var before, after any
		if t := strings.TrimSpace(s); t == "" || !strings.Contains(`{["`, t[:1]) || json.Unmarshal([]byte(s), &before) != nil {
			return
		}
		got := Text(s)
		if err := json.Unmarshal([]byte(got), &after); err != nil {
			t.Fatalf("%q -> %q: %v", s, got, err)
		}
		if list, ok := before.([]any); ok {
			if redacted, ok := after.([]any); !ok || len(redacted) != len(list) {
				t.Fatalf("%q -> %q", s, got)
			}
		}
		if reflect.TypeOf(after) != reflect.TypeOf(before) {
			t.Fatalf("%q -> %q", s, got)
		}
	})
}

// Measure the cost of scanning 64 KiB of incomplete or repeated JSON.
func BenchmarkTextFragments(b *testing.B) {
	for _, part := range []string{"[", `{"a":`, `[1]"`, `"\`, `{"token:":"`, `token="{`, `\"token\":\"`, `["token:",1,"x"]`, "https://x/["} {
		b.Run(part, func(b *testing.B) {
			input := strings.Repeat(part, 64*1024/len(part))
			for b.Loop() {
				Text(input)
			}
		})
	}
}
