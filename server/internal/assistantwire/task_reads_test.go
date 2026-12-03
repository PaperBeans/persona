package assistantwire

import (
	"net/url"
	"slices"
	"testing"
)

func TestReadTaskPageFiltersCorePhases(t *testing.T) {
	for _, tc := range []struct {
		filter TaskListFilter
		phases []CoreTaskPhase
	}{
		{TaskListFilterAll, CoreTaskPhases},
		{TaskListFilterActive, []CoreTaskPhase{
			CoreTaskPhaseIdle, CoreTaskPhaseWorking, CoreTaskPhaseWaiting, CoreTaskPhaseNeedsYou, CoreTaskPhasePendingReview,
		}},
		{TaskListFilterNeedsYou, []CoreTaskPhase{CoreTaskPhaseNeedsYou}},
		{TaskListFilterClosed, []CoreTaskPhase{CoreTaskPhaseDone, CoreTaskPhaseCancelled}},
	} {
		page, err := ReadTaskPage(url.Values{"filter": {string(tc.filter)}})
		if err != nil {
			t.Fatalf("parse filter %q: %v", tc.filter, err)
		}
		for _, phase := range CoreTaskPhases {
			if want := slices.Contains(tc.phases, phase); page.Matches(phase) != want {
				t.Errorf("filter %q matching %q: want %t", tc.filter, phase, want)
			}
		}
	}
}

func TestTaskPageErrorCodes(t *testing.T) {
	for _, tc := range []struct {
		query url.Values
		code  string
	}{
		{url.Values{"filter": {"working"}}, "invalid_task_filter"},
		{url.Values{"filter": {" active "}}, "invalid_task_filter"},
		{url.Values{"cursor": {"invalid!"}}, "invalid_task_cursor"},
		{url.Values{"limit": {"201"}}, "invalid_task_limit"},
	} {
		if _, err := ReadTaskPage(tc.query); err == nil || TaskPageErrorCode(err) != tc.code {
			t.Errorf("parse %v: %v, want %s", tc.query, err, tc.code)
		}
	}
}
