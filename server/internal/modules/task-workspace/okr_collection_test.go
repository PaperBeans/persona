package taskworkspace

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/modules/task-workspace/okr/okrwire"
)

type collectionFixture struct {
	seat     modapi.WorkspaceDirection
	schedule modapi.OwnedSchedule
	reads    int
}

func (f *collectionFixture) Direction(context.Context, modapi.WorkspaceDirectionID) (modapi.WorkspaceDirection, error) {
	return f.seat, nil
}
func (f *collectionFixture) Inspect(_ context.Context, key string) (modapi.OwnedSchedule, error) {
	f.reads++
	if key != f.schedule.OwnerKey {
		return modapi.OwnedSchedule{}, errOKRForbidden
	}
	return f.schedule, nil
}

func collectionStore(t *testing.T, status okrwire.CycleStatus) (*okrStore, *collectionFixture, collectionBinding) {
	t.Helper()
	s := newOKRStore(newMemoryRecords())
	s.now = func() time.Time { return time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC) }
	b := collectionBinding{Direction: "direction", Tenure: "term", Task: "task", Generation: 2}
	f := &collectionFixture{
		seat:     modapi.WorkspaceDirection{ID: "direction", TenureID: modapi.WorkspaceTenureID(b.Tenure)},
		schedule: modapi.OwnedSchedule{TaskID: modapi.OwnedScheduleID(b.Task), OwnerKey: collectionKey(b.Direction, b.Tenure), Generation: b.Generation, Activation: 1, Approved: true},
	}
	s.directions = f
	s.schedules = f
	okrAuthorize(t, s, b.Direction, b.Tenure)
	if _, err := s.saveCycle(t.Context(), okrCycleRequest(b.Direction, b.Tenure, "cycle", status)); err != nil {
		t.Fatal(err)
	}
	return s, f, b
}

