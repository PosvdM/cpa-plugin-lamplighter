package redact

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
)

// maxJSONTexts bounds the places of a text where jsonTexts looks for a JSON
// text, since each look reads up to the whole rest. What follows the last
// one is redacted as plain text.
const maxJSONTexts = 32

// credentialKey is a key of a JSON object whose value is a credential: the
// names of fieldPattern, with what may stand between a name and its value.
var credentialKey = regexp.MustCompile(`(?i)\b(?:` + fieldNames + `)[\s:=]*$`)

// jsonTexts is s redacted: its JSON texts by jsonText and the text around
// them by plain. An object or array may start anywhere, as in
// `HTTP 400: {…}`; a string counts only when it is the whole of s.
//
// An object or array inside a longer value, such as password='[1]…' or
// https://…?q=[1]&sig=…, is part of that value and no JSON text: taking it
// out would leave the rest of the value unrecognized.
func jsonTexts(s string) string {
	if t := strings.TrimSpace(s); len(t) > 1 && t[0] == '"' && json.Valid([]byte(t)) {
		i := strings.Index(s, t)
		return s[:i] + jsonText(t) + s[i+len(t):]
	}
	var b strings.Builder
	start, from := 0, 0
	for range maxJSONTexts {
		i := strings.IndexAny(s[from:], "{[")
		if i < 0 {
			break
		}
		i += from
		var raw json.RawMessage
		if json.NewDecoder(strings.NewReader(s[i:])).Decode(&raw) != nil || insideValue(s[start:], i-start) {
			from = i + 1
			continue
		}
		b.WriteString(plain(s[start:i]))
		b.WriteString(jsonText(string(raw)))
		start = i + len(raw)
		from = start
	}
	b.WriteString(plain(s[start:]))
	return b.String()
}

// insideValue reports whether the byte at i of s is inside a URL or a
// credential field that starts before it.
func insideValue(s string, i int) bool {
	if i == 0 {
		return false
	}
	for _, pattern := range []*regexp.Regexp{urlPattern, fieldPattern} {
		for _, m := range pattern.FindAllStringIndex(s, -1) {
			if m[0] >= i {
				break
			}
			if m[1] > i {
				return true
			}
		}
	}
	return false
}

// jsonText is the valid JSON text s redacted string by string, so that a
// value never reaches past the string it is in and the result is valid
// JSON of the same shape. The string or number of a credential key becomes
// "…", as does a number of 32 or more digits; every other string is
// redacted unescaped (Text), and written anew only if that changes it.
func jsonText(s string) string {
	var b strings.Builder
	credential := false
	for i := 0; i < len(s); {
		end := i + 1
		switch c := s[i]; {
		case c == '"':
			for s[end] != '"' {
				if s[end] == '\\' {
					end++
				}
				end++
			}
			end++
			literal := s[i:end]
			switch {
			case strings.HasPrefix(strings.TrimLeft(s[end:], " \t\r\n"), ":"):
				var key string
				_ = json.Unmarshal([]byte(literal), &key)
				b.WriteString(jsonString(literal))
				credential = credentialKey.MatchString(key)
			case credential:
				b.WriteString(`"` + Omitted + `"`)
				credential = false
			default:
				b.WriteString(jsonString(literal))
			}
		case c == '-' || c >= '0' && c <= '9':
			for end < len(s) && strings.IndexByte("0123456789+-.eE", s[end]) >= 0 {
				end++
			}
			if credential || longPattern.MatchString(s[i:end]) {
				b.WriteString(`"` + Omitted + `"`)
			} else {
				b.WriteString(s[i:end])
			}
			credential = false
		default:
			// White space and the colon stand between a key and its value;
			// true, false, null, an object or an array is no credential.
			if strings.IndexByte(" \t\r\n:", c) < 0 {
				credential = false
			}
			b.WriteByte(c)
		}
		i = end
	}
	return b.String()
}

// jsonString is the JSON string literal with its content redacted.
func jsonString(literal string) string {
	var value string
	if json.Unmarshal([]byte(literal), &value) != nil {
		return `"` + Omitted + `"`
	}
	clean := Text(value)
	if clean == value {
		return literal
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(clean)
	return strings.TrimSuffix(buf.String(), "\n")
}
