package taskworkspace

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/modules/task-workspace/okr/okrwire"
)

type fakeSchedulePort struct {
	tasks      map[string]modapi.OwnedSchedule
	enabled    map[string]bool
	retired    []retireCall
	ensureErrs map[string]error
	setErrs    map[string]error
}

type retireCall struct {
	key    string
	taskID modapi.OwnedScheduleID
}

func newFakeSchedulePort() *fakeSchedulePort {
	return &fakeSchedulePort{
		tasks:      map[string]modapi.OwnedSchedule{},
		enabled:    map[string]bool{},
		ensureErrs: map[string]error{},
		setErrs:    map[string]error{},
	}
}

func (p *fakeSchedulePort) RegisterSlot(string, modapi.ScheduleConsumer) error { return nil }

func (p *fakeSchedulePort) EnsureTask(_ context.Context, spec modapi.OwnedTaskSpec) (modapi.OwnedSchedule, error) {
	if err := p.ensureErrs[spec.Key]; err != nil {
		return modapi.OwnedSchedule{}, err
	}
	if cur, ok := p.tasks[spec.Key]; ok {
		return cur, nil
	}
	cur := modapi.OwnedSchedule{
		OwnerKey: spec.Key, TaskID: modapi.OwnedScheduleID("task-" + spec.Key),
		Generation: 1, Activation: 1, Approved: true, Enabled: false,
	}
	p.tasks[spec.Key] = cur
	return cur, nil
}

func (p *fakeSchedulePort) Inspect(_ context.Context, key string) (modapi.OwnedSchedule, error) {
	cur, ok := p.tasks[key]
	if !ok {
		return modapi.OwnedSchedule{}, modapi.ErrScheduleNotEligible
	}
	cur.Enabled = p.enabled[key]
	return cur, nil
}

func (p *fakeSchedulePort) SetEnabled(_ context.Context, key string, enabled bool) (modapi.OwnedSchedule, error) {
	if err := p.setErrs[key]; err != nil {
		return modapi.OwnedSchedule{}, err
	}
	cur, ok := p.tasks[key]
	if !ok {
		return modapi.OwnedSchedule{}, modapi.ErrScheduleNotEligible
	}
	p.enabled[key] = enabled
	cur.Enabled = enabled
	p.tasks[key] = cur
	return cur, nil
}

func (p *fakeSchedulePort) Retire(_ context.Context, key string, taskID modapi.OwnedScheduleID) error {
	cur, ok := p.tasks[key]
	if !ok || cur.TaskID != taskID {
		return modapi.ErrScheduleNotEligible
	}
	p.enabled[key] = false
	cur.Enabled = false
	p.tasks[key] = cur
	p.retired = append(p.retired, retireCall{key: key, taskID: taskID})
	return nil
}

type reconcileDirectionLister struct {
	seat modapi.WorkspaceDirection
	dirs []modapi.WorkspaceDirection
}

func (l *reconcileDirectionLister) Direction(_ context.Context, id modapi.WorkspaceDirectionID) (modapi.WorkspaceDirection, error) {
	for _, d := range l.dirs {
		if string(d.ID) == string(id) {
			return d, nil
		}
	}
	return l.seat, nil
}

func (l *reconcileDirectionLister) Directions(context.Context) ([]modapi.WorkspaceDirection, error) {
	return l.dirs, nil
}

func reconcileFixture(t *testing.T, status okrwire.CycleStatus) (*okrStore, *fakeSchedulePort, *reconcileDirectionLister, collectionBinding) {
	t.Helper()
	s, _, b := collectionStore(t, status)
	port := newFakeSchedulePort()
	lister := &reconcileDirectionLister{dirs: []modapi.WorkspaceDirection{{
		ID: modapi.WorkspaceDirectionID(b.Direction), TenureID: modapi.WorkspaceTenureID(b.Tenure),
	}}}
	s.directions = lister
	s.directionLister = lister
	s.schedules = port
	s.owned = port
	return s, port, lister, b
}

