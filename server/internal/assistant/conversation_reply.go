package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

const (
	conversationReplyBy        = "conversation_reply"
	conversationReplyMaxRunes  = 600
	formalAskSuppressionWindow = 2 * time.Hour
)

type formalAskEntry struct {
	at     time.Time
	turnAt time.Time
}

type replyBlock struct {
	lines  []string
	isList bool
	// trailingBlank records whether a blank line separated this block from the next.
	trailingBlank bool
}

// conversationReplyQuestion extracts complete question blocks only when the reply
// directly waits on the user's decision. Relays, status reports, declarative summaries,
// standalone headings, self-directed plans, and bare truncated list headers are ignored.
func conversationReplyQuestion(reply string) string {
	blocks := parseReplyBlocks(reply)
	if len(blocks) == 0 {
		return ""
	}
	var matched []string
	for i := 0; i < len(blocks); i++ {
		if !blockAsksUser(blocks[i]) {
			// A single colon-terminated user-directed prompt (e.g. "Please confirm:")
			// is only valid when immediately followed by option items; attach them first.
			if !(len(blocks[i].lines) == 1 && blockHeaderExpectsBody(blocks[i].lines[0]) &&
				i+1 < len(blocks) && isOptionFollowupBlock(blocks[i+1]) &&
				!isRelayOrStatusBlock(blocks[i]) &&
				lineAsksUserDirectly(conversationReplyUnquoted(stripInlineEmphasis(stripListMarker(blocks[i].lines[0]))), true)) {
				continue
			}
		}
		lines := append([]string(nil), blocks[i].lines...)
		// Attach immediately following option items (bullet or numbered, allowing one
		// blank line between the question and its options, never crossing a blank line after options).
		attachedOptions := 0
		for i+1 < len(blocks) && isOptionFollowupBlock(blocks[i+1]) {
			if attachedOptions > 0 && blocks[i].trailingBlank {
				break
			}
			lines = append(lines, blocks[i+1].lines...)
			attachedOptions++
			i++
		}
		// If the question block is a single brief line and the immediately preceding
		// block is a short non-relay lead-in ending with a colon, include that lead-in.
		if len(lines) == 1 && len(matched) == 0 && i > 0 && isContextLeadBlock(blocks[i-1]) {
			lines = append(append([]string(nil), blocks[i-1].lines...), lines...)
		}
		cleaned := formatFallbackBlock(lines)
		if cleaned != "" {
			matched = append(matched, cleaned)
		}
	}
	if len(matched) == 0 {
		return ""
	}
	return clipFallbackLines(strings.Join(matched, "\n\n"), conversationReplyMaxRunes)
}

