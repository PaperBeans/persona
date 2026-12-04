package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// The batch plan read behind GET /api/v1/todos (#15683): a list whose request-gated pieces name plans reads every
// plan in one TaskPlansByID call, never one TaskPlan per piece, and the paged answer keeps the byte-budget pass's
// encoded rows, so repeated walks answer byte-identical bodies. Everything here is in memory and deterministic; no
// time.Sleep and no external database.

const (
	batchPlansPieces = 300
	batchPlansPlain  = 600
	batchPlansClosed = 60
	batchPlansTotal  = 2*batchPlansPieces + batchPlansPlain // 300 roots, 300 pieces, 600 plain rows: 1200
)

type batchPlanCountKey struct{}

func withBatchPlanCount(ctx context.Context) context.Context {
	return context.WithValue(ctx, batchPlanCountKey{}, true)
}

func batchPlanCountEnabled(ctx context.Context) bool {
	enabled, _ := ctx.Value(batchPlanCountKey{}).(bool)
	return enabled
}

// countingBatchPlanStore counts the single-plan and batch reads on top of an in-memory plan store, so a test can
// prove the list makes exactly one batch read and no single-plan reads.
type countingBatchPlanStore struct {
	*planMemStore
	one      atomic.Int64
	batch    atomic.Int64
	batchIDs atomic.Int64
	fail     atomic.Bool
}

func newCountingBatchPlanStore() *countingBatchPlanStore {
	return &countingBatchPlanStore{planMemStore: &planMemStore{memStore: &memStore{}, plans: map[string]db.TaskPlanRow{}}}
}

func (c *countingBatchPlanStore) TaskPlan(ctx context.Context, id string) (*db.TaskPlanRow, error) {
	if batchPlanCountEnabled(ctx) {
		c.one.Add(1)
	}
	return c.planMemStore.TaskPlan(ctx, id)
}

func (c *countingBatchPlanStore) TaskPlansByID(ctx context.Context, ids []string) ([]db.TaskPlanRow, error) {
	if batchPlanCountEnabled(ctx) {
		c.batch.Add(1)
		c.batchIDs.Add(int64(len(ids)))
	}
	if c.fail.Load() {
		return nil, errors.New("connection reset")
	}
	return c.planMemStore.TaskPlansByID(ctx, ids)
}

func (c *countingBatchPlanStore) snapshot() (one, batch, ids int64) {
	return c.one.Load(), c.batch.Load(), c.batchIDs.Load()
}

func (c *countingBatchPlanStore) reset() {
	c.one.Store(0)
	c.batch.Store(0)
	c.batchIDs.Store(0)
}

