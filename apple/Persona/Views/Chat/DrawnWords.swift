import Foundation
import MarkdownUI
import PersonaKit
import PersonaWire
import SwiftUI

/// A block's words as its `Text` draws them, character for character, with their links: what the glyphs of its layout are
/// counted in (`DrawnPlaces`). Neither the block's Markdown nor `renderPlainText()` is that: a heading's
/// Markdown has its `#`s, a line break its two spaces, `<br>` is one character drawn. Pictures are left out, being a
/// character only once they are loaded.
nonisolated struct DrawnWords: Sendable {
    struct Target: Sendable {
        var range: NSRange
        var url: URL
    }

    private(set) var text = ""
    /// The links to the web and to files on the computer, one each even where code or emphasis splits its words.
    private(set) var links: [Target] = []

    /// Where each line starts that a break ends, in UTF-16.
    var paragraphs: [Int] { [0] + text.utf16.enumerated().filter { $0.element == 0x0A }.map { $0.offset + 1 } }

    private static let memo = TextMemo<DrawnWords>(limit: 512)

    /// A Markdown block's, worked out once (docs/apple/performance.md, P4).
    static func of(_ content: MarkdownContent) -> DrawnWords { memo(content.renderMarkdown()) { DrawnWords(markdown: $0) } }

    /// Words with their links, as they are drawn (`PathText`).
    init(_ words: AttributedString) {
        for run in words.runs { add(String(words[run.range].characters), link: run.link) }
    }

    init(text: String, links: [(range: NSRange, url: URL)]) {
        self.text = text
        self.links = links.map { Target(range: $0.range, url: $0.url) }
    }

    /// As MarkdownUI draws a block's inline nodes (`TextInlineRenderer`), a line break in the source being one
    /// (`markdownSoftBreakMode(.lineBreak)`, as in every chat).
    init(markdown: String) {
        let heading = markdown.prefix { $0 == "#" }.count
        let block = (1...6).contains(heading) && markdown.dropFirst(heading).first == " " ? String(markdown.dropFirst(heading + 1)) : markdown
        // A picture in a link draws nothing (`AttributedString` has none), but its words would be counted.
        let shown = block.contains("[![") ? Self.withoutLinkedPictures(block) : block
        guard let parsed = try? AttributedString(markdown: SingleTildeEscape.apply(shown), options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace)) else { return }
        // After a break the next words lose the space they start with: the next at the top, or in the same emphasis or link.
        var skips = false, nestedSkips = false
        for run in parsed.runs where run.imageURL == nil {
            let words = String(parsed[run.range].characters), intent = run.inlinePresentationIntent ?? []
            let top = run.link == nil && intent.isDisjoint(with: [.emphasized, .stronglyEmphasized, .strikethrough])
            if top { nestedSkips = false }
            // Code as written; in a link the parser does not say it is code, and every span of a chat is one that copies it.
            if intent.contains(.code) || run.link.flatMap(CodeCopyURL.parse) != nil {
                add(words, link: run.link)
            } else if intent.contains(.inlineHTML) { // tags that touch are one run
                for (words, breaks) in Self.breaks(words) {
                    add(breaks ? "\n" : words, link: run.link)
                    if breaks { if top { skips = true } else { nestedSkips = true } }
                }
            } else {
                // Inside a link the parser gives tags as words.
                for (words, breaks) in run.link == nil ? [(words, false)] : Self.breaks(words) {
                    if breaks {
                        add("\n", link: run.link)
                        nestedSkips = true
                        continue
                    }
                    let lines = words.components(separatedBy: "\n")
                    for (n, line) in lines.enumerated() {
                        var line = line[...]
                        let hard = n < lines.count - 1 && line.hasSuffix("  ")
                        if n < lines.count - 1 { while line.last == " " { line.removeLast() } }
                        if !line.isEmpty {
                            if top ? skips : nestedSkips { line = line.drop { $0.isWhitespace } }
                            if top { skips = false } else { nestedSkips = false }
                            add(String(line), link: run.link)
                        }
                        if n < lines.count - 1 {
                            add("\n", link: run.link)
                            if top, !hard { skips = true }
                        }
                    }
                }
            }
        }
    }

    private static let linkedPicture = try! NSRegularExpression(pattern: #"(`+)(?!`).*?(?<!`)\1(?!`)|\[!\[[^\]]*\]\([^)]*\)\]\("#, options: .dotMatchesLineSeparators)

    /// A link whose words are a picture without the picture, code left as it is.
    private static func withoutLinkedPictures(_ markdown: String) -> String {
        let out = NSMutableString(string: markdown)
        for m in linkedPicture.matches(in: markdown, range: NSRange(location: 0, length: out.length)).reversed() where m.range(at: 1).location == NSNotFound {
            out.replaceCharacters(in: m.range, with: "[](")
        }
        return out as String
    }

    /// `words` cut at its `<br>`s, which are line breaks, in whatever spelling (MarkdownUI's `HTMLTag`).
    private static func breaks(_ words: String) -> [(words: String, breaks: Bool)] {
        guard words.contains("<") else { return [(words, false)] }
        var out: [(String, Bool)] = [], rest = words[...]
        while let tag = rest.range(of: #"</?br(?![A-Za-z0-9])[^>]*>"#, options: [.regularExpression, .caseInsensitive]) {
            if tag.lowerBound > rest.startIndex { out.append((String(rest[..<tag.lowerBound]), false)) }
            out.append(("", true))
            rest = rest[tag.upperBound...]
        }
        if !rest.isEmpty { out.append((String(rest), false)) }
        return out
    }

    private mutating func add(_ words: String, link url: URL?) {
        let range = NSRange(location: text.utf16.count, length: words.utf16.count)
        text += words
        guard let url, range.length > 0, LinkAddress(url) != nil || LinkLift.path(url) != nil else { return }
        if let last = links.last, last.url == url, NSMaxRange(last.range) == range.location {
            links[links.count - 1].range.length += range.length
        } else {
            links.append(Target(range: range, url: url))
        }
    }
}

