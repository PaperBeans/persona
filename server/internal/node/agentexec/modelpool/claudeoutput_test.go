package modelpool

import (
	"strings"
	"testing"
)

func TestClaudeResultOfACheck(t *testing.T) {
	ok := "banner from zshrc\n" + `{"type":"result","subtype":"success","is_error":false,"duration_ms":2310,"result":"ok",` +
		`"modelUsage":{"vendor/model-a":{"inputTokens":12},"m":{"inputTokens":3}}}`
	r, found := ParseClaudeResult(ok)
	if !found || r.IsError() || r.Result() != "ok" || r.Millis() != 2310 || r.Model() != "vendor/model-a" {
		t.Fatalf("%+v %v", r, found)
	}
	bad := `{"type":"result","subtype":"success","is_error":true,"result":"API Error: 401 invalid API key","duration_ms":800}`
	if r, found := ParseClaudeResult(bad); !found || !r.IsError() || !strings.Contains(r.Result(), "401") {
		t.Fatalf("%+v %v", r, found)
	}
	if _, found := ParseClaudeResult("zsh: command not found: cc_nope"); found {
		t.Fatal("not a result")
	}
	// iTerm's shell integration prints its escape codes (with a "{"-free payload) right before the JSON, no newline.
	marked := "GITSTATUS_LOG_LEVEL=DEBUG\n\x1b]1337;RemoteHost=me@box\x07\x1b]1337;CurrentDir=/Users/me\x07" +
		`{"type":"result","subtype":"success","is_error":false,"duration_ms":3696,"result":"ok","modelUsage":{"m":{}}}`
	if r, found := ParseClaudeResult(marked); !found || r.IsError() || r.Result() != "ok" {
		t.Fatalf("behind escape codes: %+v %v", r, found)
	}
	if _, found := ParseClaudeResult(`progress {"step":1}`); found {
		t.Fatal("a JSON object that is no result")
	}
}

// A check's JSON result line can carry shell-integration escapes around it (claudeResult reads the last JSON object).
func TestClaudeResultIgnoresEscapes(t *testing.T) {
	out := "some banner\n\x1b]1337;RemoteHost=dev@workstation\x07" +
		"{\"result\":\"hello\",\"is_error\":false,\"duration_ms\":12}\x1b[0m\n"
	r, ok := ParseClaudeResult(out)
	if !ok || r.Result() != "hello" || r.IsError() || r.Millis() != 12 {
		t.Fatalf("claudeResult = %+v, ok=%v", r, ok)
	}
}
