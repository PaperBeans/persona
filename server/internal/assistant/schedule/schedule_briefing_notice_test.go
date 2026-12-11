package schedule

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// briefingOwnerHost answers OwnerFindingDropRequest by the owner's person header, the part of the root's
// ownerFindingDropRequest (todo_decisions.go) this test varies; the root also requires the full role and no extension.
type briefingOwnerHost struct{ *tagsTestHost }

func (h *briefingOwnerHost) OwnerFindingDropRequest(r *http.Request) bool {
	return r.Header.Get(assistantwire.PersonHeader) == "1"
}

func TestTaskBriefingNoticeRequiresOwnerConfiguration(t *testing.T) {
	c := newServiceOnL4(t, newFakeHubL4(), &platformtest.MemStore{})
	base := c.host.(*hostL4).FakeBase
	c.host.(*hostL4).models = models.New(&tagsModelHost{&modelsTestHost{base: base}})
	c.host = &briefingOwnerHost{&tagsTestHost{c.host.(*hostL4)}}
	c.ScheduleRoutes()
	save := func(method, path, body string, owner bool) Task {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if owner {
			r.Header.Set(assistantwire.PersonHeader, "1")
		}
		route := method + " /api/v1/assistant/tasks"
		if id, ok := strings.CutPrefix(path, "/api/v1/assistant/tasks/"); ok {
			r.SetPathValue("id", id)
			route += "/{id}"
		}
		rec := httptest.NewRecorder()
		base.Route(route)(rec, r)
		var out struct{ Task Task }
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		task, _ := taskByID(c, out.Task.ID)
		return task
	}
	body := `{"title":"Briefing","prompt":"Daily recap","repeat":"daily","time":"09:00","enabled":true`
	for _, config := range []string{`,"push":""`, `,"facts":true`} {
		if task := save("POST", "/api/v1/assistant/tasks", body+config+`}`, false); task.NoticeGrant != "" || task.ScheduledBriefingAllowed() {
			t.Fatalf("non-owner minted a notice grant: %+v", task)
		}
		if task := save("POST", "/api/v1/assistant/tasks", body+config+`}`, true); !task.ScheduledBriefingAllowed() {
			t.Fatalf("owner's notice grant is ineffective: %+v", task)
		}
	}
	task := save("POST", "/api/v1/assistant/tasks", body+`,"push":""}`, true)
	path := "/api/v1/assistant/tasks/" + task.ID
	if edited := save("PUT", path, strings.Replace(body, "Briefing", "Morning briefing", 1)+`}`, true); !edited.EveryRunNotice || !edited.ScheduledBriefingAllowed() {
		t.Fatalf("owner's edit lost explicit every or the grant: %+v", edited)
	}
	if edited := save("PUT", path, body+`}`, false); !edited.EveryRunNotice || edited.NoticeGrant != "" || edited.ScheduledBriefingAllowed() {
		t.Fatalf("non-owner edit retained the ability to bypass grading: %+v", edited)
	}
	if edited := save("PUT", path, strings.Replace(body, "Briefing", "Morning briefing", 1)+`}`, false); edited.ScheduledBriefingAllowed() {
		t.Fatalf("restoring previous settings revived a revoked grant: %+v", edited)
	}
}
