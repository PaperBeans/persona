#if os(iOS)
import PersonaModuleAPI
import PersonaWire
import SwiftUI

struct ConversationLayoutSettingsPage: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let hub = model.hub
        let reader = hub?.uiPlacementEditor
        let scope = HubLink.placementScope

        SettingsForm {
            Section {
                if let hub, model.isMultiHub {
                    LabeledContent("Hub", value: model.groupName(hub.group))
                }
                ForEach(ConversationHeaderPlacement.actions(on: scope), id: \.self) { action in
                    LayoutPlacementRow(title: String(localized: action.title), id: action.id, reader: reader,
                                       defaultVisibility: action.defaultVisibility(on: scope))
                }
                if reader?.editor().canRetry == true {
                    Button("Try Again") { reader?.retry() }
                }
            } header: {
                Text("Conversation Header")
            } footer: {
                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    LayoutPlacementStatus(editor: reader?.editor(), id: "conversation-layout-status")
                    Text(scope == .iPad ? "Changes apply to iPads on this hub." : "Changes apply to iPhones on this hub.")
                }
            }

            privatePrompts
        }
        .themedGroupedPage()
        .detailTitle(String(localized: "Conversation Layout"))
        .navigationBarTitleDisplayMode(.inline)
    }

    private var privatePrompts: some View {
        let store = SavedPromptStore.shared
        let epoch = store.epoch
        let reader = store.placements
        let current = model.promptPlacementManager
        return Section {
            if store.loaded, store.prompts.isEmpty {
                Text("No Saved Prompts").foregroundStyle(.secondary)
            }
            ForEach(store.prompts) { prompt in
                LayoutPlacementRow(title: prompt.name, id: SavedPromptPlacement.entry(prompt.id), reader: reader,
                                   defaultVisibility: .more) {
                    epoch == store.epoch && current != nil && current == model.promptPlacementManager
                        && current == store.placementManager && store.prompts.contains { $0.id == prompt.id }
                }
            }
            if reader.editor().canRetry {
                Button("Try Again") { reader.retry(); store.reload() }
            }
        } header: {
            Text("Saved Prompts")
        } footer: {
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                LayoutPlacementStatus(editor: reader.editor(), id: "saved-prompt-layout-status")
                if let name = model.currentAssistant?.name {
                    Text("These shortcuts apply only to \(name) on this type of device.")
                } else {
                    Text("These shortcuts apply only to the current assistant on this type of device.")
                }
            }
        }
    }
}

private struct LayoutPlacementRow: View {
    let title: String
    let id: UIPlacementID
    let reader: UIPlacementReader?
    let defaultVisibility: UIPlacementVisibility
    var isCurrent: () -> Bool = { true }

    private enum Choice: Hashable {
        case visibility(UIPlacementVisibility)
        case restore
    }

    var body: some View {
        let editor = reader?.editor(for: id)
        let selected = editor?.visibility ?? defaultVisibility
        let selection = Binding<Choice>(get: { .visibility(selected) }, set: { choice in
            guard let reader else { return }
            Task {
                guard isCurrent() else { return }
                switch choice {
                case .visibility(let value): await reader.edit(.setVisibility(value), entry: id)
                case .restore: await reader.edit(.restoreDefault, entry: id)
                }
            }
        })

        Picker(selection: selection) {
            Text("Show").tag(Choice.visibility(.pinned))
            Text("Move to More").tag(Choice.visibility(.more))
            Text("Hide").tag(Choice.visibility(.hidden))
            if editor?.hasOverride == true {
                Text("Restore Default").tag(Choice.restore)
            }
        } label: {
            Text(title)
        }
        .pickerStyle(.menu)
        .disabled(editor?.status != .ready)
        .accessibilityIdentifier("layout-placement-\(id.rawValue)")
    }
}

private struct LayoutPlacementStatus: View {
    let editor: UIPlacementReader.Editor?
    let id: String

    var body: some View {
        Group {
            if let text { Text(text).accessibilityIdentifier(id) }
        }
        .onChange(of: text) { _, message in
            if let message { AccessibilityNotification.Announcement(message).post() }
        }
    }

    private var text: String? {
        switch editor?.status {
        case .loading: String(localized: "Loading layout…")
        case .saving: String(localized: "Saving layout…")
        case .legacyHub: String(localized: "Update your hub to edit this layout.")
        case .unavailable, nil: String(localized: "Layout settings are temporarily unavailable.")
        case .readOnly: String(localized: "This layout is read-only.")
        case .ready:
            switch editor?.feedback {
            case .conflict: String(localized: "The layout changed. Review the latest setting and try again.")
            case .saveFailed: String(localized: "Your change could not be confirmed. Try again.")
            case nil: nil
            }
        }
    }
}

private extension ConversationHeaderPlacement {
    var title: LocalizedStringResource {
        switch self {
        case .overview: "Session overview [Session Overview]"
        case .files: "Files"
        case .newChat: "New Chat [Quick Actions ea4b29]"
        case .share: "Share"
        case .knowledge: "Knowledge"
        case .rename: "Rename Agent"
        case .terminal: "Terminal Shortcut"
        }
    }
}
#endif
