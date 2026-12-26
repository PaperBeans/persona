# bot-sessions

Shared session-row contract for an autonomous bot's chats (`Session.bot`, #42034) and how `bot` changes `state`, `awaits_reply`, `unseen_result`, and `asks` compared with the same row without `bot`. The behavior is documented in `docs/protocol/agent-states.md` ("Bot chats (#42034)") and `docs/protocol/protocol.md`. All names, ids, timestamps, and paths are invented (`studio`, `bot-1`, `Helper`, `/home/user/project`).

## Rules and cases

| Rule | Source | Cases |
| --- | --- | --- |
| A bot chat's finished turn (Home Chat or another chat) counts as seen and settles to `idle`, while the same non-bot row stays `unread` until seen. | `server/internal/assistant/fleetstate/projection.go`: `AgentState`, `ResultSeen` | `finished_statement_unseen_*`, `finished_statement_seen_*` |
| A bot chat never extracts or retains `asks` and never sets `awaits_reply`, whether unseen, seen, or arriving with node-supplied `asks`; the same non-bot row extracts/keeps `asks` and sets `awaits_reply: true`. | `server/internal/assistant/fleetstate/turn_projection.go`: `AwaitsReply`, `DecorateAwaits` | `finished_question_unseen_*`, `finished_question_seen_*`, `finished_preset_asks_seen_*` |
| An explicit manual unread mark (`runtime_marked_unread` with `runtime_read_turn`) surfaces as `unread` for both bot and non-bot rows even after `seen_at`, while `awaits_reply` and `asks` remain cleared on bot rows. | `server/internal/assistant/fleetstate/projection.go`: `AgentState`; `server/internal/assistant/fleetstate/turn_projection.go`: `DecorateAwaits` | `marked_unread_by_hand_*` |
| A pending interaction puts both bot and non-bot rows into `needs_you`; an unseen finished turn behind that card sets `unseen_result: true` on non-bot rows only, never on bot rows. | `server/internal/assistant/fleetstate/projection.go`: `AgentState`, `ResultSeen`; `server/internal/assistant/fleetstate/turn_projection.go`: `PendingUnseenResult` | `waiting_card_unseen_*`, `waiting_card_seen_*` |
| Working and stopped (`offline`) rows keep their host states; `bot` travels on the wire with all three keys (`id`, `name`, `home`) for bot rows and is omitted for non-bot rows. | `server/internal/proto/session_wire.go`: `appendSession`; `server/internal/proto/session_hierarchy.go`: `BotRef` | `working_*`, `stopped_*`, and all cases above |

## JSON structure

`cases.json` has `{"version": 1, "cases": [...]}`. Each case has:

| Field | Meaning |
| --- | --- |
| `name` | Unique `snake_case` case identifier (`*_bot_home`, `*_bot_side`, `*_plain`). |
| `description` | One-sentence summary of the behavior pinned by the case. |
| `source` | Authoritative code and documentation references. |
| `derived` | `true` for hand-authored contract cases derived from the specification and tests. |
| `input.row` | Undecorated `proto.Session` JSON as received from the node before `fleetstate` decoration. |
| `input.seen_at` | RFC 3339 timestamp when the user last saw the session, or `""` when unseen. |
| `expected.state` | Expected wire `Session.state` (`idle`, `unread`, `needs_you`, `working`, `offline`). |
| `expected.awaits_reply` | Expected `Session.awaits_reply`. On the wire, `false` is omitted (`omitempty`). |
| `expected.unseen_result` | Expected `Session.unseen_result`. On the wire, `false` is omitted (`omitempty`). |
| `expected.asks` | Expected `Session.asks`. On the wire, `""` is omitted (`omitempty`). |
| `expected.bot` | Expected wire `Session.bot` object (`{"id", "name", "home"}` with all three keys present, including `"home": false`), or `null` meaning the `"bot"` key is omitted on the wire. |

Clients decode the hub's decorated wire row (`input.row` with `expected` applied and false/empty/null optional fields omitted), verify all three fields of `bot` (or absence), and take `state` and `awaits_reply` as given without re-deriving them from `status`, `seen_at`, or `last_text`.

## Who reads it

| Consumer | File |
| --- | --- |
| Server `fleetstate` (Go) | `server/internal/assistant/fleetstate/bot_sessions_fixture_test.go` |
| Server wire encoder (Go) | `server/internal/proto/session_wire_test.go` |
| Android (Kotlin) | `android/core/contracts/src/test/kotlin/persona/core/contracts/WireFixturesTest.kt` |
| Web (TypeScript) | `web/src/lib/agent-bot.test.ts` |

iOS replay lands in its own PR (#42069) against `spec/fixtures/bot-sessions/cases.json`.