// parseReplyBlocks splits reply into paragraph and list-item blocks while skipping
// fenced code blocks, blockquotes, Markdown headings, horizontal rules, tables, and
// top-level indented code blocks.
func parseReplyBlocks(reply string) []replyBlock {
	rawLines := strings.Split(reply, "\n")
	var blocks []replyBlock
	var cur *replyBlock
	var fence string

	flush := func(trailingBlank bool) {
		if cur != nil && len(cur.lines) > 0 {
			cur.trailingBlank = trailingBlank
			blocks = append(blocks, *cur)
		}
		cur = nil
	}

	for _, raw := range rawLines {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			marker := trimmed[:3]
			if fence == "" {
				flush(false)
				fence = marker
			} else if marker == fence {
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		if trimmed == "" {
			flush(true)
			continue
		}
		if strings.HasPrefix(trimmed, ">") || isMarkdownHeading(trimmed) || isHorizontalRule(trimmed) || isMarkdownTableRow(trimmed) {
			flush(false)
			continue
		}
		indent := leadingIndentWidth(raw)
		// Inside a list item block, indented continuations (including 4-space nested
		// sub-bullets) belong to the item rather than an indented code block.
		if cur != nil && cur.isList {
			if indent >= 2 {
				cur.lines = append(cur.lines, trimmed)
				continue
			}
			// A numbered list header ending with ":" followed directly by unindented
			// bullet options or explanatory text stays attached to that question block.
			if blockHeaderExpectsBody(cur.lines[len(cur.lines)-1]) && !isNumberedListItem(trimmed) {
				cur.lines = append(cur.lines, trimmed)
				continue
			}
		} else if indent >= 4 || strings.HasPrefix(raw, "\t") {
			flush(false)
			continue
		}

		if isListItemLine(trimmed) {
			// A bullet option list following a colon-terminated paragraph stays attached
			// as part of the same question block.
			if cur != nil && !cur.isList && blockHeaderExpectsBody(cur.lines[len(cur.lines)-1]) && !isNumberedListItem(trimmed) {
				cur.lines = append(cur.lines, trimmed)
				continue
			}
			flush(false)
			cur = &replyBlock{lines: []string{trimmed}, isList: true}
			continue
		}

		if cur != nil && cur.isList {
			// Non-indented ordinary text after a finished list item starts a new paragraph.
			flush(false)
		}
		if cur == nil {
			cur = &replyBlock{lines: []string{trimmed}}
		} else {
			cur.lines = append(cur.lines, trimmed)
		}
	}
	flush(false)
	return blocks
}

func leadingIndentWidth(raw string) int {
	n := 0
	for _, r := range raw {
		switch r {
		case ' ':
			n++
		case '\t':
			n += 4
		default:
			return n
		}
	}
	return n
}

func isMarkdownHeading(line string) bool {
	if !strings.HasPrefix(line, "#") {
		return false
	}
	i := 0
	for i < len(line) && line[i] == '#' {
		i++
	}
	return i <= 6 && i < len(line) && line[i] == ' '
}

func isStandaloneEmphasisHeading(line string) bool {
	trimmed := strings.TrimSpace(line)
	if len(trimmed) < 4 {
		return false
	}
	if strings.HasPrefix(trimmed, "**") && strings.HasSuffix(trimmed, "**") && strings.Count(trimmed, "**") == 2 {
		return true
	}
	if strings.HasPrefix(trimmed, "__") && strings.HasSuffix(trimmed, "__") && strings.Count(trimmed, "__") == 2 {
		return true
	}
	return false
}

func isHorizontalRule(line string) bool {
	s := strings.ReplaceAll(line, " ", "")
	if len(s) < 3 {
		return false
	}
	ch := s[0]
	if ch != '-' && ch != '*' && ch != '_' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if s[i] != ch {
			return false
		}
	}
	return true
}

func isMarkdownTableRow(line string) bool {
	return strings.HasPrefix(line, "|") && strings.HasSuffix(line, "|") && strings.Count(line, "|") >= 2
}

func isListItemLine(line string) bool {
	return isBulletListItem(line) || isNumberedListItem(line)
}

func isBulletListItem(line string) bool {
	return strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") || strings.HasPrefix(line, "+ ")
}

func isNumberedListItem(line string) bool {
	i := 0
	for i < len(line) && line[i] >= '0' && line[i] <= '9' {
		i++
	}
	if i == 0 || i >= len(line) {
		return false
	}
	rest := line[i:]
	return strings.HasPrefix(rest, ". ") || strings.HasPrefix(rest, ") ") || strings.HasPrefix(rest, "、") // i18n-ignore: matching source prose
}

func stripListMarker(line string) string {
	trimmed := strings.TrimSpace(line)
	if isBulletListItem(trimmed) {
		return strings.TrimSpace(trimmed[2:])
	}
	if isNumberedListItem(trimmed) {
		i := 0
		for i < len(trimmed) && trimmed[i] >= '0' && trimmed[i] <= '9' {
			i++
		}
		rest := trimmed[i:]
		for _, p := range []string{". ", ") ", "、"} { // i18n-ignore: matching source prose
			if strings.HasPrefix(rest, p) {
				return strings.TrimSpace(strings.TrimPrefix(rest, p))
			}
		}
	}
	return trimmed
}

func blockHeaderExpectsBody(line string) bool {
	clean := strings.TrimSpace(stripInlineEmphasis(line))
	return strings.HasSuffix(clean, ":") || strings.HasSuffix(clean, "：") // i18n-ignore: matching source prose
}

func isOptionFollowupBlock(b replyBlock) bool {
	if !b.isList || len(b.lines) == 0 {
		return false
	}
	if len(b.lines) == 1 && blockHeaderExpectsBody(b.lines[0]) {
		return false
	}
	return !isRelayOrStatusBlock(b) && !blockAsksUser(b)
}

