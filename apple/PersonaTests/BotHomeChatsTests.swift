import Foundation
import SwiftUI
import Testing
import UIKit
@testable import Persona
import PersonaWire

/// Tests for Orca bots' Home Chats on iOS, iPadOS, and watchOS (#42034):
/// - `Session.bot` wire decoding, round-trip, and malformed-value resilience
/// - Pure `BotHomeChats` omission and empty-workspace rules (including randomized invariants)
/// - `AgentListProjection`, `AgentsNeedsYou`, `AgentsHighlights`, and `WatchGroupRefresh` integration
/// - VoiceOver labels on `SessionBotMark` and `WatchBotTag`
@MainActor @Suite(.serialized)
struct BotHomeChatsTests {
    private func decodeSession(_ json: String, group: String = "") throws -> Session {
        var session = try JSON.decoder.decode(Session.self, from: Data(json.utf8))
        session.group = group
        return session
    }

    private func session(
        _ id: String,
        machine: String = "studio",
        state: String = "idle",
        group: String = "",
        cwd: String = "/code/project",
        spaceKind: String? = "orca",
        spaceID: String? = "ws-project",
        spaceName: String? = "project",
        workspaceID: String? = nil,
        agent: String = "claude",
        archived: Bool? = nil,
        bot: [String: Any]? = nil
    ) throws -> Session {
        var fields: [String: Any] = [
            "machine_id": machine,
            "session_id": id,
            "title": id,
            "cwd": cwd,
            "status": state == "working" ? "working" : (state == "needs_you" ? "blocked" : "idle"),
            "state": state,
            "agent": agent,
        ]
        if let spaceKind { fields["space_kind"] = spaceKind }
        if let spaceID { fields["space_id"] = spaceID }
        if let spaceName { fields["space_name"] = spaceName }
        if let workspaceID { fields["workspace_id"] = workspaceID }
        if let archived { fields["archived"] = archived }
        if let bot { fields["bot"] = bot }
        var session = try JSON.decoder.decode(Session.self, from: JSONSerialization.data(withJSONObject: fields))
        session.group = group
        return session
    }

    private func botJSON(_ id: String = "bot-1", name: String = "Research bot", home: Bool = true) -> [String: Any] {
        ["id": id, "name": name, "home": home]
    }

    private func input(
        _ sessions: [Session],
        machines: [Machine] = [],
        workspaces: [HostWorkspace] = [],
        settings: AgentListProjection.Settings = .init()
    ) -> AgentListProjection.Input {
        .init(sessions: sessions, machines: machines, settings: settings, workspaces: workspaces)
    }

    // MARK: - Session.bot wire decoding & round-trip

