package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/quota"
)

// maxErrorBodyLength is how much of an error response is kept for
// failure.Diagnose; quota.HTTPError shows less of it.
const maxErrorBodyLength = 4096

func send(ctx context.Context, doer quota.Doer, cred Credential, req quota.Request) (map[string]any, error) {
	resp, err := doer.Do(ctx, cred.ProxyURL, req)
	if err != nil {
		return nil, err
	}
	// A 401 also keeps its body: it can name a disabled account, such as
	// OpenAI's account_deactivated. errors.Is(err, quota.ErrUnauthorized)
	// still holds.
	if resp.Status < 200 || resp.Status >= 300 {
		body := cutText(strings.TrimSpace(string(resp.Body)), maxErrorBodyLength)
		return nil, &quota.HTTPError{Status: resp.Status, Body: body}
	}
	decoder := json.NewDecoder(bytes.NewReader(resp.Body))
	decoder.UseNumber()
	var payload map[string]any
	if err := decoder.Decode(&payload); err != nil {
		return nil, fmt.Errorf("上游返回不是 JSON object: %w", err)
	}
	return payload, nil
}

func bearer(cred Credential) http.Header {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+cred.AccessToken)
	header.Set("Content-Type", "application/json")
	return header
}

// headerValue returns the last value of name, matching the name case-insensitively.
func headerValue(header http.Header, name string) string {
	for key, values := range header {
		if strings.EqualFold(key, name) && len(values) > 0 {
			return strings.TrimSpace(values[len(values)-1])
		}
	}
	return ""
}

// clampPercent limits value to 0–100 and drops float noise such as
// 19.999999999999996 from 100 - 0.8*100. It keeps six decimals, because
// Antigravity reports fractions like 0.9999985 that must stay below 100.
// NaN, which the callers never pass since floatValue rejects it, becomes 0
// so that a window stays storable in state.json.
func clampPercent(value float64) float64 {
	if math.IsNaN(value) {
		return 0
	}
	value = math.Round(value*1e6) / 1e6
	if value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	return value
}

// floatValue reads a number given as a number or a string. NaN and the
// infinities are no number here: JSON cannot encode them.
func floatValue(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, finite(v)
	case json.Number:
		f, err := v.Float64()
		return f, err == nil && finite(f)
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f, err == nil && finite(f)
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	}
	return 0, false
}

func finite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

func field(obj map[string]any, names ...string) any {
	if obj == nil {
		return nil
	}
	for _, name := range names {
		if value, ok := obj[name]; ok && value != nil {
			return value
		}
	}
	return nil
}

// cutText is s cut to at most n bytes on a character boundary, so that a
// cut does not leave half a UTF-8 character at the end.
func cutText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for i := 0; i < utf8.UTFMax && n > 0 && !utf8.RuneStart(s[n]); i++ {
		n--
	}
	return s[:n]
}