/// Walks the lines of a block's layout, telling where in its words (`DrawnWords`) each glyph is. A layout counts characters
/// from 0 again after every line break, an empty line has no glyphs at all, and a picture is one character there.
nonisolated struct DrawnPlaces {
    private let starts: [Int]
    private var paragraph = -1, last = -1, ended = true
    private var pictures: [Int] = []

    init(_ words: DrawnWords) { starts = words.paragraphs }

    /// The next line, before asking about its glyphs.
    mutating func next(_ line: Text.Layout.Line) {
        guard !line.isEmpty else { return begin(ended: true) }
        var low = Int.max, high = -1
        for run in line {
            for glyph in [run.first, run.last] {
                guard let at = glyph?.characterIndices.first.map(LookupGeometry.offset) else { continue }
                low = min(low, at)
                high = max(high, at)
            }
        }
        if ended || low <= last { begin(ended: false) }
        last = max(last, high)
        for run in line where Self.isPicture(run) { if let at = run.first?.characterIndices.first { pictures.append(LookupGeometry.offset(at)) } }
    }

    private mutating func begin(ended: Bool) {
        paragraph += 1
        last = -1
        pictures = []
        self.ended = ended
    }

    /// Where a glyph of that line is in the words; nil for a picture, or when the layout is not of these words.
    func place(of glyph: Text.Layout.RunSlice) -> Int? {
        guard let first = glyph.characterIndices.first, starts.indices.contains(paragraph) else { return nil }
        let at = LookupGeometry.offset(first)
        return pictures.contains(at) ? nil : starts[paragraph] + at - pictures.count { $0 < at }
    }

    /// Whether a run is a picture in the words: it has no descent.
    static func isPicture(_ run: Text.Layout.Run) -> Bool { run.typographicBounds.descent == 0 && run.typographicBounds.ascent > 0 }
}