// batchPlansService builds batchPlansTotal synthetic to-dos: batchPlansPieces request-gated pieces, each under its own
// RequireAcceptedAfter root and naming a distinct started plan, batchPlansPlain plain rows (the first batchPlansClosed
// closed), and one open decision ask. Every time is fixed, so the same build gives the same bytes on every read. With
// a nil store the plans live in the service's memory; otherwise they live in st.
func batchPlansService(tb testing.TB, st *countingBatchPlanStore) *Service {
	tb.Helper()
	f := newFakeHub().withMachine()
	var s *Service
	if st == nil {
		s = storelessService(tb, f)
	} else {
		s = newServiceOn(tb, f, st)
	}
	setSettings(tb, s, func(v *Settings) { v.Main = "conv1" })
	main := scopeSession("conv1", "Persona", "")
	main.Assistant = true
	f.setSessions("server", main)
	s.SessionsChanged(context.Background(), DeviceSessions{MachineID: "server", Sessions: []proto.Session{main}})
	// Neither store used here is a durable conversationSpaceStore, so SessionsChanged noted the spaces synchronously
	// (the "book alone" path): there is no writer goroutine and nothing to sleep-poll. A direct check keeps this
	// fixture off the waitFor helper, whose loop sleeps.
	if !s.listedSpacesWritten() {
		tb.Fatal("the in-memory store left listed spaces unwritten")
	}

	base := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	at := func(i int) time.Time { return base.Add(time.Duration(i) * time.Minute) }
	s.todos.mu.Lock()
	s.todos.todos = make(map[string]*Todo, batchPlansTotal)
	s.todos.activeBySession, s.todos.spacesByKey = map[[2]string]string{}, map[string]string{}
	s.todos.loaded = true
	for i := range batchPlansPieces {
		rootID := fmt.Sprintf("todo_root%06d", i)
		pieceID := fmt.Sprintf("todo_piece%06d", i)
		planID := fmt.Sprintf("plan_gate%06d", i)
		created := at(i)
		s.todos.todos[rootID] = &Todo{ID: rootID, Title: "Request root " + rootID, Origin: "conv1",
			CreatedAt: created, UpdatedAt: created, Spaces: []TodoSpace{}, RequireAcceptedAfter: true}
		pieceCreated := at(batchPlansPieces + i)
		s.todos.todos[pieceID] = &Todo{ID: pieceID, Title: "Gated piece " + pieceID, Origin: "conv1",
			CreatedAt: pieceCreated, UpdatedAt: pieceCreated, Spaces: []TodoSpace{}, PartOf: rootID, PlanID: planID}
		task := PlanTask{TodoID: pieceID, RequestGate: rootID, OwnerStarted: true}
		if st == nil {
			s.tasks.mu.Lock()
			if s.tasks.plans == nil {
				s.tasks.plans = map[string]*TaskPlan{}
			}
			s.tasks.plans[planID] = &TaskPlan{ID: planID, Conversation: "conv1", State: planStarted,
				Tasks: []PlanTask{task}, CreatedAt: pieceCreated, UpdatedAt: pieceCreated}
			s.tasks.mu.Unlock()
		} else {
			row := db.TaskPlanRow{ID: planID, Conversation: "conv1", State: planStarted,
				Tasks: marshalPlanTasks([]PlanTask{task}), CreatedAt: pieceCreated, UpdatedAt: pieceCreated}
			if err := st.CreateTaskPlan(context.Background(), row); err != nil {
				tb.Fatal(err)
			}
		}
	}
	for j := range batchPlansPlain {
		id := fmt.Sprintf("todo_plain%06d", j)
		created := at(2*batchPlansPieces + j)
		todo := &Todo{ID: id, Title: "Plain row " + id, Origin: "conv1",
			CreatedAt: created, UpdatedAt: created, Spaces: []TodoSpace{}}
		if j < batchPlansClosed {
			done := created.Add(30 * time.Minute)
			todo.DoneAt, todo.DoneBy, todo.UpdatedAt = &done, db.DoneByReview, done
		}
		s.todos.todos[id] = todo
	}
	// One open decision ask: a needs_user review on an open row, asked and not answered.
	askTodoID := fmt.Sprintf("todo_plain%06d", batchPlansPlain-1)
	askAt := at(2*batchPlansPieces + batchPlansPlain).Add(time.Minute)
	s.todos.todos[askTodoID].Supervision = &Supervision{State: reviewNeedsUser, UpdatedAt: askAt}
	s.todos.mu.Unlock()
	s.accept.mu.Lock()
	s.accept.loaded = true
	s.accept.asks = map[string]*acceptAsk{askTodoID: {
		Conclusion: true, Outcome: outcomeDecide, AskedAt: askAt,
		Reason: "Choose the rollout order", Recommend: "Use the first option",
	}}
	s.accept.mu.Unlock()
	return s
}

// batchListGet is one GET /api/v1/todos as a device, failing unless it answers 200.
func batchListGet(tb testing.TB, s *Service, query string) []byte {
	tb.Helper()
	r := httptest.NewRequest("GET", "/api/v1/todos"+query, nil).
		WithContext(withBatchPlanCount(context.Background()))
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		tb.Fatalf("GET /api/v1/todos%s = %d %s", query, w.Code, w.Body)
	}
	return w.Body.Bytes()
}

// batchExtensionGet is one GET of path with the extension role, failing unless it answers 200.
func batchExtensionGet(tb testing.TB, s *Service, path string) []byte {
	tb.Helper()
	r := httptest.NewRequest("GET", path, nil).
		WithContext(withBatchPlanCount(context.Background()))
	r.Header.Set(RoleHeader, roleExtension)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		tb.Fatalf("GET %s as an extension = %d %s", path, w.Code, w.Body)
	}
	return w.Body.Bytes()
}

// batchTodoPageRows is the paged answer's test-side decoding shape; production keeps the page rows encoded.
type batchTodoPageRows struct {
	Todos      []listedTodo `json:"todos"`
	NextCursor string       `json:"next_cursor"`
	HasMore    bool         `json:"has_more"`
}

// batchListedRow finds the row with id, failing the test when it is absent.
func batchListedRow(t testing.TB, rows []listedTodo, id string) listedTodo {
	t.Helper()
	for _, row := range rows {
		if row.ID == id {
			return row
		}
	}
	t.Fatalf("listed row %s not found", id)
	return listedTodo{}
}

