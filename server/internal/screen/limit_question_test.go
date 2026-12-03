package screen

import (
	"strings"
	"testing"
)

// Claude Code's usage-limit question counts only with stop and wait selected; any other screen does not (#21797).
func TestLimitQuestionStopSelected(t *testing.T) {
	q := fixture(t, "claude-limit-question.txt")
	if !LimitQuestionStopSelected(q) {
		t.Fatal("the question with stop and wait selected")
	}
	if !LimitQuestionStopSelected("\x1b[36m   ❯ 1. Stop and wait for limit to reset\x1b[0m\n     3. Switch to usage credits") {
		t.Error("the question drawn in color")
	}
	wait := strings.Replace(strings.Replace(q, "❯ 1.", "  1.", 1), "  2. Wait here", "❯ 2. Wait here", 1)
	if LimitQuestionStopSelected(wait) {
		t.Error("with the wait in the terminal selected")
	}
	credits := strings.Replace(strings.Replace(q, "❯ 1.", "  1.", 1), "  3. Switch", "❯ 3. Switch", 1)
	if LimitQuestionStopSelected(credits) {
		t.Error("with the usage credits selected")
	}
	// The choice quoted above another dialog: the cursor is on that dialog.
	other := q + "\n" + fixture(t, "claude-2.1.312-trust-162.txt")
	if LimitQuestionStopSelected(other) {
		t.Error("another dialog under the quoted question")
	}
	for _, name := range []string{"claude-2.1.312-empty-162.txt", "claude-2.1.312-trust-162.txt", "claude-2.1.312-model-picker-162.txt",
		"claude-2.1.316-danger-rm-120.txt"} {
		if LimitQuestionStopSelected(fixture(t, name)) {
			t.Errorf("%s", name)
		}
	}
}
