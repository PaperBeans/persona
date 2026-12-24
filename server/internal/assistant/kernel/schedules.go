package kernel

import (
	"context"
	"fmt"
	"slices"

	"github.com/nwverse/persona/server/internal/modapi"
)

// Schedules serves the module's declared built-in schedules slot. Task
// storage and activation live in the manager-wide backend; registration is
// indexed by this host and becomes live only in an admitted Kernel generation.
func (h *host) Schedules() modapi.SchedulePort {
	return scopedSchedulePort{moduleID: modapi.ModuleID(h.info.ID), host: h, backend: h.ports.Schedules}
}

type scopedSchedulePort struct {
	moduleID modapi.ModuleID
	host     *host
	backend  modapi.ScheduleBackend
}

func (p scopedSchedulePort) RegisterSlot(slot string, consumer modapi.ScheduleConsumer) error {
	switch {
	case !slices.Contains(p.host.info.Schedules, slot):
		return fmt.Errorf("schedule slot %q is not in the manifest's schedules", slot)
	case consumer == nil:
		return fmt.Errorf("schedule slot %q needs a consumer", slot)
	}
	key := slotKey(string(p.moduleID), slot)
	if _, ok := p.host.slots[key]; ok {
		return fmt.Errorf("schedule slot %q added twice", slot)
	}
	p.host.slots[key] = consumer
	p.host.slotOrder = append(p.host.slotOrder, key)
	return nil
}

func (p scopedSchedulePort) EnsureTask(ctx context.Context, spec modapi.OwnedTaskSpec) (modapi.OwnedSchedule, error) {
	if p.backend == nil {
		return modapi.OwnedSchedule{}, modapi.ErrScheduleUnavailable
	}
	return p.backend.EnsureOwnedTask(ctx, p.moduleID, spec)
}

func (p scopedSchedulePort) Inspect(ctx context.Context, ownerKey string) (modapi.OwnedSchedule, error) {
	if p.backend == nil {
		return modapi.OwnedSchedule{}, modapi.ErrScheduleUnavailable
	}
	return p.backend.InspectOwnedTask(ctx, p.moduleID, ownerKey)
}

func (p scopedSchedulePort) SetEnabled(ctx context.Context, ownerKey string, enabled bool) (modapi.OwnedSchedule, error) {
	if p.backend == nil {
		return modapi.OwnedSchedule{}, modapi.ErrScheduleUnavailable
	}
	return p.backend.SetOwnedTaskEnabled(ctx, p.moduleID, ownerKey, enabled)
}

func (p scopedSchedulePort) Retire(ctx context.Context, ownerKey string, taskID modapi.OwnedScheduleID) error {
	if p.backend == nil {
		return modapi.ErrScheduleUnavailable
	}
	return p.backend.RetireOwnedTask(ctx, p.moduleID, ownerKey, taskID)
}