func TestTodoListReadsGatedPlansInOneBatch(t *testing.T) {
	st := newCountingBatchPlanStore()
	s := batchPlansService(t, st)

	rows, err := s.listedTodos(withBatchPlanCount(context.Background()), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != batchPlansTotal {
		t.Fatalf("the fixture lists %d rows, want %d", len(rows), batchPlansTotal)
	}
	one, batch, ids := st.snapshot()
	if one != 0 || batch != 1 || ids != batchPlansPieces {
		t.Fatalf("one list made %d TaskPlan and %d TaskPlansByID calls (%d ids), want 0, 1, %d", one, batch, ids, batchPlansPieces)
	}
	for i := range batchPlansPieces {
		row := batchListedRow(t, rows, fmt.Sprintf("todo_piece%06d", i))
		if row.PrerequisiteBlockers == nil {
			t.Fatalf("%s has no prerequisite blockers array", row.ID)
		}
	}
	if batchListedRow(t, rows, fmt.Sprintf("todo_plain%06d", batchPlansPlain-1)).Ask == nil {
		t.Fatal("the decision ask did not reach the list")
	}

	// Every full HTTP read repeats the one-batch shape.
	st.reset()
	batchListGet(t, s, "")
	if one, batch, _ = st.snapshot(); one != 0 || batch != 1 {
		t.Fatalf("the full read made %d TaskPlan and %d batch calls, want 0 and 1", one, batch)
	}

	// A plan the batch cannot find is the nil the per-row loadPlan(errPlanNotFound) used to give: the list still reads.
	st.planMemStore.pmu.Lock()
	delete(st.planMemStore.plans, "plan_gate000000")
	st.planMemStore.pmu.Unlock()
	st.reset()
	batchListGet(t, s, "")
	if one, batch, _ = st.snapshot(); one != 0 || batch != 1 {
		t.Fatalf("the missing-plan read made %d TaskPlan and %d batch calls, want 0 and 1", one, batch)
	}

	// A real read failure keeps failing the whole list, as the old per-row error did.
	st.fail.Store(true)
	w := serve(s, "GET", "/api/v1/todos", "")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("a failed batch read answered %d, want 503", w.Code)
	}
}

func TestTodoPageOfRowsEncodeLikeTheRowsDidBeforeTheRawMessageChange(t *testing.T) {
	at := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	list := []listedTodo{
		{Todo: Todo{ID: "todo_one", Title: "One", CreatedAt: at, UpdatedAt: at}},
		{Todo: Todo{ID: "todo_two", Title: "Two", CreatedAt: at.Add(time.Minute), UpdatedAt: at.Add(time.Minute)}},
	}
	raw, _, _, _ := todoPageOf(list, len(list), nil, false)
	got, err := json.Marshal(struct {
		Todos []json.RawMessage `json:"todos"`
	}{Todos: raw})
	if err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(struct {
		Todos []listedTodo `json:"todos"`
	}{Todos: list})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("the raw-message page encodes %s, want the previous row-marshalled bytes %s", got, want)
	}
}

func TestTodoListBatchPagesAreByteIdentical(t *testing.T) {
	st := newCountingBatchPlanStore()
	s := batchPlansService(t, st)

	fullFirst := batchListGet(t, s, "")
	fullSecond := batchListGet(t, s, "")
	if !bytes.Equal(fullFirst, fullSecond) {
		t.Fatal("two full reads differ byte for byte")
	}

	walk := func() ([][]byte, []string) {
		var bodies [][]byte
		var ids []string
		cursor := ""
		for n := 0; ; n++ {
			if n > 100 {
				t.Fatal("the walk did not end")
			}
			query := "?limit=73"
			if cursor != "" {
				query += "&cursor=" + url.QueryEscape(cursor)
			}
			st.reset()
			body := batchListGet(t, s, query)
			if one, batch, _ := st.snapshot(); one != 0 || batch != 1 {
				t.Fatalf("page %d made %d TaskPlan and %d batch calls, want 0 and 1", n, one, batch)
			}
			var page batchTodoPageRows
			if err := json.Unmarshal(body, &page); err != nil {
				t.Fatal(err)
			}
			bodies = append(bodies, body)
			for _, row := range page.Todos {
				ids = append(ids, row.ID)
			}
			if !page.HasMore {
				return bodies, ids
			}
			cursor = page.NextCursor
		}
	}
	firstBodies, firstIDs := walk()
	secondBodies, secondIDs := walk()
	if len(firstBodies) != len(secondBodies) {
		t.Fatalf("the walks read %d and %d pages", len(firstBodies), len(secondBodies))
	}
	for i := range firstBodies {
		if !bytes.Equal(firstBodies[i], secondBodies[i]) {
			t.Fatalf("page %d differs byte for byte between walks", i)
		}
	}
	if len(firstIDs) != batchPlansTotal || !slices.Equal(firstIDs, secondIDs) {
		t.Fatalf("the walks read %d rows twice, want %d identical rows", len(firstIDs), batchPlansTotal)
	}
	seen := map[string]bool{}
	for _, id := range firstIDs {
		if seen[id] {
			t.Fatalf("the walk repeated %s", id)
		}
		seen[id] = true
	}

	// The closed_limit read stays one batch and byte-identical across reads.
	st.reset()
	boundedFirst := batchListGet(t, s, "?closed_limit=50")
	if one, batch, _ := st.snapshot(); one != 0 || batch != 1 {
		t.Fatalf("the bounded read made %d TaskPlan and %d batch calls, want 0 and 1", one, batch)
	}
	boundedSecond := batchListGet(t, s, "?closed_limit=50")
	if !bytes.Equal(boundedFirst, boundedSecond) {
		t.Fatal("two closed_limit reads differ byte for byte")
	}
}