func bindForTest(t *testing.T, s *okrStore, f *collectionFixture, b collectionBinding) collectionAdmission {
	t.Helper()
	if err := s.bindCollection(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	f.schedule.Enabled = true
	ticket, err := s.admitCollection(t.Context(), b.Direction, b.Tenure)
	if err != nil {
		t.Fatal(err)
	}
	return ticket
}

func TestCollectionNeverGuessesTenureOrActiveStatus(t *testing.T) {
	ctx := t.Context()
	for _, status := range []okrwire.CycleStatus{okrwire.CycleStatusDraft, okrwire.CycleStatusPaused, okrwire.CycleStatusActive} {
		s, f, b := collectionStore(t, status)
		if _, err := s.admitCollection(ctx, b.Direction, b.Tenure); !errors.Is(err, errOKRForbidden) || f.reads != 0 {
			t.Fatal("unbound direction reached scheduler")
		}
		if err := s.bindCollection(ctx, b); err != nil {
			t.Fatal(err)
		}
		if err := s.bindCollection(ctx, b); err != nil {
			t.Fatal("same reference did not replay", err)
		}
		second := b
		second.Task = "competing"
		f.schedule.TaskID = modapi.OwnedScheduleID(second.Task)
		if err := s.bindCollection(ctx, second); !errors.Is(err, errOKRConflict) {
			t.Fatal("second binding replaced first", err)
		}
		f.schedule.TaskID = modapi.OwnedScheduleID(b.Task)
		f.schedule.Enabled = true
		_, err := s.admitCollection(ctx, b.Direction, b.Tenure)
		if (err == nil) != (status == okrwire.CycleStatusActive) {
			t.Fatalf("status %q, admission error %v", status, err)
		}
		for _, other := range []string{"", "next-term"} {
			f.seat.TenureID = modapi.WorkspaceTenureID(other)
			if _, err := s.admitCollection(ctx, b.Direction, b.Tenure); !errors.Is(err, errOKRForbidden) {
				t.Fatal("reused a historical binding", err)
			}
		}
	}
}

func collectionBenchmark(s *okrStore) okrwire.ArtifactIngestRequest {
	report := benchmarkArtifactRequest("", "", "", "sample", "linux-amd64", s.now(), "primary", 90)
	report.ArtifactID = ""
	return report
}

func TestCollectionRejectsLateResultsAndRouteOverrides(t *testing.T) {
	for name, change := range map[string]func(*collectionFixture){
		"disabled":           func(f *collectionFixture) { f.schedule.Enabled = false },
		"revoked grant":      func(f *collectionFixture) { f.schedule.Approved = false },
		"other task":         func(f *collectionFixture) { f.schedule.TaskID = "replacement" },
		"other owner":        func(f *collectionFixture) { f.schedule.OwnerKey = "other" },
		"changed definition": func(f *collectionFixture) { f.schedule.Generation++ },
		"reloaded":           func(f *collectionFixture) { f.schedule.Activation++ },
		"ended":              func(f *collectionFixture) { f.seat.EndedAt = time.Unix(10, 0) },
		"new tenure":         func(f *collectionFixture) { f.seat.TenureID = "next" },
	} {
		t.Run(name, func(t *testing.T) {
			s, f, b := collectionStore(t, okrwire.CycleStatusActive)
			ticket := bindForTest(t, s, f, b)
			report := collectionBenchmark(s)
			change(f)
			if _, err := s.ingestBoundArtifact(t.Context(), ticket, "occurrence", report); !errors.Is(err, errOKRForbidden) {
				t.Fatalf("late result: %v", err)
			}
			rows, err := s.loadObservations(t.Context(), b.Direction, b.Tenure, "cycle")
			if err != nil || len(rows) != 0 {
				t.Fatalf("late result wrote %d measurements: %v", len(rows), err)
			}
		})
	}
	s, f, b := collectionStore(t, okrwire.CycleStatusActive)
	ticket := bindForTest(t, s, f, b)
	report := collectionBenchmark(s)
	report.DirectionID = "another"
	if _, err := s.ingestBoundArtifact(t.Context(), ticket, "run", report); !errors.Is(err, errOKRForbidden) {
		t.Fatal("producer selected its own direction")
	}
	report.DirectionID = ""
	for _, replay := range []bool{false, true} {
		got, err := s.ingestBoundArtifact(t.Context(), ticket, "run", report)
		if err != nil || got.Replayed != replay {
			t.Fatalf("want replay=%v, got %+v, err=%v", replay, got, err)
		}
	}
	report.Benchmark.P95["primary"] = 80
	if _, err := s.ingestBoundArtifact(t.Context(), ticket, "run", report); !errors.Is(err, errOKRConflict) {
		t.Fatal("conflicting artifact replay", err)
	}
}

// Inject a real competing write after all reads but immediately before the
// atomic compare-and-swap. No sleeps or concurrent goroutines are required.
type beforeLedgerCommit struct {
	modapi.RecordsPort
	once func()
}

func (r *beforeLedgerCommit) Commit(ctx context.Context, b modapi.RecordCommitRequest) (modapi.RecordCommitResult, error) {
	if fn := r.once; fn != nil {
		r.once = nil
		fn()
	}
	return r.RecordsPort.Commit(ctx, b)
}

// Simulate a collector committing immediately after a cycle editor read its
// samples. The editor must not use the newer revision to write an older rollup.
type afterSampleScan struct {
	modapi.RecordsPort
	once func()
}

func (r *afterSampleScan) Scan(ctx context.Context, q modapi.RecordScanQuery) (modapi.RecordScanResult, error) {
	page, err := r.RecordsPort.Scan(ctx, q)
	if fn := r.once; err == nil && string(q.Collection) == okrObservationCollection && fn != nil {
		r.once = nil
		fn()
	}
	return page, err
}

func TestCycleEditCannotOverwriteConcurrentCollection(t *testing.T) {
	ctx := t.Context()
	s, f, b := collectionStore(t, okrwire.CycleStatusActive)
	ticket := bindForTest(t, s, f, b)
	edit := okrCycleRequest(b.Direction, b.Tenure, "cycle", okrwire.CycleStatusActive)
	edit.ExpectedRevision = 1
	edit.Cycle.Title = "Edited while collecting"
	collected := false
	s.records = &afterSampleScan{RecordsPort: s.records, once: func() {
		if _, err := s.ingestBoundArtifact(ctx, ticket, "run", collectionBenchmark(s)); err != nil {
			t.Fatal(err)
		}
		collected = true
	}}
	if _, err := s.saveCycle(ctx, edit); !collected || !errors.Is(err, errOKRConflict) {
		t.Fatalf("collected=%t, edit=%v", collected, err)
	}
	key := okrRollupKey(b.Direction, b.Tenure, "cycle", "primary")
	row, err := s.get(ctx, okrRollupCollection, key)
	if err != nil || row == nil {
		t.Fatal("missing rollup", err)
	}
	state, err := okrDecode[okrwire.SeriesState](row)
	if err != nil || state.Current != 90 {
		t.Fatalf("lost committed measurement: current=%v, err=%v", state.Current, err)
	}
	if _, err := s.saveCycle(ctx, edit); err != nil {
		t.Fatal("edit did not recover on fresh snapshot", err)
	}
}

func TestRevocationAtLedgerCommitLeavesNoMeasurement(t *testing.T) {
	for _, kind := range []string{"bound", "manual", "artifact"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			s, f, b := collectionStore(t, okrwire.CycleStatusActive)
			ticket := bindForTest(t, s, f, b)
			fired := false
			s.records = &beforeLedgerCommit{RecordsPort: s.records, once: func() {
				fired = true
				_, err := s.setControls(ctx, okrwire.ControlsPatch{DirectionID: "direction", TenureID: "term", CollectionAuthorized: okrBool(false)})
				if err != nil {
					t.Fatal(err)
				}
			}}
			var err error
			switch kind {
			case "bound":
				_, err = s.ingestBoundArtifact(ctx, ticket, "run", collectionBenchmark(s))
			case "manual":
				_, err = s.recordObservation(ctx, okrObservationRequest(b.Direction, b.Tenure, "cycle", "sample", pilotCommit(1), 1, 90))
			case "artifact":
				_, err = s.ingestArtifact(ctx, benchmarkArtifactRequest(b.Direction, b.Tenure, "cycle", "sample", "linux-amd64", s.now(), "primary", 90))
			}
			if !fired || !errors.Is(err, errOKRForbidden) {
				t.Fatalf("revocation fired=%t, result=%v", fired, err)
			}
			rows, err := s.loadObservations(ctx, b.Direction, b.Tenure, "cycle")
			if err != nil || len(rows) != 0 {
				t.Fatalf("committed %d measurements on revocation: %v", len(rows), err)
			}
		})
	}
}
