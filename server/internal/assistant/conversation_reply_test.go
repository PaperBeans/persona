package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestConversationReplyQuestion(t *testing.T) {
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"!42 要不要上线，回『上线』我就按顺序做", true},
		{"Would you like me to publish the update?", true},
		{"Shall I proceed?", true},
		{"続けましょうか？", true},
		{"> Shall I proceed?", false},
		{"```text\nShall I proceed?\n```", false},
		{"~~~\n要不要上线\n~~~", false},
		{"Example: `Shall I proceed?`", false},
		{"The previous message said “Shall I proceed?”", false},
		{"引用：「要不要上线？」", false},
		{"    Shall I proceed?", false},
		{"难道你要不要上线还不清楚吗？", false},
		{"Wouldn't it be odd to ask shall I proceed?", false},
		{"The update is deployed.", false},
		{"Why would you like me to publish this?", false},
	} {
		t.Run(tc.text, func(t *testing.T) {
			if got := conversationReplyQuestion(tc.text); (got != "") != tc.want {
				t.Fatalf("question=%q, want present=%v", got, tc.want)
			}
		})
	}
}

func conversationReplyRig(t *testing.T, extra ...proto.Item) (*Service, *fakeHub) {
	t.Helper()
	s, f := workService(t)
	c := stopped("lead", "Shall I publish the update?")
	c.Assistant, c.UpdatedAt = true, time.Now().UTC()
	f.sessions["box"] = []proto.Session{c}
	f.answerNode(DeviceSessionItems, func(string, json.RawMessage) (any, error) {
		items := []proto.Item{{Role: "user", Kind: proto.KindText, Text: "Check the update."}}
		items = append(items, extra...)
		items = append(items, proto.Item{Role: "assistant", Kind: proto.KindText, Text: c.LastText})
		return map[string]any{"items": items}, nil
	})
	return s, f
}

func TestConversationReplyFallbackLifecycle(t *testing.T) {
	s, _ := conversationReplyRig(t)
	ctx := context.Background()
	s.conversationReplySettled(ctx, "box", "lead")
	cards := s.workCards()
	if len(cards) != 1 || cards[0].Summary == "" || len(cards[0].Questions) != 1 || len(cards[0].Questions[0].Options) != 0 {
		t.Fatalf("fallback missing or invented choices: %+v", cards)
	}
	if !cards[0].Private || s.internalCard(cards[0]) {
		t.Fatal("inferred ask can be delegated")
	}
	s.conversationReplySettled(ctx, "box", "lead")
	if len(s.workCards()) != 1 {
		t.Fatal("duplicate fallback")
	}
	if s.conversationReplyReminder("box", "lead", "en") == "" {
		t.Fatal("assistant was not reminded")
	}
	s.UserSpoke(ctx, SessionRef{MachineID: "box", SessionID: "lead"})
	if len(s.workCards()) != 0 {
		t.Fatal("user reply did not withdraw fallback")
	}
	if got := s.conversationReplyReminder("box", "lead", "en"); got != "" {
		t.Fatalf("answered fallback still prompts for a card: %s", got)
	}
	s.conversationReplySettled(ctx, "box", "lead")
	if len(s.workCards()) != 0 {
		t.Fatal("old transcript resurrected a replied question")
	}
}

func TestConversationReplyStructuredCardSuppressesFallback(t *testing.T) {
	for _, name := range []string{"ask_user", "task_review"} {
		for _, failed := range []bool{false, true} {
			t.Run(name+map[bool]string{true: " rejected", false: " accepted"}[failed], func(t *testing.T) {
				s, _ := conversationReplyRig(t,
					proto.Item{Kind: "tool_use", ToolName: name, ToolUseID: "call", ToolInput: json.RawMessage(`{"verdict":"needs_user"}`)},
					proto.Item{Kind: "tool_result", ToolUseID: "call", IsError: failed})
				s.conversationReplySettled(context.Background(), "box", "lead")
				if got := len(s.workCards()); (got == 1) != failed {
					t.Fatalf("cards=%d failed=%v", got, failed)
				}
			})
		}
	}
}