func isContextLeadBlock(b replyBlock) bool {
	if b.isList || len(b.lines) != 1 || isRelayOrStatusBlock(b) || blockAsksUser(b) {
		return false
	}
	line := strings.TrimSpace(stripInlineEmphasis(b.lines[0]))
	if len([]rune(line)) > 80 {
		return false
	}
	return strings.HasSuffix(line, ":") || strings.HasSuffix(line, "：") // i18n-ignore: matching source prose
}

func isRelayOrStatusBlock(b replyBlock) bool {
	if len(b.lines) == 0 {
		return false
	}
	lead := strings.ToLower(strings.TrimSpace(stripInlineEmphasis(stripListMarker(b.lines[0]))))
	for _, prefix := range []string{
		"已转告", "已转发", "已告知", "已通知", "已同步", "已发给", "已回复", "已反馈", "已询问", // i18n-ignore: matching source prose
		"已转给", "已转交", "已交给", "已交由", "已请", "已让", "已安排", "已完成", "已确认", "已处理", // i18n-ignore: matching source prose
		"已发送", "已推送", "已记录", "已更新", "进展：", "进展:", "现状：", "现状:", "结果：", "结果:", // i18n-ignore: matching source prose
		"结论：", "结论:", "摘要：", "摘要:", "总结：", "总结:", // i18n-ignore: matching source prose
		"relayed", "forwarded", "notified", "informed", "passed along", "sent to ", "told ",
		"asked them", "status:", "update:", "summary:", "done:", "completed:",
		"伝えました", "共有しました", "連絡しました", "転送しました", // i18n-ignore: matching source prose
	} {
		if strings.HasPrefix(lead, prefix) {
			return true
		}
	}
	return false
}

func blockAsksUser(b replyBlock) bool {
	if len(b.lines) == 0 {
		return false
	}
	// A lone bold/underline heading line (e.g. **根上要不要修**) is a section title, not a prompt.
	if len(b.lines) == 1 && isStandaloneEmphasisHeading(b.lines[0]) {
		return false
	}
	// A bare list or heading line ending in ":" with no explanatory body or options is a fragment.
	if len(b.lines) == 1 && blockHeaderExpectsBody(b.lines[0]) {
		return false
	}
	if isRelayOrStatusBlock(b) {
		return false
	}
	hasBody := len(b.lines) > 1
	for i, raw := range b.lines {
		unquoted := conversationReplyUnquoted(stripInlineEmphasis(stripListMarker(raw)))
		if unquoted == "" {
			continue
		}
		if lineAsksUserDirectly(unquoted, i == 0 && hasBody) {
			return true
		}
	}
	return false
}

