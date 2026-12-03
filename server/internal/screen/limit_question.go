package screen

import "strings"

// LimitQuestionStop is the first choice Claude Code offers when a turn stops on a subscription usage limit:
//
//	What do you want to do?
//	❯ 1. Stop and wait for limit to reset
//	  2. Wait here, then continue automatically at <time>
//	  3. Switch to usage credits
const LimitQuestionStop = "Stop and wait for limit to reset"

// LimitQuestionStopSelected reports whether screen shows Claude Code's usage-limit question with its first choice,
// stop and wait, selected: the last ❯ on the screen (the dialog's cursor, under anything quoted above it) is on that
// choice. False for any other screen: another dialog, the input box, or the question with another choice selected
// (someone is answering it at the computer). A launcher switch is what moves the agent off its limit, so the node
// answers this question with that choice when a switch reaches it (#6237), and the assistant lets a switch go on to
// the node when this question is all the agent waits on (#21797): both read the screen with this.
func LimitQuestionStopSelected(screen string) bool {
	selected := ""
	for line := range strings.SplitSeq(Plain(screen), "\n") {
		if l := strings.TrimSpace(line); strings.HasPrefix(l, "❯") {
			selected = l
		}
	}
	return strings.Contains(selected, LimitQuestionStop)
}
