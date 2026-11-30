package weeklyreview

import (
	"fmt"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// windowDays is how far a review looks back.
const windowDays = 7

// scheduledLate is how long after its weekly moment a scheduled review may still start (the manager was down or
// asleep): later than that, that week has no scheduled review, as a daily routine missed by too much is skipped.
const scheduledLate = 12 * time.Hour

// idPattern is a review id as windowAt writes it.
var idPattern = lazyre.New(`^[0-9]{4}-W[0-9]{2}$`)

// windowAt is the window of a review whose look back ends at end, in the owner's zone loc: the seven calendar days
// before end (to the minute), and the id and number of the ISO week end falls in.
func windowAt(end time.Time, loc *time.Location) (from, to time.Time, id assistantwire.WeeklyReviewID, week int) {
	to = end.In(loc).Truncate(time.Minute)
	from = to.AddDate(0, 0, -windowDays)
	year, week := to.ISOWeek()
	return from, to, assistantwire.WeeklyReviewID(fmt.Sprintf("%04d-W%02d", year, week)), week
}

// dueIn is the scheduled moment of the ISO week now falls in, in loc: weekday (1 Monday … 7 Sunday) at minutes after
// midnight.
func dueIn(now time.Time, loc *time.Location, weekday, minutes int) time.Time {
	local := now.In(loc)
	back := (int(local.Weekday()) + 6) % 7 // days since Monday
	monday := time.Date(local.Year(), local.Month(), local.Day()-back, 0, 0, 0, 0, loc)
	day := monday.AddDate(0, 0, weekday-1)
	return time.Date(day.Year(), day.Month(), day.Day(), minutes/60, minutes%60, 0, 0, loc)
}

// stamp is a moment as the wire carries it: RFC 3339 in the owner's zone.
func stamp(t time.Time, loc *time.Location) string { return t.In(loc).Format(time.RFC3339) }
