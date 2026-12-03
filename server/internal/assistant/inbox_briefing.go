package assistant

import "time"

// What the Inbox tells a scheduled briefing's preflight (schedule_briefing_preflight.go), read under the book's own
// lock so the briefing never reaches the Inbox's state itself.

// inboxBookLoaded says whether what the database keeps has been read into the Inbox yet.
func (s *Service) inboxBookLoaded() bool { return s.inbox.loaded.Load() }

// inboxHasBriefingUpdates says whether the Inbox has something a briefing would report: an open, shown item past the
// noise tier that needs action, or that changed since since.
func (s *Service) inboxHasBriefingUpdates(since time.Time) bool {
	s.inbox.mu.Lock()
	defer s.inbox.mu.Unlock()
	for _, it := range s.inbox.items {
		if it.open() && !it.VisibilityExcluded && it.Tier != TierNoise &&
			(it.Tier == TierAction || !it.UpdatedAt.Before(since)) {
			return true
		}
	}
	return false
}