func TestConversationReplyReplacementAndRestart(t *testing.T) {
	s, f := conversationReplyRig(t)
	ctx := context.Background()
	s.conversationReplySettled(ctx, "box", "lead")
	e := entryOf(t, s, "lead")
	// Restoring the durable work entry uses the same card ID and owner boundary.
	ix, keep := s.cardBack(s.newWorkView(ctx), e, time.Now())
	if !keep || ix == nil || ix.ID != e.InteractionID || !ix.Private {
		t.Fatalf("restored=%+v keep=%v", ix, keep)
	}
	_, err := s.toolAskUser(ctx, "box", "lead", json.RawMessage(`{"questions":[{"question":"Publish the update?"}],"why_owner":"irreversible","wait":false}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.workCards()) != 0 {
		t.Fatal("replacement ask_user did not remove fallback")
	}
	if got := s.conversationReplyReminder("box", "lead", "en"); got != "" {
		t.Fatalf("replaced fallback still prompts for a card: %s", got)
	}
	if len(s.pendingQuestions()) != 1 {
		t.Fatal("replacement card missing")
	}
	_ = f
}

func TestGoldenConversationReplyReminder(t *testing.T) {
	for _, lang := range []string{"en", "zh-Hans", "ja"} {
		golden(t, "conversation_reply."+lang, prompts.RenderConversationReplyReminder(lang))
	}
}

func TestConversationReplyTurnEnded(t *testing.T) {
	s, _ := conversationReplyRig(t)
	s.TurnEnded(context.Background(), SessionRef{MachineID: "box", SessionID: "lead"})
	waitFor(t, "prose-only question after turn ended", func() bool { return len(s.workCards()) == 1 })
}

func TestConversationReplyBackgroundTurnDoesNotAnswer(t *testing.T) {
	s, f := conversationReplyRig(t)
	ctx := context.Background()
	s.conversationReplySettled(ctx, "box", "lead")
	s.workStarted(ctx, "box", "lead", time.Now())
	if len(s.workCards()) != 1 {
		t.Fatal("background turn withdrew unanswered question")
	}
	f.mu.Lock()
	f.sessions["box"][0].UpdatedAt = time.Now().Add(time.Minute)
	f.mu.Unlock()
	s.cardTick(ctx, s.newWorkView(ctx), [2]string{"box", "lead"}, time.Now())
	if len(s.workCards()) != 1 {
		t.Fatal("background completion withdrew unanswered question")
	}
}

func TestConversationReplyPersistsAndDelivers(t *testing.T) {
	_, f := conversationReplyRig(t)
	st := &workMemStore{}
	s := newServiceOn(t, f, st)
	ctx := context.Background()
	if err := st.PutSetting(ctx, settingsKey, map[string]any{"main": "main", "machine_id": "server", "main_machine_id": "server"}); err != nil {
		t.Fatal(err)
	}
	s.conversationReplySettled(ctx, "box", "lead")
	cards := s.workCards()
	if len(cards) != 1 {
		t.Fatalf("cards=%+v", cards)
	}
	id := cards[0].ID
	restarted := newServiceOn(t, f, st)
	snap := restarted.snapshot(ctx)
	found := false
	for _, ix := range snap.Interactions {
		if ix.ID == id {
			found = true
			if !ix.Private {
				t.Fatal("lost owner boundary after restart")
			}
			if ix.FoldedUnder != "main" || ix.FoldedUnderMachineID != "server" || ix.SessionID != "lead" || ix.MachineID != "box" {
				t.Fatalf("request home or answer target lost: %+v", ix)
			}
		}
	}
	if !found {
		t.Fatal("fallback not restored into the App snapshot")
	}
	answerCard(t, restarted, id, proto.Resolution{Answers: map[string]string{cards[0].Questions[0].Question: "Please keep it local."}})
	if len(restarted.workCards()) != 0 {
		t.Fatal("answered fallback still pending")
	}
	if got := f.sentToAgents(); len(got) != 1 {
		t.Fatalf("answer delivered %d times: %v", len(got), got)
	}
}

func TestConversationReplyLateReadCannotResurrect(t *testing.T) {
	s, f := conversationReplyRig(t)
	f.answerNode(DeviceSessionItems, func(string, json.RawMessage) (any, error) {
		s.clearConversationReply(context.Background(), "box", "lead")
		return map[string]any{"items": []proto.Item{{Role: "assistant", Kind: proto.KindText, Text: "Shall I proceed?"}}}, nil
	})
	s.conversationReplySettled(context.Background(), "box", "lead")
	if len(s.workCards()) != 0 {
		t.Fatal("late transcript read resurrected a replied ask")
	}
}

// Identical words delivered by another conversation are not the owner's reply.
// Exercise the real relay transport and turn-start hook before the native spoke.
func TestConversationReplyRelayPreservesButNativeUserClears(t *testing.T) {
	s, f := conversationReplyRig(t)
	ctx := context.Background()
	ref := SessionRef{MachineID: "box", SessionID: "lead"}
	s.conversationReplySettled(ctx, ref.MachineID, ref.SessionID)
	cards := s.workCards()
	if len(cards) != 1 {
		t.Fatalf("setup cards = %+v", cards)
	}
	id := cards[0].ID
	var source proto.MessageSource
	var tiedToUser bool
	f.mu.Lock()
	f.known[ref.SessionID] = true
	f.onAssistantSend = func(_ *fakeHub, params map[string]any) {
		raw, err := json.Marshal(params["message_source"])
		if err == nil {
			_ = json.Unmarshal(raw, &source)
		}
		_, tiedToUser = params["client_msg_id"]
	}
	f.mu.Unlock()
	_, _, err := s.sendRelay(ctx, ref.MachineID, ref.SessionID, relayMsg{
		From: "other-conversation", FromTitle: "Planning", Tool: "conversation_send", Text: "No", At: time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if source.Kind != proto.SourceConversation || source.ConversationID != "other-conversation" || tiedToUser {
		t.Fatalf("relay lost its non-user provenance: source=%+v tiedToUser=%v", source, tiedToUser)
	}
	s.TurnStarted(ctx, ref)
	if got := s.workCards(); len(got) != 1 || got[0].ID != id {
		t.Fatalf("relayed No withdrew or replaced the fallback: %+v", got)
	}
	// UserSpoke is the hub event for native app/browser input, never relay delivery.
	s.UserSpoke(ctx, ref)
	if got := s.workCards(); len(got) != 0 {
		t.Fatalf("native user input did not withdraw the fallback: %+v", got)
	}
	if e := entryOf(t, s, ref.SessionID); e.InteractionID != "" || !e.Work.Deferred {
		t.Fatalf("native withdrawal was not recorded: %+v", e)
	}
}

func TestConversationReplyReminderRequiresActiveFallbackAfterRestart(t *testing.T) {
	for _, withdrawn := range []string{"answered", "missing interaction", "deferred"} {
		t.Run(withdrawn, func(t *testing.T) {
			_, f := conversationReplyRig(t)
			st := &workMemStore{}
			s := newServiceOn(t, f, st)
			ctx := context.Background()
			s.conversationReplySettled(ctx, "box", "lead")
			if s.conversationReplyReminder("box", "lead", "en") == "" {
				t.Fatal("active fallback has no reminder")
			}
			switch withdrawn {
			case "answered":
				s.UserSpoke(ctx, SessionRef{MachineID: "box", SessionID: "lead"})
			default:
				e := entryOf(t, s, "lead")
				if withdrawn == "missing interaction" {
					e.InteractionID = ""
				} else {
					e.Work.Deferred = true
				}
				s.putWork(ctx, e)
			}
			restarted := newServiceOn(t, f, st)
			if !restarted.loadWork(ctx) {
				t.Fatal("work did not reload")
			}
			if got := restarted.conversationReplyReminder("box", "lead", "en"); got != "" {
				t.Fatalf("withdrawn fallback reminder survived restart: %s", got)
			}
		})
	}
}

func TestConversationReplyQuestionRejectsRelaysSummariesAndFragments(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
	}{
		{
			name: "relayed feedback asking another direction to reconfirm",
			text: "- **已转告：** 你的原话原样发给了 Persona 方向，请他们重新确认……还要不要继续。",
		},
		{
			name: "declarative topic summary ending with period",
			text: "自动修复为什么报异常，告警要不要修、要不要把重复的合并成一条。",
		},
		{
			name: "bare markdown list heading without body or options",
			text: "1. **要不要现在就把“清屏 + 新 iOS 包”推下去**：",
		},
		{
			name: "standalone markdown heading",
			text: "## 要不要继续推进",
		},
		{
			name: "standalone bold heading",
			text: "**根上要不要修**",
		},
		{
			name: "self-directed future plan",
			text: "本轮先记录现状，下轮再判断要不要重试。",
		},
		{
			name: "courtesy closer",
			text: "已经处理完成了。如果有其他问题，要不要随时告诉我。",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := conversationReplyQuestion(tc.text); got != "" {
				t.Fatalf("unexpected fallback question %q for non-question text %q", got, tc.text)
			}
		})
	}
}

func TestConversationReplyQuestionKeepsCompleteParagraphAndOptions(t *testing.T) {
	t.Run("numbered heading with body and options keeps full block", func(t *testing.T) {
		reply := strings.Join([]string{
			"整理完当前状态后，有一件事需要你拍板：",
			"",
			"1. **要不要现在就把“清屏 + 新 iOS 包”推下去**：",
			"   - 主干测试已通过，推下去会直接触发新版本分发。",
			"   - 选项 A：现在推；选项 B：明天上午再推。",
		}, "\n")
		got := conversationReplyQuestion(reply)
		if got == "" {
			t.Fatal("expected fallback question for multi-line prompt")
		}
		for _, want := range []string{"清屏 + 新 iOS 包", "主干测试已通过", "选项 A：现在推", "选项 B：明天上午再推"} {
			if !strings.Contains(got, want) {
				t.Fatalf("fallback truncated context, missing %q in %q", want, got)
			}
		}
		if strings.Contains(got, "**") {
			t.Fatalf("expected clean plain text without raw bold markers, got %q", got)
		}
	})

	t.Run("relay notice followed by real question ignores relay and keeps real question block", func(t *testing.T) {
		reply := strings.Join([]string{
			"- **已转告：** 你的原话原样发给了 Persona 方向，请他们重新确认……还要不要继续。",
			"",
			"另外有一个决策需要你确认：",
			"要不要现在就把“清屏 + 新 iOS 包”推下去？",
			"- 现在推：立刻打新包并发布",
			"- 明天再推：先观察主干一晚",
		}, "\n")
		got := conversationReplyQuestion(reply)
		if got == "" {
			t.Fatal("expected fallback question for real question after relay")
		}
		if strings.Contains(got, "已转告") {
			t.Fatalf("fallback mistakenly picked relay line: %q", got)
		}
		for _, want := range []string{"清屏 + 新 iOS 包", "现在推", "明天再推"} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %q in %q", want, got)
			}
		}
	})

	t.Run("direct question followed by numbered options keeps all options", func(t *testing.T) {
		reply := strings.Join([]string{
			"要不要现在就把“清屏 + 新 iOS 包”推下去？",
			"1. 现在推：立刻构建并分发",
			"2. 明天推：先观察主干一晚",
		}, "\n")
		got := conversationReplyQuestion(reply)
		for _, want := range []string{"清屏 + 新 iOS 包", "1. 现在推", "2. 明天推"} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %q in %q", want, got)
			}
		}
	})

	t.Run("colon-ended request followed by numbered options keeps full block", func(t *testing.T) {
		reply := strings.Join([]string{
			"目前有两个方案供选择，请你确认：",
			"1. 现在就把“清屏 + 新 iOS 包”推下去",
			"2. 等明天上午窗口再发",
		}, "\n")
		got := conversationReplyQuestion(reply)
		for _, want := range []string{"请你确认", "1. 现在就把", "2. 等明天上午窗口再发"} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %q in %q", want, got)
			}
		}
	})

	t.Run("direct question with blank line before option list keeps options", func(t *testing.T) {
		reply := strings.Join([]string{
			"要不要现在就把“清屏 + 新 iOS 包”推下去？",
			"",
			"- 现在推：立刻构建并分发",
			"- 明天推：先观察主干一晚",
		}, "\n")
		got := conversationReplyQuestion(reply)
		for _, want := range []string{"清屏 + 新 iOS 包", "现在推", "明天推"} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %q in %q", want, got)
			}
		}
	})
}

func TestConversationReplyFormalCardInTurnSuppressesFallback(t *testing.T) {
	cases := []struct {
		name  string
		items []proto.Item
	}{
		{
			name: "single underscore MCP ask_user",
			items: []proto.Item{
				{Kind: proto.KindToolUse, ToolName: "mcp_persona_ask_user", ToolUseID: "call1"},
				{Kind: proto.KindToolResult, ToolUseID: "call1", IsError: false},
			},
		},
		{
			name: "scoped single underscore MCP task_review needs_user",
			items: []proto.Item{
				{Kind: proto.KindToolUse, ToolName: "mcp_persona_0c671287_task_review", ToolUseID: "call2", ToolInput: json.RawMessage(`{"verdict":"needs_user"}`)},
				{Kind: proto.KindToolResult, ToolUseID: "call2", IsError: false},
			},
		},
		{
			name: "native AskUserQuestion",
			items: []proto.Item{
				{Kind: proto.KindToolUse, ToolName: "AskUserQuestion", ToolUseID: "call3"},
				{Kind: proto.KindToolResult, ToolUseID: "call3", IsError: false},
			},
		},
		{
			name: "clipped task_review needs_user input",
			items: []proto.Item{
				{Kind: proto.KindToolUse, ToolName: "mcp__persona__task_review", ToolUseID: "call4", ToolInput: json.RawMessage(`{"_clipped":true,"preview":"{\"verdict\":\"needs_user\",\"reason\":\"long..."}`)},
				{Kind: proto.KindToolResult, ToolUseID: "call4", IsError: false},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := conversationReplyRig(t, tc.items...)
			s.conversationReplySettled(context.Background(), "box", "lead")
			if cards := s.workCards(); len(cards) != 0 {
				t.Fatalf("formal card %s did not suppress fallback: %+v", tc.name, cards)
			}
		})
	}

	t.Run("manager-recorded ask_user suppresses same-turn prose restatement even without tool items", func(t *testing.T) {
		s, f := conversationReplyRig(t)
		ctx := context.Background()
		_, err := s.toolAskUser(ctx, "box", "lead", json.RawMessage(`{"questions":[{"question":"Push now?"}],"why_owner":"irreversible","wait":false}`))
		if err != nil {
			t.Fatal(err)
		}
		// Simulate the card already being answered/cleared before settle, while the turn's prose restates the question.
		s.questions.mu.Lock()
		clear(s.questions.m)
		s.questions.mu.Unlock()
		f.mu.Lock()
		f.sessions["box"][0].PendingInteractions = 0
		f.mu.Unlock()

		s.conversationReplySettled(ctx, "box", "lead")
		if cards := s.workCards(); len(cards) != 0 {
			t.Fatalf("same-turn ask_user did not suppress fallback: %+v", cards)
		}

		// A fresh user turn that only asks in prose should still produce a fallback card.
		s.UserSpoke(ctx, SessionRef{MachineID: "box", SessionID: "lead"})
		f.mu.Lock()
		f.sessions["box"][0].UpdatedAt = time.Now().UTC().Add(time.Minute)
		f.mu.Unlock()
		s.conversationReplySettled(ctx, "box", "lead")
		if cards := s.workCards(); len(cards) != 1 {
			t.Fatalf("next prose-only turn failed to create fallback: %+v", cards)
		}
	})

	t.Run("manager-recorded task_review needs_user suppresses same-turn prose restatement", func(t *testing.T) {
		s, f, todo := newSupervisedService(t)
		waitsForReview(t, s, f, todo.ID, "Two options: ship now or tomorrow.")
		ctx := context.Background()
		c := stopped("conv1", "Should we ship the build now?")
		c.Assistant, c.UpdatedAt = true, time.Now().UTC()
		f.mu.Lock()
		replaced := false
		for i := range f.sessions["server"] {
			if f.sessions["server"][i].SessionID == "conv1" {
				f.sessions["server"][i] = c
				replaced = true
				break
			}
		}
		if !replaced {
			f.sessions["server"] = append(f.sessions["server"], c)
		}
		f.mu.Unlock()
		f.answerNode(DeviceSessionItems, func(string, json.RawMessage) (any, error) {
			return map[string]any{"items": []proto.Item{
				{Role: "user", Kind: proto.KindText, Text: "Review the task."},
				{Role: "assistant", Kind: proto.KindText, Text: "要不要现在就把“清屏 + 新 iOS 包”推下去？"},
			}}, nil
		})
		if _, err := reviewErr(s, todo.ID, rolloutDecision()); err != nil {
			t.Fatalf("task_review needs_user failed: %v", err)
		}
		s.conversationReplySettled(ctx, "server", "conv1")
		if cards := s.workCards(); len(cards) != 0 {
			t.Fatalf("same-turn task_review needs_user did not suppress fallback: %+v", cards)
		}
		// Repeated settle on the same turn stays suppressed.
		s.conversationReplySettled(ctx, "server", "conv1")
		if cards := s.workCards(); len(cards) != 0 {
			t.Fatalf("repeated settle on same turn produced fallback: %+v", cards)
		}
		// A later turn without UserSpoke/TurnStarted retires the earlier turn's marker and creates a fallback.
		f.mu.Lock()
		for i := range f.sessions["server"] {
			if f.sessions["server"][i].SessionID == "conv1" {
				f.sessions["server"][i].UpdatedAt = c.UpdatedAt.Add(time.Minute)
			}
		}
		f.mu.Unlock()
		s.conversationReplySettled(ctx, "server", "conv1")
		if cards := s.workCards(); len(cards) != 1 {
			t.Fatalf("later prose-only turn was wrongly suppressed by prior turn formal ask: %+v", cards)
		}
	})
}

func TestConversationReplyCardIncludesSourceContext(t *testing.T) {
	_, f := conversationReplyRig(t)
	st := &workMemStore{}
	s := newServiceOn(t, f, st)
	ctx := context.Background()
	if err := st.PutSetting(ctx, settingsKey, map[string]any{"main": "main", "machine_id": "server", "main_machine_id": "server"}); err != nil {
		t.Fatal(err)
	}
	reply := strings.Join([]string{
		"1. **要不要现在就把“清屏 + 新 iOS 包”推下去**：",
		"   - 方案 A：现在推，立刻验证",
		"   - 方案 B：明天上午再推",
	}, "\n")
	f.mu.Lock()
	f.sessions["box"][0].Title = "Persona Direction"
	f.sessions["box"][0].LastText = reply
	f.mu.Unlock()
	f.answerNode(DeviceSessionItems, func(string, json.RawMessage) (any, error) {
		return map[string]any{"items": []proto.Item{
			{Role: "user", Kind: proto.KindText, Text: "Status?"},
			{Role: "assistant", Kind: proto.KindText, Text: reply},
		}}, nil
	})

	s.conversationReplySettled(ctx, "box", "lead")
	cards := s.workCards()
	if len(cards) != 1 {
		t.Fatalf("expected 1 fallback card, got %+v", cards)
	}
	card := cards[0]
	if card.SessionTitle != "Persona Direction" {
		t.Fatalf("SessionTitle=%q, want %q", card.SessionTitle, "Persona Direction")
	}
	if card.FoldedUnder != "main" || card.SessionID != "lead" {
		t.Fatalf("unexpected routing: folded_under=%q session_id=%q", card.FoldedUnder, card.SessionID)
	}
	if len(card.Questions) != 1 {
		t.Fatalf("Questions=%+v", card.Questions)
	}
	if !strings.Contains(card.Questions[0].Header, "Persona Direction") {
		t.Fatalf("Question.Header=%q does not identify source conversation", card.Questions[0].Header)
	}
	for _, want := range []string{"清屏 + 新 iOS 包", "方案 A", "方案 B"} {
		if !strings.Contains(card.Questions[0].Question, want) {
			t.Fatalf("Question=%q missing %q", card.Questions[0].Question, want)
		}
	}
}
