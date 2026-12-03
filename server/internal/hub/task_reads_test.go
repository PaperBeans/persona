package hub

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extwire"
)

func TestCoreTaskReadsRouteAndMergeByManager(t *testing.T) {
	h := newTestHub(t)
	h.bus.idents = newMemManagerStore()
	srv := httptest.NewServer(h.routes())
	t.Cleanup(srv.Close)
	t.Cleanup(func() {
		for _, c := range h.stopBus() {
			_ = c.ws.CloseNow()
		}
	})
	const personal = assistantwire.AssistantID
	const team = "m-1a2b3c"
	personalToken := busToken(t, h, personal, "Personal")
	teamToken := busToken(t, h, team, "Team")
	var personalCalls, teamCalls atomic.Int32
	var teamFails, teamUsesLegacyList atomic.Bool
	at := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	connect := func(id, token string, supports bool, calls *atomic.Int32) *rawBus {
		t.Helper()
		r := dialRawBusWith(t, srv, token, func(_ context.Context, method string, params json.RawMessage) (any, error) {
			switch method {
			case extwire.MethodAuthorize:
				if id == team {
					var query extwire.Authorize
					if err := json.Unmarshal(params, &query); err != nil {
						return nil, err
					}
					scope := extwire.RouteScopes[query.Pattern]
					return extwire.Authorized{OK: scope == extwire.ScopeTodosRead, Extension: "task-reader", Scope: scope, Scopes: []string{extwire.ScopeTodosRead}}, nil
				}
				return extwire.Authorized{}, nil
			case assistantwire.MethodHTTP:
				calls.Add(1)
				var req assistantwire.HTTPRequest
				if err := json.Unmarshal(params, &req); err != nil {
					return nil, err
				}
				if id == team && teamFails.Load() {
					return assistantwire.HTTPResponse{Status: http.StatusServiceUnavailable, Body: []byte(`{"code":"read_unavailable"}`)}, nil
				}
				var body any
				tag := `W/"` + id + `-rev"`
				response := assistantwire.HTTPResponse{Status: http.StatusOK, Header: http.Header{
					"Content-Type":                   {"application/json"},
					assistantwire.TaskRevisionHeader: {tag},
				}}
				switch req.Path {
				case "/api/v1/tasks":
					query, _ := url.ParseQuery(req.Query)
					legacyTeam := teamUsesLegacyList.Load()
					if legacyTeam && id == team {
						query.Del("filter")
					}
					page, err := assistantwire.ReadTaskPage(query)
					if err != nil {
						return nil, err
					}
					mid := assistantwire.TaskManagerID(id)
					candidates := []assistantwire.TaskSummary{
						{ID: "same", Manager: mid, Title: assistantwire.TaskTitle(id), Phase: assistantwire.CoreTaskPhaseWorking, UpdatedAt: at},
						{ID: "decision", Manager: mid, Title: "Decision", Phase: assistantwire.CoreTaskPhaseNeedsYou, UpdatedAt: at.Add(-time.Minute)},
						{ID: "older", Manager: mid, Title: "Finished", Phase: assistantwire.CoreTaskPhaseDone, UpdatedAt: at.Add(-time.Hour)},
					}
					counts := assistantwire.TaskListCounts{Open: 2, NeedsYou: 1, Closed: 1}
					switch {
					case legacyTeam && id == team:
						candidates = []assistantwire.TaskSummary{
							{ID: "legacy-done", Manager: mid, Title: "Finished", Phase: assistantwire.CoreTaskPhaseDone, UpdatedAt: at.Add(time.Hour)},
							{ID: "legacy-decision", Manager: mid, Title: "Decision", Phase: assistantwire.CoreTaskPhaseNeedsYou, UpdatedAt: at},
						}
						counts.Open = 1
					case legacyTeam:
						candidates = candidates[:1]
						counts = assistantwire.TaskListCounts{Open: 1}
					case id == team:
						candidates[2].Phase = assistantwire.CoreTaskPhaseCancelled
					}
					candidates = slices.DeleteFunc(candidates, func(row assistantwire.TaskSummary) bool {
						return !page.Matches(row.Phase)
					})
					rows, next := page.Slice(candidates, false)
					body = assistantwire.TaskList{Tasks: rows, Counts: counts, NextCursor: next}
				case "/api/v1/tasks/revision":
					body = assistantwire.TaskRevision{Revision: tag}
				case "/api/v1/tasks/same/images/photo":
					response.Header["Content-Type"] = []string{"image/png"}
					response.Header["Cache-Control"] = []string{"private, no-store"}
					response.Body = []byte(id)
					return response, nil
				case "/api/v1/tasks/missing":
					response.Status = http.StatusNotFound
					body = struct{ Code string }{assistantwire.CodeTaskNotFound}
				default:
					body = struct {
						Manager assistantwire.TaskManagerID `json:"manager"`
						Role    string                      `json:"role"`
					}{assistantwire.TaskManagerID(id), http.Header(req.Header).Get(assistantwire.RoleHeader)}
				}
				var err error
				response.Body, err = json.Marshal(body)
				return response, err
			default:
				return nil, nil
			}
		})
		caps := []string{assistantwire.CapabilityConfigOwn, assistantwire.CapabilityTaskContracts}
		if supports {
			caps = append(caps, assistantwire.CapabilityTaskReadRoutes)
		}
		if err := r.call(assistantwire.MethodHello, map[string]any{"id": id, "capabilities": caps}, nil); err != nil {
			t.Fatal(err)
		}
		return r
	}
	setKernel := func(r *rawBus, epoch string, seq uint64, enabled bool) {
		t.Helper()
		if err := r.call(assistantwire.MethodSnapshot, assistantwire.Snapshot{Epoch: epoch, Seq: seq, TasksKernel: enabled}, nil); err != nil {
			t.Fatal(err)
		}
	}
	req := func(method, path, token, etag string) (int, http.Header, []byte) {
		t.Helper()
		request, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer "+token)
		if etag != "" {
			request.Header.Set("If-None-Match", etag)
		}
		response, err := srv.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		raw, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, response.Header, raw
	}
	get := func(path string, status int, etag string) (http.Header, []byte) {
		t.Helper()
		code, headers, body := req(http.MethodGet, path, h.cfg.Token, etag)
		if code != status {
			t.Fatalf("%s = %d, want %d: %s", path, code, status, body)
		}
		return headers, body
	}

	getError := func(path string, status int, code string) {
		t.Helper()
		_, body := get(path, status, "")
		var failure struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal(body, &failure); err != nil || failure.Code != code {
			t.Fatalf("%s returned %s, want error %s", path, body, code)
		}
	}
	readPaths := []string{"/api/v1/tasks", "/api/v1/tasks/revision"}
	getError("/api/v1/tasks?filter=working", http.StatusBadRequest, "invalid_task_filter")
	for _, path := range readPaths {
		getError(path, http.StatusServiceUnavailable, assistantwire.CodeAssistantOffline)
		getError(path+"?manager="+team, http.StatusServiceUnavailable, assistantwire.CodeAssistantOffline)
	}

	b := connect(team, teamToken, true, &teamCalls)
	a := connect(personal, personalToken, true, &personalCalls)
	setKernel(b, "team", 1, false)
	for _, path := range readPaths {
		getError(path, http.StatusConflict, assistantwire.CodeTaskContractsUnavailable)
	}

	setKernel(a, "personal", 1, true)
	headers, body := get("/api/v1/tasks?limit=1&filter=active", http.StatusOK, "")
	var mixedList assistantwire.TaskList
	if err := json.Unmarshal(body, &mixedList); err != nil || len(mixedList.Tasks) != 1 || mixedList.NextCursor == "" ||
		mixedList.Counts != (assistantwire.TaskListCounts{Open: 2, NeedsYou: 1, Closed: 1}) {
		t.Fatalf("mixed-capability list = %s (%v)", body, err)
	}
	for _, row := range mixedList.Tasks {
		if row.Manager.String() != personal {
			t.Fatalf("mixed-capability list includes a task from %s", row.Manager)
		}
	}
	mixedRevision := headers.Get(assistantwire.TaskRevisionHeader)
	_, body = get("/api/v1/tasks/revision", http.StatusOK, "")
	var revisionReply assistantwire.TaskRevision
	if err := json.Unmarshal(body, &revisionReply); err != nil || mixedRevision == "" || revisionReply.Revision != mixedRevision {
		t.Fatalf("mixed-capability revision = %s (%v), want %q", body, err, mixedRevision)
	}
	get("/api/v1/tasks/revision", http.StatusNotModified, mixedRevision)
	for _, path := range readPaths {
		get(path+"?manager="+personal, http.StatusOK, "")
		getError(path+"?manager="+team, http.StatusConflict, assistantwire.CodeTaskContractsUnavailable)
	}
	getError("/api/v1/tasks/same?manager="+team, http.StatusConflict, assistantwire.CodeTaskContractsUnavailable)
	if teamCalls.Load() != 0 {
		t.Fatal("a read reached the manager with Task Kernel off")
	}
	setKernel(b, "team", 2, true)

	// No prior list read or global to-do owner lookup is required for a cold read.
	h.noteTodoOwner("same", personal)
	for _, suffix := range []string{"", "/timeline"} {
		_, body := get("/api/v1/tasks/same"+suffix+"?manager="+team, http.StatusOK, "")
		if !strings.Contains(string(body), `"manager":"`+team+`"`) {
			t.Fatalf("wrong detail target for %s: %s", suffix, body)
		}
	}
	headers, body = get("/api/v1/tasks/same/images/photo?manager="+team, http.StatusOK, "")
	if string(body) != team || headers.Get("Content-Type") != "image/png" || headers.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("image did not preserve the selected manager's bytes and headers: %s %v", body, headers)
	}
	_, body = get("/api/v1/tasks/missing?manager="+team, http.StatusNotFound, "")
	if !strings.Contains(string(body), assistantwire.CodeTaskNotFound) {
		t.Fatalf("missing task error changed: %s", body)
	}

	const listPath = "/api/v1/tasks?limit=1"
	all := []string{personal + "/same", team + "/same", personal + "/decision", team + "/decision", personal + "/older", team + "/older"}
	wantCounts := assistantwire.TaskListCounts{Open: 4, NeedsYou: 2, Closed: 2}
	var revision string
	for _, tc := range []struct {
		query string
		pairs []string
	}{
		{"", all},
		{"&filter=active", all[:4]},
		{"&filter=needs_you", all[2:4]},
		{"&filter=closed", all[4:]},
	} {
		path := listPath + tc.query
		for i, want := range tc.pairs {
			headers, body := get(path, http.StatusOK, "")
			var list assistantwire.TaskList
			if err := json.Unmarshal(body, &list); err != nil || len(list.Tasks) != 1 || list.Counts != wantCounts {
				t.Fatalf("merged page %s = %+v (%v)", path, list, err)
			}
			tag := headers.Get(assistantwire.TaskRevisionHeader)
			if tag == "" {
				t.Fatal("merged page did not carry a revision")
			}
			if revision == "" {
				revision = tag
				_, cached := get(path, http.StatusNotModified, headers.Get("ETag"))
				if len(cached) != 0 {
					t.Fatalf("conditional merged list returned a body: %s", cached)
				}
			} else if tag != revision {
				t.Fatal("different pages carried different snapshot revisions")
			}
			row := list.Tasks[0]
			if pair := row.Manager.String() + "/" + row.ID.String(); pair != want || (list.NextCursor != "") != (i < len(tc.pairs)-1) {
				t.Fatalf("merged page %s = %s, cursor %q, want task %s", path, pair, list.NextCursor, want)
			}
			path = listPath + tc.query + "&cursor=" + url.QueryEscape(list.NextCursor.String())
		}
	}
	activeHeaders, _ := get(listPath+"&filter=active", http.StatusOK, "")
	activeTag := activeHeaders.Get("ETag")
	closedHeaders, _ := get(listPath+"&filter=closed", http.StatusOK, activeTag)
	if activeTag == "" || closedHeaders.Get("ETag") == "" || closedHeaders.Get("ETag") == activeTag {
		t.Fatal("different filtered representations shared an ETag")
	}
	get("/api/v1/tasks/revision", http.StatusNotModified, revision)

	teamUsesLegacyList.Store(true)
	const needsYouPath = listPath + "&filter=needs_you"
	_, body = get(needsYouPath, http.StatusOK, "")
	var first, second assistantwire.TaskList
	if err := json.Unmarshal(body, &first); err != nil || first.Tasks == nil || len(first.Tasks) != 0 ||
		first.NextCursor == "" || first.Counts != (assistantwire.TaskListCounts{Open: 2, NeedsYou: 1, Closed: 1}) {
		t.Fatalf("mixed-version first page = %s, want an empty page with a cursor and full counts (%v)", body, err)
	}
	_, body = get(needsYouPath+"&cursor="+url.QueryEscape(first.NextCursor.String()), http.StatusOK, "")
	if err := json.Unmarshal(body, &second); err != nil || len(second.Tasks) != 1 || second.Tasks[0].Manager != team ||
		second.Tasks[0].ID != "legacy-decision" || second.Tasks[0].Phase != assistantwire.CoreTaskPhaseNeedsYou ||
		second.NextCursor != "" || second.Counts != first.Counts {
		t.Fatalf("mixed-version second page = %s, want the older Manager's decision on the last page (%v)", body, err)
	}
	teamUsesLegacyList.Store(false)

	const extensionToken = extTokenPrefix + "bx-token"
	before := personalCalls.Load()
	code, _, body := req(http.MethodGet, "/api/v1/tasks/same", extensionToken, "")
	if code != http.StatusOK || !strings.Contains(string(body), `"manager":"`+team+`","role":"extension"`) || personalCalls.Load() != before {
		t.Fatalf("extension was not limited to its manager: %d %s", code, body)
	}
	for _, path := range []string{"/api/v1/tasks?limit=1", "/api/v1/tasks/same/timeline"} {
		if code, _, raw := req(http.MethodGet, path, extensionToken, ""); code != http.StatusOK ||
			!strings.Contains(string(raw), `"manager":"`+team+`"`) || personalCalls.Load() != before {
			t.Fatalf("extension read reached the wrong manager for %s: %d %s", path, code, raw)
		}
	}
	for _, path := range []string{
		"/api/v1/tasks?manager=" + personal, "/api/v1/tasks/revision", "/api/v1/tasks/same/images/photo",
	} {
		if code, _, raw := req(http.MethodGet, path, extensionToken, ""); code != http.StatusForbidden {
			t.Fatalf("extension reached %s: %d %s", path, code, raw)
		}
	}
	teamFails.Store(true)
	get("/api/v1/tasks?limit=1", http.StatusServiceUnavailable, "")
	get("/api/v1/tasks/revision", http.StatusConflict, revision)
	if code, _, raw := req(http.MethodPost, "/api/v1/tasks", h.cfg.Token, ""); code != http.StatusConflict {
		t.Fatalf("a Manager with read routes accepted a write: %d %s", code, raw)
	}

	teamFails.Store(false)
	_ = a.ws.CloseNow()
	eventually(t, 5*time.Second, "default manager offline", func() bool { return h.busConnOf(personal) == nil })
	for _, path := range readPaths {
		get(path, http.StatusOK, "")
		getError(path+"?manager="+personal, http.StatusServiceUnavailable, assistantwire.CodeAssistantOffline)
	}

	targets, status := h.taskConnections([]string{team}, false)
	if status != http.StatusOK || len(targets) != 1 {
		t.Fatal("the capable manager was not selected")
	}
	var replacementCalls atomic.Int32
	setKernel(connect(team, teamToken, false, &replacementCalls), "schema-only", 1, true)
	h.taskReadOn(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/tasks/same", nil), targets[0])
	if replacementCalls.Load() != 0 {
		t.Fatal("a previously negotiated request reached a replacement without the read routes")
	}
}