func TestTodoListBatchPlansForAnExtension(t *testing.T) {
	st := newCountingBatchPlanStore()
	s := batchPlansService(t, st)

	var ids []string
	cursor := ""
	for n := 0; ; n++ {
		if n > 100 {
			t.Fatal("the extension walk did not end")
		}
		path := "/api/v1/todos?limit=101"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		st.reset()
		body := batchExtensionGet(t, s, path)
		if one, batch, _ := st.snapshot(); one != 0 || batch != 1 {
			t.Fatalf("an extension's page made %d TaskPlan and %d batch calls, want 0 and 1", one, batch)
		}
		var page batchTodoPageRows
		if err := json.Unmarshal(body, &page); err != nil {
			t.Fatal(err)
		}
		for _, row := range page.Todos {
			ids = append(ids, row.ID)
		}
		if !page.HasMore {
			break
		}
		cursor = page.NextCursor
	}
	if len(ids) != batchPlansTotal {
		t.Fatalf("the extension was shown %d rows, want all %d", len(ids), batchPlansTotal)
	}
}

func TestTodoListBatchStorelessKeepsTheSameShape(t *testing.T) {
	s := batchPlansService(t, nil)

	first := batchListGet(t, s, "")
	second := batchListGet(t, s, "")
	if !bytes.Equal(first, second) {
		t.Fatal("two storeless reads differ byte for byte")
	}
	rows, err := s.listedTodos(withBatchPlanCount(context.Background()), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != batchPlansTotal {
		t.Fatalf("the storeless fixture lists %d rows, want %d", len(rows), batchPlansTotal)
	}
	for i := range batchPlansPieces {
		row := batchListedRow(t, rows, fmt.Sprintf("todo_piece%06d", i))
		if row.PrerequisiteBlockers == nil {
			t.Fatalf("%s has no prerequisite blockers array", row.ID)
		}
	}

	// A plan missing from memory is tolerated, exactly as errPlanNotFound was per row.
	s.tasks.mu.Lock()
	delete(s.tasks.plans, "plan_gate000007")
	s.tasks.mu.Unlock()
	if _, err := s.listedTodos(context.Background(), false); err != nil {
		t.Fatalf("a missing in-memory plan failed the list: %v", err)
	}
}

// BenchmarkTodosListBatchPlans measures the 1200-row list the batch plan read serves, and reports how many plan
// queries each read made: one batch and zero single-plan reads.
func BenchmarkTodosListBatchPlans(b *testing.B) {
	st := newCountingBatchPlanStore()
	s := batchPlansService(b, st)
	ctx := withBatchPlanCount(context.Background())
	for _, c := range []struct {
		name string
		run  func()
	}{
		{"full", func() { batchListGet(b, s, "") }},
		{"paged/limit=200", func() { batchListGet(b, s, "?limit=200") }},
		{"collect", func() {
			if _, err := s.listedTodos(ctx, false); err != nil {
				b.Fatal(err)
			}
		}},
	} {
		b.Run(c.name, func(b *testing.B) {
			st.reset()
			b.ReportAllocs()
			for b.Loop() {
				c.run()
			}
			b.ReportMetric(float64(st.one.Load())/float64(b.N), "plan-single/op")
			b.ReportMetric(float64(st.batch.Load())/float64(b.N), "plan-batch/op")
		})
	}
}