func lineAsksUserDirectly(line string, isMultiLineHeader bool) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	for _, word := range []string{
		"难道", "岂", "反问", "不是吗", // i18n-ignore: matching source prose
		"isn't", "wouldn't", "why would", "surely",
	} {
		if strings.Contains(lower, word) {
			return false
		}
	}
	for _, phrase := range []string{
		"如果有其他问题", "如果有任何问题", "如有其他问题", "如有任何问题", "有需要随时告诉我", "随时告诉我", "还有什么需要帮", "还有什么可以帮", // i18n-ignore: matching source prose
		"let me know if you have any", "feel free to ask", "feel free to reach out", "anything else i can help",
	} {
		if strings.Contains(lower, phrase) {
			return false
		}
	}
	for _, phrase := range []string{
		"请他们", "让他们", "问他们", "等他们", "由他们", "向他们", "给他们", "发给了", "转给了", "交给了", // i18n-ignore: matching source prose
		"asked them to", "for them to confirm", "waiting for them", "let them decide",
	} {
		if strings.Contains(lower, phrase) {
			return false
		}
	}
	for _, phrase := range []string{
		"再决定要不要", "再判断要不要", "再看要不要", "再评估要不要", "再考虑要不要", "下轮再", "之后再决定", "先观察再", // i18n-ignore: matching source prose
		"will decide whether", "check later whether", "decide later whether",
	} {
		if strings.Contains(lower, phrase) {
			return false
		}
	}

	// Explicit user-addressed decision requests.
	for _, phrase := range []string{
		"是否需要我", "你是否同意", "请你确认", "请确认是否", "需要你确认", "需要你决定", "需要你拍板", // i18n-ignore: matching source prose
		"等你确认", "等你拍板", "由你决定", "你看要不要", "你觉得要不要", "请问要不要", // i18n-ignore: matching source prose
		"would you like me to ", "do you want me to ", "shall i ", "should i ",
		"please confirm whether ", "can you confirm whether ", "could you confirm whether ",
		"which option do you prefer", "please let me know whether ",
		"してもよいですか", "ましょうか", "よろしいですか", "どうしますか", "確認いただけますか", // i18n-ignore: matching source prose
	} {
		if strings.Contains(lower, phrase) {
			return true
		}
	}

	// Broader choice triggers (such as "要不要" or "should we") require a real question
	// signal: question mark, explicit reply cue, or a multi-line prompt header with body/options.
	hasChoiceCue := false
	for _, cue := range []string{"要不要", "should we ", "do you want to "} { // i18n-ignore: matching source prose
		if strings.Contains(lower, cue) {
			hasChoiceCue = true
			break
		}
	}
	if !hasChoiceCue {
		return false
	}
	if strings.ContainsAny(trimmed, "?？") { // i18n-ignore: matching source prose
		return true
	}
	if isMultiLineHeader && blockHeaderExpectsBody(trimmed) {
		return true
	}
	for _, cue := range []string{"回「", "回『", "回复", "请回复", "告诉我", "你选", "你倾向"} { // i18n-ignore: matching source prose
		if strings.Contains(lower, cue) {
			return true
		}
	}
	return false
}

func stripInlineEmphasis(s string) string {
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")
	return s
}

func formatFallbackBlock(lines []string) string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		clean := strings.TrimSpace(stripInlineEmphasis(line))
		if clean != "" {
			out = append(out, clean)
		}
	}
	return strings.Join(out, "\n")
}

func clipFallbackLines(text string, maxRunes int) string {
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return text
	}
	cut := strings.TrimRightFunc(string(runes[:maxRunes-1]), unicode.IsSpace)
	return cut + "…"
}

func conversationReplySource(c proto.Session) string {
	if title := strings.TrimSpace(transcript.Title(c.Title)); title != "" && title != "Claude Code" && title != "." {
		return title
	}
	if c.Assistant {
		return "Persona"
	}
	if label := strings.TrimSpace(agentLabel(c)); label != "" && label != "." {
		return label
	}
	return "Persona"
}

func conversationReplyHeader(lang i18n.Lang, source string) string {
	if source != "" {
		return workT(lang, "conversation_reply_from", i18n.Args{"source": source})
	}
	return workT(lang, "conversation_reply")
}

// decisionCardInTurn checks successful tool results across canonical, legacy, and
// single-underscore MCP tool names as well as native question tools. A rejected tool
// call cannot make an otherwise invisible question safe.
func decisionCardInTurn(items []proto.Item) bool {
	calls := map[string]bool{}
	for _, it := range items {
		if it.ToolName != "" && it.ToolUseID != "" {
			switch canonicalConversationTool(it.ToolName) {
			case "ask_user", "AskUserQuestion", "request_user_input":
				calls[it.ToolUseID] = true
			case "task_review":
				if taskReviewInputNeedsUser(it.ToolInput) {
					calls[it.ToolUseID] = true
				}
			}
		}
		if it.Kind == proto.KindToolResult && !it.IsError && calls[it.ToolUseID] {
			return true
		}
	}
	return false
}

func canonicalConversationTool(name string) string {
	if tool := compat.MCPToolIdentity(name); tool != name {
		return tool
	}
	if strings.HasSuffix(name, "__ask_user") {
		return "ask_user"
	}
	if strings.HasSuffix(name, "__task_review") {
		return "task_review"
	}
	return name
}

func taskReviewInputNeedsUser(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var a struct {
		Verdict string `json:"verdict"`
	}
	if json.Unmarshal(raw, &a) == nil && a.Verdict != "" {
		return a.Verdict == reviewNeedsUser
	}
	// Clipped tool inputs wrap truncated JSON in a preview string; check the escaped/plain verdict field.
	s := string(raw)
	return strings.Contains(s, `"verdict":"`+reviewNeedsUser+`"`) ||
		strings.Contains(s, `\"verdict\":\"`+reviewNeedsUser+`\"`) ||
		strings.Contains(s, `"verdict": "`+reviewNeedsUser+`"`) ||
		strings.Contains(s, `\"verdict\": \"`+reviewNeedsUser+`\"`)
}

