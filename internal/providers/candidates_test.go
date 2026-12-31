package providers

import (
	"reflect"
	"testing"
)

// The model list on the reference server: the union of a Codex, a Claude and
// an Antigravity credential.
var union = []string{
	"claude-3-5-haiku-20241022", "claude-haiku-4-5-20251001", "claude-opus-4-6-thinking", "claude-opus-5-5",
	"claude-sonnet-4-6", "claude-sonnet-5", "claude-sonnet-5-5-high", "codex-auto-review",
	"gemini-3-flash", "gemini-3.1-flash-image", "gemini-3.1-flash-lite", "gemini-3.1-pro-low",
	"gemini-3.8-flash-high", "gemini-pro-agent", "gpt-5.5", "gpt-5.6-luna", "gpt-6-luna", "gpt-6-sol",
	"gpt-image-2", "gpt-oss-120b-medium",
}

func TestCodexPrefersNewestLuna(t *testing.T) {
	got, err := Candidates(codex, "GPT", "", union)
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != "gpt-6-luna" || got[1] != "gpt-5.6-luna" {
		t.Fatalf("got %v", got)
	}
	for _, model := range got {
		if model == "gpt-image-2" || model == "gpt-oss-120b-medium" {
			t.Fatalf("%s must not be a Codex candidate", model)
		}
	}
}

func TestClaudePrefersNewestHaiku(t *testing.T) {
	got, _ := Candidates(claude, "Claude", "", union)
	if got[0] != "claude-haiku-4-5-20251001" || got[1] != "claude-3-5-haiku-20241022" {
		t.Fatalf("got %v", got)
	}
}

func TestAntigravityGeminiPrefersNewestFlashAndSkipsImages(t *testing.T) {
	got, _ := Candidates(antigravity, "Gemini", "", union)
	if got[0] != "gemini-3.8-flash-high" {
		t.Fatalf("got %v", got)
	}
	for _, model := range got {
		if model == "gemini-3.1-flash-image" {
			t.Fatal("image models must be skipped")
		}
	}
	if got[len(got)-1] != "gemini-3.1-pro-low" && got[len(got)-1] != "gemini-pro-agent" {
		t.Fatalf("Pro models come last: %v", got)
	}
}

func TestAntigravityClaudeGPTPrefersNonThinkingClaude(t *testing.T) {
	got, _ := Candidates(antigravity, "Claude / GPT", "", union)
	if got[0] != "claude-haiku-4-5-20251001" {
		t.Fatalf("got %v", got)
	}
	idx := map[string]int{}
	for i, model := range got {
		idx[model] = i
	}
	if idx["claude-sonnet-4-6"] > idx["gpt-oss-120b-medium"] {
		t.Fatalf("Sonnet comes before GPT-OSS: %v", got)
	}
}

// An override of another quota group is refused. One whose name tells no
// family can be a CPA alias and passes, but is no automatic candidate.
func TestOverrideMustBelongToQuotaGroup(t *testing.T) {
	const gemini, thirdParty = "Gemini", "Claude / GPT"
	list := append([]string{"tab-model", "gemini-claude-opus-4-5"}, union...)
	for _, tc := range []struct {
		group, model string
		ok           bool
	}{
		{gemini, "gemini-3-flash", true},
		{gemini, "gemini-pro-agent", true},
		{gemini, "claude-sonnet-4-6", false},
		{gemini, "gpt-oss-120b-medium", false},
		{gemini, "gemini-claude-opus-4-5", false},
		{gemini, "tab-model", true},
		{thirdParty, "claude-opus-4-6-thinking", true},
		{thirdParty, "gpt-oss-120b-medium", true},
		{thirdParty, "gemini-3-flash", false},
		{thirdParty, "gemini-claude-opus-4-5", true},
		{thirdParty, "tab-model", true},
	} {
		got, err := Candidates(antigravity, tc.group, tc.model, list)
		if (err == nil) != tc.ok || tc.ok && !reflect.DeepEqual(got, []string{tc.model}) {
			t.Errorf("%s for %s: got %v %v", tc.model, tc.group, got, err)
		}
	}
	for _, group := range []string{gemini, thirdParty} {
		got, err := Candidates(antigravity, group, "", list)
		if err != nil {
			t.Fatal(err)
		}
		for _, model := range got {
			if err := CheckGroup(antigravity, group, model); err != nil || model == "tab-model" {
				t.Errorf("automatic candidate %s of %s: %v", model, group, err)
			}
		}
	}
}

func TestOverrideMustExist(t *testing.T) {
	if got, err := Candidates(codex, "", "gpt-6-sol", union); err != nil || !reflect.DeepEqual(got, []string{"gpt-6-sol"}) {
		t.Fatalf("got %v %v", got, err)
	}
	if _, err := Candidates(codex, "", "missing", union); err == nil {
		t.Fatal("unknown override must fail")
	}
}
