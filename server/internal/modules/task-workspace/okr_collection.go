package taskworkspace

import (
	"context"
	"errors"
	"strings"

	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/modules/task-workspace/okr/okrwire"
)

// One record for each direction tenure. Timing, enablement and script grants
// are authoritative in the scheduler and never copied into this record.
type collectionBinding struct {
	Direction  string `json:"direction_id"`
	Tenure     string `json:"tenure_id"`
	Task       string `json:"task_id"`
	Generation uint64 `json:"generation"`
}

func collectionKey(direction, tenure string) string {
	return "b/" + okrIDHash(direction) + "/" + okrIDHash(tenure)
}

func (s *okrStore) checkCollectionOwner(ctx context.Context, b collectionBinding, enabled bool) (uint64, error) {
	if s.directions == nil || s.schedules == nil || b.Direction == "" || b.Tenure == "" || b.Task == "" || b.Generation == 0 {
		return 0, errOKRForbidden
	}
	dir, err := s.directions.Direction(ctx, modapi.WorkspaceDirectionID(b.Direction))
	if err != nil {
		return 0, err
	}
	if string(dir.ID) != b.Direction || !dir.EndedAt.IsZero() || string(dir.TenureID) != b.Tenure {
		return 0, errOKRForbidden
	}
	key := collectionKey(b.Direction, b.Tenure)
	current, err := s.schedules.Inspect(ctx, key)
	if err != nil {
		return 0, err
	}
	if current.OwnerKey != key || string(current.TaskID) != b.Task || current.Generation != b.Generation || current.Activation == 0 || current.Enabled != enabled || !current.Approved {
		return 0, errOKRForbidden
	}
	return current.Activation, nil
}

// Stage a prepared, disabled task. A racing creator may only reuse the same
// reference. Neither caller may delete the winner's task on conflict.
func (s *okrStore) bindCollection(ctx context.Context, b collectionBinding) error {
	if err := s.ready(); err != nil {
		return err
	}
	if _, err := s.checkCollectionOwner(ctx, b, false); err != nil {
		return err
	}
	key := collectionKey(b.Direction, b.Tenure)
	op, err := okrPut(okrStateCollection, key, 0, []byte(key), b)
	if err != nil {
		return err
	}
	err = s.commit(ctx, []modapi.RecordOperation{op})
	if !errors.Is(err, errOKRConflict) {
		return err
	}
	record, err := s.get(ctx, okrStateCollection, key)
	if err != nil {
		return err
	}
	if record == nil {
		return errOKRConflict
	}
	existing, err := okrDecode[collectionBinding](record)
	if err != nil {
		return err
	}
	if existing != b {
		return errOKRConflict
	}
	return nil
}

type collectionAdmission struct {
	binding                                       collectionBinding
	cycle                                         string
	activation                                    uint64
	bindingRev, pointerRev, controlsRev, cycleRev modapi.RecordRevision
}

type collectionCycleView struct {
	cycle       string
	bindingRev  modapi.RecordRevision
	pointerRev  modapi.RecordRevision
	controlsRev modapi.RecordRevision
	cycleRev    modapi.RecordRevision
}

// activeCollectionCycle validates the explicit collection grant and the exact
// active cycle for a tenure without touching the scheduler task. Reconciliation
// uses it to decide whether to arm; admission additionally requires the live
// reverse binding and enabled task.
func (s *okrStore) activeCollectionCycle(ctx context.Context, direction, tenure string) (collectionCycleView, error) {
	var view collectionCycleView
	controls, controlRev, err := s.controls(ctx, direction, tenure)
	if err != nil {
		return view, err
	}
	if !controls.CollectionAuthorized {
		return view, errOKRForbidden
	}
	active, err := s.get(ctx, okrStateCollection, okrActiveKey(direction, tenure))
	if err != nil {
		return view, err
	}
	if active == nil {
		return view, errOKRForbidden
	}
	ptr, err := okrDecode[okrActivePointer](active)
	if err != nil {
		return view, err
	}
	if string(ptr.DirectionID) != direction || string(ptr.TenureID) != tenure || ptr.CycleID == "" {
		return view, errOKRForbidden
	}
	snapshot, cycleRecord, err := s.cycle(ctx, direction, tenure, string(ptr.CycleID))
	if err != nil {
		return view, err
	}
	c := snapshot.Cycle
	if c.ID != ptr.CycleID || c.DirectionID != ptr.DirectionID || c.TenureID != ptr.TenureID || c.Status != okrwire.CycleStatusActive {
		return view, errOKRForbidden
	}
	view.cycle = string(c.ID)
	view.pointerRev = revisionOf(active)
	view.controlsRev = controlRev
	view.cycleRev = revisionOf(cycleRecord)
	return view, nil
}

// No fallback to the latest historical tenure or to a default cycle.
func (s *okrStore) admitCollection(ctx context.Context, direction, tenure string) (collectionAdmission, error) {
	var denied collectionAdmission
	if direction == "" || tenure == "" {
		return denied, errOKRForbidden
	}
	record, err := s.get(ctx, okrStateCollection, collectionKey(direction, tenure))
	if err != nil {
		return denied, err
	}
	if record == nil {
		return denied, errOKRForbidden
	}
	b, err := okrDecode[collectionBinding](record)
	if err != nil {
		return denied, err
	}
	if b.Direction != direction || b.Tenure != tenure {
		return denied, errOKRForbidden
	}
	view, err := s.activeCollectionCycle(ctx, direction, tenure)
	if err != nil {
		return denied, err
	}
	activation, err := s.checkCollectionOwner(ctx, b, true)
	if err != nil {
		return denied, err
	}
	return collectionAdmission{binding: b, cycle: view.cycle, activation: activation, bindingRev: revisionOf(record), pointerRev: view.pointerRev, controlsRev: view.controlsRev, cycleRev: view.cycleRev}, nil
}

func okrStateCheck(key string, revision modapi.RecordRevision) modapi.RecordOperation {
	return modapi.RecordOperation{Op: modapi.RecordOpCheck, Collection: modapi.RecordCollection(okrStateCollection), Key: okrKey(key), Expected: revision}
}

// Only the scheduler adapter supplies the occurrence and admission. A report
// cannot select its own destination, receipt identity or mainline order.
func (s *okrStore) ingestBoundArtifact(ctx context.Context, ticket collectionAdmission, occurrence string, in okrwire.ArtifactIngestRequest) (okrwire.ArtifactIngestResult, error) {
	if strings.TrimSpace(occurrence) == "" || len(occurrence) > 256 || in.DirectionID != "" || in.TenureID != "" || in.CycleID != "" || in.MainlineOrder != nil || in.IdempotencyKey != "" || in.ArtifactID != "" {
		return okrwire.ArtifactIngestResult{}, errOKRForbidden
	}
	b := ticket.binding
	if b.Direction == "" || b.Tenure == "" || ticket.cycle == "" || ticket.activation == 0 {
		return okrwire.ArtifactIngestResult{}, errOKRForbidden
	}
	in.DirectionID = okrwire.DirectionID(b.Direction)
	in.TenureID = okrwire.TenureID(b.Tenure)
	in.CycleID = okrwire.CycleID(ticket.cycle)
	in.ArtifactID = okrwire.ArtifactID("bound-" + okrIDHash(ticket.cycle) + "-" + okrIDHash(b.Task) + "-" + okrIDHash(occurrence))
	return s.ingestArtifactWithAdmission(ctx, in, &ticket)
}
