package cursor

import (
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// OfflineRows projects the newest Cursor chats inside the recent window into offline sessions, skipping ids the live
// pane list already owns (seen). chats must be newest-first; the projection stops at the recent-day cutoff or the
// recent-row cap, matching the live list's window.
func OfflineRows(chats []cursorChat, seen map[string]bool, now time.Time) []proto.Session {
	var out []proto.Session
	since := now.Add(-time.Duration(cursorRecentDays) * 24 * time.Hour)
	for _, ch := range chats {
		if len(out) >= cursorRecentMax || ch.Modified.Before(since) {
			break // newest first
		}
		if seen[ch.ID] {
			continue
		}
		out = append(out, cursorRowAt(ch, now))
	}
	return out
}

// SnapshotDelta computes the incremental or reset item notification between two Cursor transcript snapshots.
// changed is false when now is nil or carries the same history and sequence ceiling as before.
func SnapshotDelta(before, now *Snapshot) (items []proto.Item, fromSeq, toSeq int, history string, reset, changed bool) {
	if now == nil {
		return nil, 0, 0, "", false, false
	}
	if before != nil && now.toSeq == before.toSeq && now.history == before.history {
		return nil, 0, 0, "", false, false
	}
	if before == nil || now.history != before.history {
		return []proto.Item{}, 0, now.toSeq, now.history, true, true
	}
	fresh := make([]proto.Item, 0)
	for _, it := range now.items {
		if it.Seq > before.toSeq {
			fresh = append(fresh, it)
		}
	}
	return fresh, before.toSeq, now.toSeq, now.history, false, true
}

// ItemByID returns the transcript item matching id inside s.
func (s *Snapshot) ItemByID(id string) (proto.Item, bool) {
	if s == nil {
		return proto.Item{}, false
	}
	for _, it := range s.items {
		if it.ID == id {
			return it, true
		}
	}
	return proto.Item{}, false
}