// conversationReplySettled uses the completed transcript, then rechecks the turn
// under the work generation lock so a late read cannot resurrect a replied ask.
func (s *Service) conversationReplySettled(ctx context.Context, machine, sid string) {
	c, ok := s.session(ctx, machine, sid)
	if !ok || !c.Assistant || c.Archived || c.Starting || c.TurnError != "" ||
		c.Status != proto.StatusDone && c.Status != proto.StatusIdle || !s.loadWork(ctx) {
		return
	}
	k := [2]string{machine, sid}
	s.work.mu.Lock()
	s.work.init()
	generation := s.work.generation[k]
	old := s.work.entries[k]
	done := old != nil && sameTurn(c, old.TurnAt) && old.Work.By == conversationReplyBy
	formalInTurn := s.hasFormalAskLocked(machine, sid, c)
	s.work.mu.Unlock()
	if done || formalInTurn || s.hasActiveFormalQuestion(machine, sid) {
		return
	}
	_, reply, items, err := s.lastTurnRead(ctx, machine, sid)
	if err != nil || reply == "" || decisionCardInTurn(items) {
		return
	}
	question := conversationReplyQuestion(reply)
	if question == "" {
		return
	}
	now, ok := s.session(ctx, machine, sid)
	if !ok || now.Starting || now.Status != proto.StatusDone && now.Status != proto.StatusIdle || !sameTurn(now, c.UpdatedAt) || now.PendingInteractions > 0 || len(now.Queued) > 0 {
		return
	}
	if s.hasActiveFormalQuestion(machine, sid) {
		return
	}
	lang := s.lang(ctx)
	source := conversationReplySource(c)
	w := proto.WorkState{
		Phase: proto.WorkBlocked, On: proto.WaitUser, By: conversationReplyBy,
		TurnAt: c.UpdatedAt, At: time.Now().UTC(), Line: workT(lang, "conversation_reply"),
		Questions: []proto.Question{{
			Header:   conversationReplyHeader(lang, source),
			Question: workT(lang, "conversation_reply_question", i18n.Args{"question": question}),
		}},
	}
	ix := workCard(machine, c, w, workCardPrefix+randomHex(6))
	w.InteractionID = ix.ID
	e := db.SessionWork{MachineID: machine, SessionID: sid, TurnAt: c.UpdatedAt, Work: w, InteractionID: ix.ID, UpdatedAt: w.At}
	s.work.mu.Lock()
	if s.work.generation[k] != generation || s.hasFormalAskLocked(machine, sid, c) {
		s.work.mu.Unlock()
		return
	}
	if current := s.work.entries[k]; current != nil && (current.InteractionID != "" || current.TurnAt.After(e.TurnAt) || current.Work.By == conversationReplyBy && sameTurn(c, current.TurnAt)) {
		s.work.mu.Unlock()
		return
	}
	s.work.entries[k], s.work.cards[ix.ID] = &e, ix
	s.work.mu.Unlock()
	s.saveWork(e)
	s.publishSoon()
}

func (s *Service) hasFormalAskLocked(machine, sid string, c proto.Session) bool {
	started := s.work.started[[2]string{machine, sid}]
	now := time.Now()
	for _, key := range [][2]string{{machine, sid}, {"", sid}} {
		entry, ok := s.work.formalAsk[key]
		if !ok || entry.at.IsZero() {
			continue
		}
		if now.Sub(entry.at) > formalAskSuppressionWindow {
			delete(s.work.formalAsk, key)
			continue
		}
		if !started.IsZero() && entry.at.Before(started.Add(-2*time.Second)) {
			delete(s.work.formalAsk, key)
			continue
		}
		if !entry.turnAt.IsZero() {
			if sameTurn(c, entry.turnAt) {
				return true
			}
			// A later turn settled without issuing a new formal card; retire the previous turn's marker.
			if c.UpdatedAt.After(entry.turnAt.Add(2 * time.Second)) {
				delete(s.work.formalAsk, key)
				continue
			}
		} else {
			turnAt := c.UpdatedAt
			if turnAt.IsZero() {
				turnAt = entry.at
			}
			entry.turnAt = turnAt
			s.work.formalAsk[key] = entry
		}
		return true
	}
	return false
}

