// Package redact removes account emails, credentials and URL parameters
// from texts that leave the process or are kept on disk: log lines, the
// errors of account state, events and history, API and MCP answers and
// notifications. The callers redact at those exits, on the text alone, so
// that the errors themselves stay whole for errors.Is and errors.As.
package redact

import (
	"regexp"
	"strings"
)

// Omitted stands for a value left out.
const Omitted = "…"

// fieldNames are the names of fields that hold a credential.
const fieldNames = `access_token|refresh_token|id_token|client_secret|api[_-]?key|private_key|password|secret|token`

var (
	// urlPattern is an absolute URL: a scheme, "://" and everything up to
	// a space, a quote or an angle bracket.
	urlPattern = regexp.MustCompile("(?i)\\b[a-z][a-z0-9+.\\-]*://[^\\s\"'<>`]+")
	// emailPattern is an email: a local part, "@" and a domain with a
	// dot. A model id such as "claude-sonnet-4@20250514" has no dot after
	// "@" and is left as it is.
	emailPattern = regexp.MustCompile(`[^\s@"'<>()\[\]{},;:（）：，；“”。、]+@[^\s@"'<>()\[\]{},;:（）：，；“”。、.]+(?:\.[^\s@"'<>()\[\]{},;:（）：，；“”。、.]+)+`)
	// schemePattern is an HTTP authorization scheme and its credential.
	schemePattern = regexp.MustCompile(`(?i)\b(bearer|basic)(\s+)[A-Za-z0-9\-._~+/]+=*`)
	// jwtPattern is a JSON Web Token: its header starts with eyJ, the
	// base64url of `{"`.
	jwtPattern = regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]*(?:\.[A-Za-z0-9_\-]*){0,2}`)
	// fieldPattern is a field that holds a credential, with its value:
	// access_token=…, "refresh_token": "…", api_key: …. The name may close
	// a quote, escaped as in a JSON body quoted in a string (\"). The value
	// is, in this order: a string in escaped double quotes, one in double
	// quotes and one in single quotes, each with backslash escapes; a bare
	// word, which does not start with "{" or "[" (an object or an array is
	// left to the rules for its own fields); or a quote that is not closed,
	// as in a body cut off, with the text after it up to a double quote or
	// the end of the line.
	//
	// A string in escaped double quotes is a string of a JSON body quoted
	// in a string, so its escapes are escaped once more: \\\ before any
	// character is an escape of the inner body whose character the outer
	// string escapes too, as \\\", \\\\ and, from an encoder that escapes
	// "/", \\\/; \\ before another character any other escape of it; and \
	// before a character other than a quote or backslash an escape of the
	// outer string. \" alone ends it.
	fieldPattern = regexp.MustCompile(`(?i)\b(` + fieldNames + `)((?:\\?["'])?\s*[:=]\s*)` +
		`(?:\\"((?:[^\\]|\\\\\\.|\\\\[^"\\]|\\[^"\\])*)\\"|"((?:[^"\\]|\\.)*)"|'((?:[^'\\]|\\.)*)'|([^\s"'&,;}\]{\[\\][^\s"'&,;}\]\\]*)|(\\?["'])[^\s"'&,;}\]\\](?:[^"\\\n]|\\.)*)`)
	// separators is the text between two strings of a JSON body: what a
	// quoted value holds when its first quote closes the string the name
	// is in.
	separators = regexp.MustCompile(`^[\s,:{}\[\]]*$`)
	// jsonLiteral is a bare value that is no credential.
	jsonLiteral = regexp.MustCompile(`^(?i:null|true|false)$`)
	// longPattern is a run of 32 or more base64url or hex characters, as
	// tokens, keys and their hashes are written.
	longPattern = regexp.MustCompile(`[A-Za-z0-9_\-]{32,}`)
)

// Text is s without what may identify an account or let someone act as
// it:
//
//   - a URL keeps its scheme, host and path, without user info, query or
//     fragment;
//   - an email keeps only the last two characters of its local part,
//     such as "***rk" (Email);
//   - the credential of "Bearer" or "Basic", a JWT, the value of a field
//     named like access_token, refresh_token, api_key or password, and any
//     run of 32 or more base64url or hex characters become "…". A quoted
//     field value is left out whole and keeps its quotes; an object or
//     array value is left to the rules for its own fields.
//
// The strings of a JSON text, alone or within s, are redacted one by one
// (jsonTexts), so that a redacted JSON error body still parses. Redacting
// malformed fragments again may change them further.
func Text(s string) string {
	if s == "" {
		return s
	}
	// JSON keys can end with a space, colon or equals sign. The plain
	// text rules cannot tell whether the next value belongs to such a key.
	if strings.ContainsAny(s, `"[{`) {
		return jsonTexts(s)
	}
	return plain(s)
}

// plain is Text for a text without JSON that parses. JSON that does not,
// such as a body cut off, keeps its quotes where the rules allow.
func plain(s string) string {
	s = urlPattern.ReplaceAllStringFunc(s, URL)
	s = emailPattern.ReplaceAllStringFunc(s, Email)
	s = schemePattern.ReplaceAllString(s, "${1}${2}"+Omitted)
	s = jwtPattern.ReplaceAllString(s, Omitted)
	s = fields(s)
	s = longPattern.ReplaceAllString(s, Omitted)
	return s
}

// fields is s with the value of each match of fieldPattern left out
// (field).
func fields(s string) string {
	var b strings.Builder
	last := 0
	for _, sub := range fieldPattern.FindAllStringSubmatchIndex(s, -1) {
		start, end := sub[0], sub[1]
		for i := range sub {
			if sub[i] >= 0 {
				sub[i] -= start
			}
		}
		b.WriteString(s[last:start])
		b.WriteString(field(s[start:end], sub, s[end:]))
		last = end
	}
	b.WriteString(s[last:])
	return b.String()
}

// field is the match m of fieldPattern, with the submatch indexes sub
// within m, with its value left out; rest is the text after m. A quoted
// value keeps its quotes. A bare value after a name in double quotes, as
// a number in a JSON body, becomes a string in the same quotes, so that
// the body still parses; null, true and false stay.
//
// A name that closes no quote may end a string, as in "invalid token:".
// The quote after it then closes that string, and what looks like a
// quoted value is the text between that string and the next, which
// starts right after the match. Such a match, a quoted value of only JSON
// separators followed by more than a space or a punctuation mark, stays
// as it is.
func field(m string, sub []int, rest string) string {
	head := m[:sub[5]]
	sep := m[sub[4]:sub[5]]
	if !strings.ContainsAny(sep[:1], `"'\`) && rest != "" && !strings.ContainsAny(rest[:1], " \t\r\n,;:.!?)}]&>") {
		for i := 6; i <= 10; i += 2 {
			if sub[i] >= 0 && separators.MatchString(m[sub[i]:sub[i+1]]) {
				return m
			}
		}
	}
	switch {
	case sub[6] >= 0:
		return head + `\"` + Omitted + `\"`
	case sub[8] >= 0:
		return head + `"` + Omitted + `"`
	case sub[10] >= 0:
		return head + `'` + Omitted + `'`
	case sub[12] >= 0:
		if jsonLiteral.MatchString(m[sub[12]:sub[13]]) {
			return m
		}
		switch {
		case strings.HasPrefix(sep, `\"`):
			return head + `\"` + Omitted + `\"`
		case strings.HasPrefix(sep, `"`):
			return head + `"` + Omitted + `"`
		}
		return head + Omitted
	default:
		return head + m[sub[14]:sub[15]] + Omitted
	}
}

// URL is the absolute URL u without user info, query and fragment. The
// scheme, host and path are kept as written.
func URL(u string) string {
	scheme, rest, ok := strings.Cut(u, "://")
	if !ok {
		return u
	}
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	authority, tail := rest[:end], rest[end:]
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		authority = authority[at+1:]
	}
	if cut := strings.IndexAny(tail, "?#"); cut >= 0 {
		tail = tail[:cut]
	}
	return scheme + "://" + authority + tail
}

// Email keeps the last two characters of the local part of email, quotes
// left out, such as "***rk": the domain and the length of the local part
// are not shown.
func Email(email string) string {
	local := email
	if at := strings.LastIndexByte(email, '@'); at >= 0 {
		local = email[:at]
	}
	runes := []rune(strings.ReplaceAll(local, "\"", ""))
	if len(runes) > 2 {
		runes = runes[len(runes)-2:]
	}
	return "***" + string(runes)
}

// Params is a copy of params with each value redacted (Text), nil for
// nil.
func Params(params map[string]string) map[string]string {
	if params == nil {
		return nil
	}
	out := make(map[string]string, len(params))
	for k, v := range params {
		out[k] = Text(v)
	}
	return out
}
