package modapi

import (
	"context"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// ScheduleRunID is the scheduler's durable identity for one occurrence of an
// owned task. It is the only occurrence identity a consumer may use for
// idempotency.
type ScheduleRunID string

// OwnedScheduleID identifies the underlying scheduled task.
type OwnedScheduleID = assistantwire.ScheduledTaskID

// ErrScheduleUnavailable means the built-in schedules slot is not live for the
// calling module: it is unloaded, the slot is not declared, or its consumer
// is gone. Calls fail closed; a stale registration never silently succeeds.
var ErrScheduleUnavailable = errors.New("module schedule slot is not live")

// ErrScheduleNotEligible means a registered slot consumer admitted an
// occurrence only to find the tenure, cycle, permission or binding stale.
// The scheduler settles the occurrence as a quiet skip, not a failure retry.
var ErrScheduleNotEligible = errors.New("schedule occurrence is not eligible")

// OwnedScheduleReader is scoped by the host to one manager, loaded module and
// declared schedule slot. Inspect looks up a reverse binding by the owner's
// opaque key. A stale registration must return an error on every call.
type OwnedScheduleReader interface {
	Inspect(context.Context, string) (OwnedSchedule, error)
}

// OwnedSchedule is a live projection. Generation identifies the approved
// task definition. Activation changes when the module is unloaded and reloaded.
type OwnedSchedule struct {
	OwnerKey   string
	TaskID     OwnedScheduleID
	Generation uint64
	Activation uint64
	Enabled    bool
	Approved   bool
}

// ScheduleOccurrence is the scheduler-admitted occurrence handed to a slot
// consumer. RunID is the scheduler's durable run identity; it is the only
// occurrence identity a consumer may use for idempotency.
type ScheduleOccurrence struct {
	OwnerKey string
	TaskID   OwnedScheduleID
	RunID    ScheduleRunID
}

// ScheduleConsumer receives admitted occurrences for one declared slot. It
// performs the module's own admission and ledger commit; the scheduler stays
// the authority for timing and recovery.
type ScheduleConsumer interface {
	DispatchSchedule(context.Context, ScheduleOccurrence) error
}

// OwnedTaskSpec is the module policy for its one dedicated task. The host owns
// the task definition and generic task APIs cannot change it.
type OwnedTaskSpec struct {
	Slot string
	Key  string
	// Direction and Tenure name the authoritative seat the key belongs to. The
	// host stores them for the commit-boundary fence; the module cannot alter
	// them through the scheduler.
	Direction    string
	Tenure       string
	Title        string
	Repeat       string
	Time         string
	EveryMinutes int
	Cron         string
	Until        time.Time
}

// SchedulePort is the manager- and module-scoped built-in schedules port. It
// registers the module's live consumer and manages the reverse-bound task for
// one opaque owner key (a direction tenure).
type SchedulePort interface {
	// RegisterSlot binds a consumer to a slot declared in the module manifest.
	// The registration is live only while the module is loaded.
	RegisterSlot(slot string, consumer ScheduleConsumer) error
	// EnsureTask creates the dedicated task disabled on first use and returns
	// the reverse projection. Repeating the call for the same key is idempotent.
	EnsureTask(ctx context.Context, spec OwnedTaskSpec) (OwnedSchedule, error)
	// Inspect returns the current reverse binding for the owner key.
	Inspect(ctx context.Context, ownerKey string) (OwnedSchedule, error)
	// SetEnabled arms or disarms the task only when the exact reverse binding
	// still matches. Arming a task never replays disabled periods.
	SetEnabled(ctx context.Context, ownerKey string, enabled bool) (OwnedSchedule, error)
	// Retire disables the task only when key and task id match exactly.
	Retire(ctx context.Context, ownerKey string, taskID OwnedScheduleID) error
}

// ScheduleBackend is the manager-wide core implementation of owned-task
// storage. The kernel binds ModuleID before handing it to a module.
type ScheduleBackend interface {
	EnsureOwnedTask(ctx context.Context, moduleID ModuleID, spec OwnedTaskSpec) (OwnedSchedule, error)
	InspectOwnedTask(ctx context.Context, moduleID ModuleID, ownerKey string) (OwnedSchedule, error)
	SetOwnedTaskEnabled(ctx context.Context, moduleID ModuleID, ownerKey string, enabled bool) (OwnedSchedule, error)
	RetireOwnedTask(ctx context.Context, moduleID ModuleID, ownerKey string, taskID OwnedScheduleID) error
}

// RecordOwnershipFence is the host commit-boundary token for a module batch
// that belongs to one owned schedule. The kernel fills ModuleID from the
// caller's record space; the module supplies the binding identity it admitted.
type RecordOwnershipFence struct {
	OwnerKey   string
	TaskID     OwnedScheduleID
	Generation uint64
	Activation uint64
	TenureID   WorkspaceTenureID
}