func (s *Service) hasActiveFormalQuestion(machine, sid string) bool {
	s.questions.mu.Lock()
	defer s.questions.mu.Unlock()
	for _, q := range s.questions.m {
		if q == nil || q.ix.SessionID != sid {
			continue
		}
		if machine == "" || q.ix.MachineID == machine {
			return true
		}
	}
	return false
}

// noteFormalAsk withdraws any prior prose fallback and records that the current turn
// already issued a formal ask_user or task_review needs_user card so after-settle
// fallback detection will not create a duplicate card for the same turn.
func (s *Service) noteFormalAsk(ctx context.Context, machine, sid string) {
	if sid == "" {
		return
	}
	now := time.Now()
	s.work.mu.Lock()
	s.work.init()
	s.work.formalAsk[[2]string{machine, sid}] = formalAskEntry{at: now}
	if machine != "" {
		s.work.formalAsk[[2]string{"", sid}] = formalAskEntry{at: now}
	}
	s.work.mu.Unlock()
	s.clearConversationReplyKeepFormal(ctx, machine, sid)
}

// clearConversationReply is only a withdrawal of the inferred fallback. It never
// records an answer or authorizes the operation described in the conversation.
// Called when the user speaks in the conversation, so it also resets the turn's
// formal-ask suppression marker for the upcoming turn.
func (s *Service) clearConversationReply(ctx context.Context, machine, sid string) {
	s.work.mu.Lock()
	s.work.init()
	if machine != "" {
		delete(s.work.formalAsk, [2]string{machine, sid})
	}
	delete(s.work.formalAsk, [2]string{"", sid})
	for k := range s.work.formalAsk {
		if k[1] == sid && (machine == "" || k[0] == machine) {
			delete(s.work.formalAsk, k)
		}
	}
	s.work.mu.Unlock()
	s.clearConversationReplyKeepFormal(ctx, machine, sid)
}

func (s *Service) clearConversationReplyKeepFormal(ctx context.Context, machine, sid string) {
	if !s.loadWork(ctx) {
		return
	}
	var changed []db.SessionWork
	s.work.mu.Lock()
	s.work.init()
	if machine != "" {
		s.work.generation[[2]string{machine, sid}]++
	}
	for k, current := range s.work.entries {
		if k[1] != sid || machine != "" && k[0] != machine {
			continue
		}
		s.work.generation[k]++ // invalidate a transcript read already in flight
		if current.Work.By != conversationReplyBy || current.InteractionID == "" {
			continue
		}
		delete(s.work.cards, current.InteractionID)
		current.InteractionID, current.Work.InteractionID = "", ""
		current.Work.Deferred = true
		current.UpdatedAt = time.Now().UTC()
		changed = append(changed, *current)
	}
	s.work.mu.Unlock()
	for _, e := range changed {
		s.saveWork(e)
	}
	if len(changed) > 0 {
		s.publishSoon()
	}
}

// conversationReplyUnquoted drops examples while retaining an offer outside the
// quotation, including a suggested one-word reply quoted within that offer.
func conversationReplyUnquoted(line string) string {
	var out strings.Builder
	var close rune
	for _, ch := range line {
		if close != 0 {
			if ch == close {
				close = 0
			}
			continue
		}
		switch ch {
		case '`', '"':
			close = ch
			out.WriteRune(ch)
		case '“':
			close = '”'
			out.WriteRune(ch)
		case '「':
			close = '」'
			out.WriteRune(ch)
		case '『':
			close = '』'
			out.WriteRune(ch)
		default:
			out.WriteRune(ch)
		}
	}
	return out.String()
}

func (s *Service) conversationReplyReminder(machine, sid, language string) string {
	e, ok := s.workEntry([2]string{machine, sid})
	if !ok || e.Work.By != conversationReplyBy || e.InteractionID == "" || e.Work.Deferred {
		return ""
	}
	return prompts.RenderConversationReplyReminder(language)
}