    @Test func sessionBotDecodesAndRoundTrips() throws {
        let home = try decodeSession(#"""
        {"machine_id":"studio","session_id":"s-home","title":"Home","cwd":"/code/bot","status":"idle","state":"unread",
         "bot":{"id":"bot-1","name":"Research bot","home":true}}
        """#)
        let bot = try #require(home.bot)
        #expect(bot == SessionBot(id: "bot-1", name: "Research bot", home: true))
        #expect(home.isBot && home.isBotHome)

        let reencoded = try JSONEncoder().encode(home)
        let roundTripped = try JSONDecoder().decode(Session.self, from: reencoded)
        #expect(roundTripped.bot == bot)
        #expect(roundTripped.isBot && roundTripped.isBotHome)

        // Go `omitempty` may omit `"home"` when false.
        let side = try decodeSession(#"""
        {"machine_id":"studio","session_id":"s-side","title":"Side","cwd":"/code/bot","status":"idle","state":"idle",
         "bot":{"id":"bot-1","name":"Research bot"}}
        """#)
        #expect(side.bot == SessionBot(id: "bot-1", name: "Research bot", home: false))
        #expect(side.isBot && !side.isBotHome)
        let sideRoundTrip = try JSONDecoder().decode(Session.self, from: try JSONEncoder().encode(side))
        #expect(sideRoundTrip.bot == side.bot)
    }

    @Test func absentAndMalformedBotValuesReadAsNoneWithoutDroppingSession() throws {
        let plain = try decodeSession(
            #"{"machine_id":"studio","session_id":"s-plain","title":"Plain","cwd":"/code/app","status":"idle","state":"idle"}"#
        )
        #expect(plain.bot == nil && !plain.isBot && !plain.isBotHome)
        let plainData = try JSONEncoder().encode(plain)
        #expect(!String(decoding: plainData, as: UTF8.self).contains("\"bot\":"))
        #expect(try JSONDecoder().decode(Session.self, from: plainData).bot == nil)

        let malformedValues = [
            "null",
            #""not-an-object""#,
            "[]",
            "42",
            "true",
            "{}",
            #"{"id":"","name":"   ","home":false}"#,
            #"{"id":123,"name":"Research bot","home":true}"#,
            #"{"id":"bot-1","name":false,"home":true}"#,
            #"{"id":"bot-1","name":"Research bot","home":"yes"}"#,
        ]
        for raw in malformedValues {
            let s = try decodeSession(#"""
            {"machine_id":"studio","session_id":"s-odd","title":"Kept","cwd":"/code/app","status":"idle","state":"working","bot":\#(raw)}
            """#)
            #expect(s.sessionID == "s-odd" && s.title == "Kept" && s.state == .working, "session survived \(raw)")
            #expect(s.bot == nil && !s.isBot && !s.isBotHome, "unreadable bot became nil for \(raw)")
        }

        // An unreadable bot in one row never costs sibling rows in an array.
        let listJSON = """
        [
          {"machine_id":"studio","session_id":"s1","title":"One","cwd":"/code/a","status":"idle","state":"idle","bot":"oops"},
          {"machine_id":"studio","session_id":"s2","title":"Two","cwd":"/code/b","status":"idle","state":"idle","bot":{"id":"b2","name":"Triage bot","home":true}}
        ]
        """
        let list = try JSON.decoder.decode([Session].self, from: Data(listJSON.utf8))
        #expect(list.count == 2)
        #expect(list[0].bot == nil)
        #expect(list[1].bot == SessionBot(id: "b2", name: "Triage bot", home: true))
    }

    @Test func sessionEqualityAndFeedShapeNoticeBotChangesWithoutDerivingState() throws {
        let plain = try session("s1", state: "needs_you")
        let home = try session("s1", state: "needs_you", bot: botJSON("b1", name: "Research bot", home: true))
        let side = try session("s1", state: "needs_you", bot: botJSON("b1", name: "Research bot", home: false))
        let renamed = try session("s1", state: "needs_you", bot: botJSON("b1", name: "Release bot", home: true))

        #expect(!Session.sameApartFromTicks(plain, home))
        #expect(!Session.sameApartFromTicks(home, side))
        #expect(!Session.sameApartFromTicks(home, renamed))
        #expect(!Session.sameForItsPage(plain, home))
        #expect(AgentsFeed.shape([plain], searching: false) != AgentsFeed.shape([home], searching: false))
        #expect(AgentsFeed.shape([home], searching: false) != AgentsFeed.shape([side], searching: false))

        // Server states stay authoritative: `bot` never changes state or countedState.
        #expect(home.state == plain.state)
        #expect(home.countedState == plain.countedState)
        #expect(home.agentView == plain.agentView)
    }

    // MARK: - Pure BotHomeChats rules & randomized invariants

    private struct SeededRNG {
        var state: UInt64

        mutating func next() -> UInt64 {
            state &+= 0x9e37_79b9_7f4a_7c15
            var z = state
            z = (z ^ (z >> 30)) &* 0xbf58_476d_1ce4_e5b9
            z = (z ^ (z >> 27)) &* 0x94d0_49bb_1331_11eb
            return z ^ (z >> 31)
        }

        mutating func bool() -> Bool { next() & 1 == 1 }

        mutating func int(in range: ClosedRange<Int>) -> Int {
            let span = UInt64(range.upperBound - range.lowerBound + 1)
            return range.lowerBound + Int(next() % span)
        }
    }

    @Test func pureRuleInvariantsHoldAcrossRandomizedInputs() throws {
        var rng = SeededRNG(state: 0x4203_4001_BEEF_CAFE)
        let groups = ["", "work"]
        let spaces = ["ws-bot-1", "ws-bot-2", "ws-shared", "ws-app"]

        for trial in 0 ..< 150 {
            let count = rng.int(in: 0 ... 14)
            var sessions: [Session] = []
            for i in 0 ..< count {
                let kind = rng.int(in: 0 ... 2) // 0: regular, 1: non-home bot, 2: home bot
                let bot: [String: Any]? = switch kind {
                case 1: botJSON("b\(i)", name: "Bot \(i)", home: false)
                case 2: botJSON("b\(i)", name: "Bot \(i)", home: true)
                default: nil
                }
                let spaceKind = rng.bool() ? "orca" : "herdr"
                let spaceID = spaces[rng.int(in: 0 ... (spaces.count - 1))]
                let group = groups[rng.int(in: 0 ... 1)]
                sessions.append(try session(
                    "s\(i)",
                    machine: rng.bool() ? "studio" : "laptop",
                    state: rng.bool() ? "working" : "idle",
                    group: group,
                    spaceKind: spaceKind,
                    spaceID: spaceID,
                    bot: bot
                ))
            }

            let botsShown = rng.bool()
            let searching = rng.bool()
            var listed: Set<SessionKey> = []
            for s in sessions where rng.bool() { listed.insert(s.key) }

            let omittedKeys = BotHomeChats.omittedKeys(in: sessions, botsShown: botsShown, listedChats: listed, searching: searching)
            let visible = BotHomeChats.visible(sessions, botsShown: botsShown, listedChats: listed, searching: searching)

            var expectedVisible: [SessionKey] = []
            var expectedOmitted: Set<SessionKey> = []
            for s in sessions {
                let expected = !searching && botsShown && s.isBotHome && listed.contains(s.key)
                let actual = BotHomeChats.omits(s, botsShown: botsShown, listedChats: listed, searching: searching)
                #expect(actual == expected, "trial \(trial) session \(s.id)")
                if !s.isBotHome { #expect(!actual, "non-home and non-bot sessions are never omitted") }
                if !botsShown || searching || listed.isEmpty { #expect(!actual, "omission requires botsShown, listed, not searching") }
                if expected { expectedOmitted.insert(s.key) } else { expectedVisible.append(s.key) }
            }

            #expect(omittedKeys == expectedOmitted, "trial \(trial) omittedKeys")
            #expect(visible.map(\.key) == expectedVisible, "trial \(trial) visible order")

            let omittedSessions = sessions.filter { omittedKeys.contains($0.key) }
            let omittedWorkspaces = BotHomeChats.omittedWorkspaceKeys(omitted: omittedSessions, kept: visible)
            for key in omittedWorkspaces {
                let hasOmitted = omittedSessions.contains { $0.spaceKind == "orca" && $0.machineRef.path + "/orca:" + ($0.spaceID ?? "") == key }
                let hasKept = visible.contains { $0.spaceKind == "orca" && $0.machineRef.path + "/orca:" + ($0.spaceID ?? "") == key }
                #expect(hasOmitted && !hasKept, "trial \(trial) workspace \(key)")
            }
            for s in visible where s.spaceKind == "orca" {
                let wsKey = s.machineRef.path + "/orca:" + (s.spaceID ?? "")
                #expect(!omittedWorkspaces.contains(wsKey), "trial \(trial) kept session preserves workspace \(wsKey)")
            }
        }
    }

    // MARK: - AgentListProjection across groupings, filters, counts, empty groups, multi-hub, search

    @Test func listedBotHomeChatLeavesEveryGroupingFilterAndCountWhenBotsIsShown() throws {
        let machine = Machine(id: "studio", name: "Studio", kind: "local", online: true)
        let regular = try session("regular", state: "working", cwd: "/code/app", spaceID: "ws-app", spaceName: "App", agent: "claude")
        let botHome = try session("bot-home", state: "needs_you", cwd: "/code/bot", spaceID: "ws-bot", spaceName: "Bot Folder", agent: "codex",
                                  bot: botJSON("b1", name: "Research bot", home: true))
        let botSide = try session("bot-side", state: "unread", cwd: "/code/bot-side", spaceID: "ws-side", spaceName: "Bot Side", agent: "claude",
                                  bot: botJSON("b1", name: "Research bot", home: false))
        let unlistedHome = try session("unlisted-home", state: "unread", cwd: "/code/unlisted", spaceID: "ws-unlisted", spaceName: "Unlisted Bot",
                                       agent: "claude", bot: botJSON("b2", name: "Triage bot", home: true))
        let all = [regular, botHome, botSide, unlistedHome]

        // Include discovered Orca workspaces, including a pinned/empty-opted-in container for the omitted bot.
        let botWorkspace = HostWorkspace(machineID: "studio", source: "orca", sourceID: "ws-bot", title: "Bot Folder", cwd: "/code/bot",
                                         projectID: "bot-proj", projectName: "Bot Project", pinnedAt: Date(timeIntervalSince1970: 100))
        let appWorkspace = HostWorkspace(machineID: "studio", source: "orca", sourceID: "ws-app", title: "App", cwd: "/code/app",
                                         projectID: "app-proj", projectName: "App Project")

        for grouping in ["repo", "space", "state", "machine", "app", "recent"] {
            var settings = AgentListProjection.Settings()
            settings.grouping = grouping
            settings.showEmptyWorkspaces = true
            settings.botsShown = true
            settings.listedBotChats = [botHome.key]
            settings.preferences[""] = .init(pins: Pins(), mutes: Pins())
            // Even a pinned listed bot Home Chat is omitted from Agents when Bots already lists it.
            settings.preferences[""]!.pins.sessions = ["studio/bot-home"]

            let projected = AgentListProjection.build(input(all, machines: [machine], workspaces: [botWorkspace, appWorkspace], settings: settings))
            #expect(projected.omittedBotHomeKeys == [botHome.key], "grouping \(grouping)")
            #expect(Set(projected.base.map(\.key)) == [regular.key, botSide.key, unlistedHome.key], "grouping \(grouping)")
            #expect(!projected.pinnedAgents.contains { $0.key == botHome.key }, "grouping \(grouping)")
            #expect(projected.filterCounts[.needsYou] == 0, "grouping \(grouping)")
            #expect(projected.filterCounts[.working] == 1, "grouping \(grouping)")
            #expect(projected.filterCounts[.unread] == 2, "grouping \(grouping)")
            #expect(!projected.unread.contains(botHome.key), "grouping \(grouping)")
            #expect(projected.needsSeen[botHome.key] == nil, "grouping \(grouping)")

            if grouping == "repo" {
                let repoIDs = projected.tree.flatMap(\.repos).map(\.name)
                #expect(!repoIDs.contains("Bot Project"), "empty bot workspace container must not be drawn")
                #expect(repoIDs.contains("App Project"))
            } else if grouping == "space" {
                let names = (projected.active + projected.quiet).map(\.name)
                #expect(!names.contains("Bot Folder"), "empty bot space must not be drawn")
                #expect(names.contains("App"))
            } else if grouping == "app" {
                #expect(!projected.apps.flatMap(\.sessions).contains { $0.key == botHome.key })
                #expect(!projected.apps.contains { $0.sessions.isEmpty }, "empty app group must not be drawn")
            }
        }
    }

    /// What is folded under a bot's Home Chat stays folded when that chat stands with the bots and not in this list.
    @Test func runsFoldedUnderAListedBotHomeAreNoRowsOfTheirOwn() throws {
        let regular = try session("regular", state: "working")
        let botHome = try session("bot-home", bot: botJSON("b1", name: "Research bot", home: true))
        var side = try session("side-run", state: "unread", bot: botJSON("b1", name: "Research bot", home: false))
        side.foldedUnder = botHome.sessionID
        side.foldedAs = SideFold.side
        var child = try session("child-run", state: "working")
        child.foldedUnder = botHome.sessionID
        for shown in [true, false] {
            var settings = AgentListProjection.Settings()
            settings.sideFold = [""]
            settings.botsShown = shown
            settings.listedBotChats = [botHome.key]
            let projected = AgentListProjection.build(input([regular, botHome, side, child], settings: settings))
            let expected: Set<SessionKey> = shown ? [regular.key] : [regular.key, botHome.key]
            #expect(Set(projected.base.map(\.key)) == expected, "bots shown: \(shown)")
        }
    }

    @Test func workspaceWithRemainingNonHomeOrRegularSessionStaysVisibleWhileArchivedSiblingDoesNotKeepEmptyBotFolder() throws {
        let machine = Machine(id: "studio", name: "Studio", kind: "local", online: true)
        let sharedHome = try session("shared-home", state: "working", cwd: "/code/shared", spaceID: "ws-shared", spaceName: "Shared",
                                     bot: botJSON("b1", name: "Research bot", home: true))
        let sharedSide = try session("shared-side", state: "idle", cwd: "/code/shared", spaceID: "ws-shared", spaceName: "Shared",
                                     bot: botJSON("b1", name: "Research bot", home: false))
        let soloHome = try session("solo-home", state: "working", cwd: "/code/solo", spaceID: "ws-solo", spaceName: "Solo",
                                   bot: botJSON("b2", name: "Triage bot", home: true))
        let soloArchived = try session("solo-archived", state: "offline", cwd: "/code/solo", spaceID: "ws-solo", spaceName: "Solo",
                                       archived: true)

        let sharedWS = HostWorkspace(machineID: "studio", source: "orca", sourceID: "ws-shared", title: "Shared", cwd: "/code/shared",
                                     projectID: "shared-proj", projectName: "Shared Project")
        let soloWS = HostWorkspace(machineID: "studio", source: "orca", sourceID: "ws-solo", title: "Solo", cwd: "/code/solo",
                                   projectID: "solo-proj", projectName: "Solo Project", pinnedAt: Date(timeIntervalSince1970: 50))

        var settings = AgentListProjection.Settings()
        settings.grouping = "repo"
        settings.showEmptyWorkspaces = true
        settings.botsShown = true
        settings.listedBotChats = [sharedHome.key, soloHome.key]

        let projected = AgentListProjection.build(input([sharedHome, sharedSide, soloHome, soloArchived],
                                                        machines: [machine], workspaces: [sharedWS, soloWS], settings: settings))
        let repoNames = projected.tree.flatMap(\.repos).map(\.name)
        #expect(repoNames == ["Shared Project"], "shared workspace keeps non-home session; archived-only bot workspace drops")
        #expect(projected.tree.flatMap(\.sessions).map(\.key) == [sharedSide.key])
    }

    @Test func botsHiddenUnloadedOrOnAnotherHubKeepsBotHomeChatReachable() throws {
        let homeDefault = try session("bot-home", state: "unread", group: "", bot: botJSON("b1", name: "Research bot", home: true))
        let homeWork = try session("bot-home", state: "unread", group: "work", bot: botJSON("b1", name: "Research bot", home: true))

        // Bots not shown (e.g., Bots hidden / unavailable).
        var hidden = AgentListProjection.Settings()
        hidden.botsShown = false
        hidden.listedBotChats = [homeDefault.key]
        #expect(AgentListProjection.build(input([homeDefault], settings: hidden)).base.map(\.key) == [homeDefault.key])

        // Bots shown, but listedBotChats still empty (not yet loaded).
        var loading = AgentListProjection.Settings()
        loading.botsShown = true
        loading.listedBotChats = []
        #expect(AgentListProjection.build(input([homeDefault], settings: loading)).base.map(\.key) == [homeDefault.key])

        // Multi-hub: listed on default hub `""`, NOT on `"work"` hub.
        var multi = AgentListProjection.Settings()
        multi.multiHub = true
        multi.botsShown = true
        multi.listedBotChats = [homeDefault.key]
        let projected = AgentListProjection.build(input([homeDefault, homeWork], settings: multi))
        #expect(projected.base.map(\.key) == [homeWork.key])
        #expect(projected.omittedBotHomeKeys == [homeDefault.key])
    }

    @Test func searchStillFindsListedBotHomeChatIncludingByBotName() throws {
        let regular = try session("regular", state: "working", cwd: "/code/app")
        let botHome = try session("home-chat", state: "needs_you", cwd: "/code/bot",
                                  bot: botJSON("b1", name: "Research bot", home: true))

        var settings = AgentListProjection.Settings()
        settings.botsShown = true
        settings.listedBotChats = [botHome.key]

        // Not searching: omitted.
        #expect(AgentListProjection.build(input([regular, botHome], settings: settings)).base.map(\.key) == [regular.key])

        // Full-text search by bot name finds it.
        settings.query = "Research"
        let byName = AgentListProjection.build(input([regular, botHome], settings: settings))
        #expect(byName.base.map(\.key) == [botHome.key])
        #expect(byName.omittedBotHomeKeys.isEmpty)

        // Title-scope search by bot name also finds it.
        settings.searchScope = .title
        let byTitle = AgentListProjection.build(input([regular, botHome], settings: settings))
        #expect(byTitle.base.map(\.key) == [botHome.key])

        // Open Errors search with empty query also treats the list as searching.
        settings.query = ""
        settings.searchScope = .errors
        let byErrors = AgentListProjection.build(input([regular, botHome], settings: settings))
        #expect(byErrors.base.map(\.key) == [botHome.key])
    }

    // MARK: - AgentsNeedsYou, AgentsHighlights, and WatchGroupRefresh

    @Test func needsYouCardsOmitListedBotHomeAndItsFoldedChildrenOnlyWhenExcluded() throws {
        let regular = try session("regular", state: "needs_you")
        let botHome = try session("bot-home", state: "needs_you", bot: botJSON("b1", name: "Research bot", home: true))
        let byKey = [regular.key: regular, botHome.key: botHome]

        let regularCard = Interaction(id: "ix-reg", machineID: "studio", sessionID: "regular", kind: .permission)
        let botCard = Interaction(id: "ix-bot", machineID: "studio", sessionID: "bot-home", kind: .question)
        var foldedChildCard = Interaction(id: "ix-child", machineID: "studio", sessionID: "bot-sub", kind: .permission)
        foldedChildCard.foldedUnder = "bot-home"
        let allCards = [regularCard, botCard, foldedChildCard]

        let kept = AgentsNeedsYou.cards(allCards, session: { byKey[$0] })
        #expect(kept.map(\.id) == ["ix-reg", "ix-bot", "ix-child"])

        let filtered = AgentsNeedsYou.cards(allCards, session: { byKey[$0] }, excluding: [botHome.key])
        #expect(filtered.map(\.id) == ["ix-reg"])
    }

    @Test func highlightsFilterGroupsOmitsListedBotHomeDropsEmptyGroupAndFindsItOnSearch() throws {
        let regular = try session("regular", state: "working")
        let botHome = try session("bot-home", state: "needs_you", bot: botJSON("b1", name: "Research bot", home: true))
        let live: [SessionKey: Session] = [regular.key: regular, botHome.key: botHome]

        let needsGroup = AgentsHighlights.Group(
            id: "needs_you",
            kind: .needsYou,
            defaultFolded: false,
            items: [AgentsHighlights.Item(machineID: "studio", sessionID: "bot-home", score: 1000, reasonCode: .needsYou, summary: botHome)]
        )
        let focusedGroup = AgentsHighlights.Group(
            id: "focused",
            kind: .focused,
            defaultFolded: false,
            items: [AgentsHighlights.Item(machineID: "studio", sessionID: "regular", score: 50, reasonCode: .working, summary: regular)]
        )

        // Not searching: bot Home Chat is omitted, and the now-empty Needs You group is not drawn.
        let omitted = AgentsHighlights.filterGroups([needsGroup, focusedGroup], query: "", excluding: [botHome.key], live: { live[$0] })
        #expect(omitted.map(\.id) == ["focused"])
        #expect(omitted[0].items.map(\.sessionID) == ["regular"])

        // Bots hidden / unlisted (`excluding` empty): bot Home Chat stays.
        let kept = AgentsHighlights.filterGroups([needsGroup, focusedGroup], query: "", excluding: [], live: { live[$0] })
        #expect(kept.map(\.id) == ["needs_you", "focused"])

        // Searching by bot name finds it even when excluded.
        let searched = AgentsHighlights.filterGroups([needsGroup, focusedGroup], query: "Research", excluding: [botHome.key], live: { live[$0] })
        #expect(searched.map(\.id) == ["needs_you"])
        #expect(searched[0].items.map(\.sessionID) == ["bot-home"])
    }

    @Test func watchGroupRefreshKeepsBotChatsByDefaultAndOmitsWhenSurfaceShowsBots() throws {
        let regular = try session("regular", state: "working")
        let botHome = try session("bot-home", state: "needs_you", bot: botJSON("b1", name: "Research bot", home: true))
        let botCard = Interaction(id: "ix-bot", machineID: "studio", sessionID: "bot-home", kind: .permission)
        let regCard = Interaction(id: "ix-reg", machineID: "studio", sessionID: "regular", kind: .question)

        // Watch has no Bots page (`botsShown: false` default): bot chat and card stay reachable.
        let watchDefault = WatchGroupRefresh.apply(sessions: [regular, botHome], interactions: [regCard, botCard])
        #expect(Set(watchDefault.sessions.map(\.key)) == [regular.key, botHome.key])
        #expect(Set(watchDefault.interactions.map(\.id)) == ["ix-reg", "ix-bot"])
        #expect(Set(watchDefault.petInteractions.map(\.id)) == ["ix-reg", "ix-bot"])

        // If a surface shows Bots and lists the bot, both its Home Chat and its interaction cards are omitted.
        let withBots = WatchGroupRefresh.apply(
            sessions: [regular, botHome],
            interactions: [regCard, botCard],
            botsShown: true,
            listedBotChats: [botHome.key]
        )
        #expect(withBots.sessions.map(\.key) == [regular.key])
        #expect(withBots.interactions.map(\.id) == ["ix-reg"])
        #expect(withBots.petInteractions.map(\.id) == ["ix-reg"])
    }

    // MARK: - VoiceOver badges

    @Test func botBadgesSpeakBotToVoiceOverOnPhoneAndWatch() async throws {
        let botWord = String(localized: "Bot")
        #expect(botWord == "机器人")

        let phoneElements = try await renderView(SessionBotMark()) { elements in
            elements.contains { $0.id == "agents.row.bot" }
        }
        let phoneTag = try #require(phoneElements.first { $0.id == "agents.row.bot" })
        #expect(phoneTag.label == botWord)

        let watchElements = try await renderView(WatchBotTag()) { elements in
            elements.contains { $0.id == "watch.bot-tag" }
        }
        let watchTag = try #require(watchElements.first { $0.id == "watch.bot-tag" })
        #expect(watchTag.label == botWord)
    }

    // MARK: - Accessibility rendering helpers

    private func renderView<V: View>(
        _ content: V,
        waitFor: ([RuntimeCLI.Element]) -> Bool
    ) async throws -> [RuntimeCLI.Element] {
        try automation(true)
        defer { try? automation(false) }
        let scene = try #require(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true }
        window.frame = CGRect(x: 0, y: 0, width: 220, height: 120)
        let host = UIHostingController(rootView: content.padding().dynamicTypeSize(.large))
        host.safeAreaRegions = []
        window.rootViewController = host
        window.isHidden = false
        window.layoutIfNeeded()

        var elements: [RuntimeCLI.Element] = []
        for _ in 0 ..< 30 {
            try await Task.sleep(for: .milliseconds(100))
            elements = RuntimeCLI.elements(matching: [:]).filter { RuntimeCLI.view(of: $0.object)?.window === window }
            if waitFor(elements) { break }
        }
        return elements
    }

    private func automation(_ on: Bool) throws {
        let handle = try #require(dlopen("/usr/lib/libAccessibility.dylib", RTLD_NOW))
        defer { dlclose(handle) }
        let set = try #require(dlsym(handle, "_AXSSetAutomationEnabled"))
        typealias Enable = @convention(c) (Int32) -> Void
        unsafeBitCast(set, to: Enable.self)(on ? 1 : 0)
    }
}