func TestReconcileBindsBeforeArming(t *testing.T) {
	ctx := t.Context()
	s, port, _, b := reconcileFixture(t, okrwire.CycleStatusActive)

	if err := s.reconcileCollections(ctx); err != nil {
		t.Fatal(err)
	}
	key := collectionKey(b.Direction, b.Tenure)
	cur, err := port.Inspect(ctx, key)
	if err != nil || !cur.Enabled {
		t.Fatalf("task not armed: %+v err=%v", cur, err)
	}
	record, err := s.get(ctx, okrStateCollection, key)
	if err != nil || record == nil {
		t.Fatalf("reverse binding missing: %v", err)
	}
	stored, err := okrDecode[collectionBinding](record)
	if err != nil || stored.Task != string(cur.TaskID) || stored.Generation != cur.Generation {
		t.Fatalf("binding %+v does not match task %+v", stored, cur)
	}

	// A second sweep is idempotent and does not replay or toggle.
	before := cur.TaskID
	if err := s.reconcileCollections(ctx); err != nil {
		t.Fatal(err)
	}
	again, _ := port.Inspect(ctx, key)
	if again.TaskID != before || !again.Enabled {
		t.Fatalf("second sweep changed task: %+v", again)
	}
}

func TestReconcileDoesNotArmWithoutGrant(t *testing.T) {
	ctx := t.Context()
	s, port, _, b := reconcileFixture(t, okrwire.CycleStatusActive)
	if _, err := s.setControls(ctx, okrwire.ControlsPatch{
		DirectionID: okrwire.DirectionID(b.Direction), TenureID: okrwire.TenureID(b.Tenure),
		CollectionAuthorized: okrBool(false),
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.reconcileCollections(ctx); err != nil {
		t.Fatal(err)
	}
	key := collectionKey(b.Direction, b.Tenure)
	cur, err := port.Inspect(ctx, key)
	if err != nil || cur.Enabled {
		t.Fatalf("task armed without collection grant: %+v err=%v", cur, err)
	}
}

func TestReconcileRetiresEndedTenureByExactIdentity(t *testing.T) {
	ctx := t.Context()
	s, port, lister, b := reconcileFixture(t, okrwire.CycleStatusActive)
	if err := s.reconcileCollections(ctx); err != nil {
		t.Fatal(err)
	}
	key := collectionKey(b.Direction, b.Tenure)
	taskID := port.tasks[key].TaskID

	ended := lister.dirs[0]
	ended.EndedAt = time.Unix(100, 0).UTC()
	lister.dirs[0] = ended
	if err := s.reconcileCollections(ctx); err != nil {
		t.Fatal(err)
	}
	if len(port.retired) != 1 || port.retired[0].key != key || port.retired[0].taskID != taskID {
		t.Fatalf("retirements = %+v, want exact %s/%s", port.retired, key, taskID)
	}
	if port.enabled[key] {
		t.Fatal("ended tenure task stayed enabled")
	}
}

func TestReconcileContinuesAfterPartialFailure(t *testing.T) {
	ctx := t.Context()
	s, port, lister, b := reconcileFixture(t, okrwire.CycleStatusActive)
	other := modapi.WorkspaceDirection{ID: "other-dir", TenureID: "other-term"}
	lister.dirs = append(lister.dirs, other)
	otherKey := collectionKey(string(other.ID), string(other.TenureID))
	port.ensureErrs[otherKey] = errors.New("store unavailable")

	err := s.reconcileCollections(ctx)
	if err == nil {
		t.Fatal("partial failure must be reported")
	}
	if !errors.Is(err, port.ensureErrs[otherKey]) {
		t.Fatalf("unexpected join: %v", err)
	}
	// The healthy tenure was still bound and armed.
	key := collectionKey(b.Direction, b.Tenure)
	cur, inspectErr := port.Inspect(ctx, key)
	if inspectErr != nil || !cur.Enabled {
		t.Fatalf("healthy tenure not reconciled: %+v %v", cur, inspectErr)
	}
}
