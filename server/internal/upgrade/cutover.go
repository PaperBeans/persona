package upgrade

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/managerconf"
	"github.com/nwverse/persona/server/internal/operations/backup"
	"github.com/nwverse/persona/server/internal/update"
)

// CutoverPlan binds each predecessor generation to the identity of its active database.
// It contains no connection information and can be persisted across the process handoff.
type CutoverPlan struct{ changes []databaseChange }

type databaseChange struct {
	Part     string `json:"part"`
	Identity string `json:"identity"`
	From     int64  `json:"from_generation"`
}

func (p CutoverPlan) Empty() bool { return len(p.changes) == 0 }

// IncludesDatabase checks the identity observed by a stopped writer against the selected database.
func (p CutoverPlan) IncludesDatabase(track db.MigrationTrack, identity string) bool {
	return slices.ContainsFunc(p.changes, func(c databaseChange) bool {
		return c.Part == track.String() && c.Identity == identity
	})
}

func (p CutoverPlan) Parts() []string {
	parts := make([]string, len(p.changes))
	for i, c := range p.changes {
		parts[i] = c.Part
	}
	return parts
}

// Select adds a declared transition only when the live ledger is at its predecessor generation.
func (p *CutoverPlan) Select(ctx context.Context, active *db.DB, ledger db.MigrationLedger, track db.MigrationTrack, from int64) error {
	if from == 0 || ledger.Fresh() {
		return nil
	}
	switch generation := ledger.Generation(track); {
	case generation < from:
		return fmt.Errorf("%w: %s database is at generation %d, before required predecessor %d", db.ErrMigrationPrerequisite, track, generation, from)
	case generation > from:
		return nil
	}
	identity, err := active.Identity(ctx)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(p.changes, func(c databaseChange) bool { return c.Identity == identity || c.Part == track.String() }) {
		return errors.New("controlled migrations require one active database per track")
	}
	p.changes = append(p.changes, databaseChange{track.String(), identity, from})
	return nil
}

// StartupGeneration is the generation this candidate would open after applying the selected transitions.
func (p CutoverPlan) StartupGeneration(track db.MigrationTrack, live int64) int64 {
	if change := p.changeFor(track.String()); change.From != 0 {
		return change.From + 1
	}
	return live
}

func (p CutoverPlan) changeFor(part string) databaseChange {
	for _, change := range p.changes {
		if change.Part == part {
			return change
		}
	}
	return databaseChange{}
}

// VerifySplitManager proves that the configured Manager is the separate database with the live Manager data.
// A fresh split has no copy in the Hub. A move from a shared database must identify both peers.
func VerifySplitManager(ctx context.Context, hub, manager *db.DB) error {
	hubID, err := hub.Identity(ctx)
	if err != nil {
		return err
	}
	managerID, err := manager.Identity(ctx)
	if err != nil {
		return err
	}
	_, out, err := hub.ManagerMovePeers(ctx)
	if err != nil {
		return err
	}
	in, _, err := manager.ManagerMovePeers(ctx)
	if err != nil {
		return err
	}
	if hubID != managerID {
		if in == hubID && out == managerID {
			return nil
		}
		if in == "fresh install" && out == "" {
			shared, err := hub.HasManagerData(ctx)
			if err != nil || !shared {
				return err
			}
		}
	}
	return errors.New("active Hub and Manager databases do not have matching move records")
}

// BackupRoot is owned by the installation journal. Operators retain it separately from Web Development backups.
func (s InstallState) BackupRoot() string { return s.path("backups") }

func (s InstallState) BackupPath(candidate CandidateID, now time.Time) string {
	return filepath.Join(s.BackupRoot(), "snapshot-"+now.UTC().Format("20060102T150405.000000000Z")+"-"+candidate.String())
}

type cutoverDatabase struct {
	database *db.DB
	track    db.MigrationTrack
	ledger   db.MigrationLedger
	unit     MigrationUnit
}

// CutoverStartupReserve leaves time for the candidate to serve after the cutover or report a pre-commit failure.
const CutoverStartupReserve = 30 * time.Second

const minimumCommitBudget = 30 * time.Second

// ExecuteCutover backs up the stopped databases and crosses the durable commit boundary once. All validation and
// backup failures before MarkMayCommit leave rollback available. A transaction error after that marker preserves
// the fence and recovery material. Targets includes every active track the candidate will open.
func (s InstallState) ExecuteCutover(ctx context.Context, id AttemptID, registry Registry,
	compatibility func(db.MigrationTrack) db.CompatibilityPolicy, targets []backup.Target,
	archive backup.ControlledBackup, programs []update.Swapped, progress func(int), mayCommit func(), logf func(string, ...any)) error {
	// Use a separate lock from the journal: a rolling-back supervisor must be able to claim the attempt while
	// a backup is in flight, and a second candidate must never publish or commit the same attempt concurrently.
	if err := backup.PrepareControlledBackupRoot(s.BackupRoot()); err != nil {
		return err
	}
	unlock, err := managerconf.LockDir(s.BackupRoot())
	if err != nil {
		return err
	}
	defer unlock()
	status, err := s.Inspect()
	if err != nil {
		return err
	}
	if status.AttemptID() != id || status.Phase() != Quiesced() || status.Intent().Cutover().Empty() {
		return ErrInstallTransition
	}
	plan := status.Intent().Cutover()
	var databases []backup.ControlledDatabase
	for _, change := range plan.changes {
		i := slices.IndexFunc(targets, func(target backup.Target) bool { return target.Part == change.Part })
		if i < 0 {
			return ErrInstallState
		}
		target := targets[i]
		active, err := change.open(ctx, target, registry)
		if err != nil {
			return err
		}
		active.database.Close()
		databases = append(databases, backup.NewControlledDatabase(target, change.Identity, change.From, change.From+1))
	}
	destination, _, previous := status.Intent().RecoveryMaterial()
	var sources []string
	var archivePrograms []backup.ControlledProgram
	for _, program := range programs {
		if !filepath.IsAbs(program.Target) {
			return ErrInstallState
		}
		if program.Prev != "" {
			sources = append(sources, program.Prev)
		}
		archivePrograms = append(archivePrograms, backup.NewControlledProgram(program.Target, program.Prev))
	}
	if filepath.Dir(destination) != s.BackupRoot() || !slices.Equal(previous, sources) {
		return ErrInstallState
	}
	if err := archive.Save(ctx, destination, archivePrograms, databases, progress); err != nil {
		return err
	}
	if err := backup.RotateControlledBackups(s.BackupRoot()); err != nil && logf != nil {
		logf("rotate controlled upgrade backups: %v", err)
	}
	migrations := make(map[string]cutoverDatabase, len(plan.changes))
	for _, target := range targets {
		change := plan.changeFor(target.Part)
		active, err := change.open(ctx, target, registry)
		if err != nil {
			return err
		}
		defer active.database.Close()
		generation := plan.StartupGeneration(active.track, active.ledger.Generation(active.track))
		if err := active.ledger.RequireWritableAt(compatibility(active.track), generation); err != nil {
			return err
		}
		if change.From != 0 {
			migrations[change.Part] = active
		}
	}
	// A completed backup can leave almost no time for SQL. Keep rollback available in that case.
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < minimumCommitBudget {
		return fmt.Errorf("controlled migration needs at least %s to commit: %w", minimumCommitBudget, context.DeadlineExceeded)
	}
	if err := s.markCutoverMayCommit(id); err != nil {
		return err
	}
	if mayCommit != nil {
		mayCommit()
	}
	for _, change := range plan.changes {
		m := migrations[change.Part]
		if _, err := m.unit.Apply(ctx, m.database, AuthorizeMigration(m.database, m.unit, true)); err != nil {
			return errors.Join(err, s.RecordCommitUnknown(id))
		}
	}
	return s.RecordCommitted(id)
}

func (c databaseChange) open(ctx context.Context, target backup.Target, registry Registry) (cutoverDatabase, error) {
	var track db.MigrationTrack
	var sets db.Sets
	switch target.Part {
	case db.HubMigrationTrack().String():
		track, sets = db.HubMigrationTrack(), db.HubSet
	case db.ManagerMigrationTrack().String():
		track, sets = db.ManagerMigrationTrack(), db.ManagerSet
	default:
		return cutoverDatabase{}, ErrInstallState
	}
	d, err := db.Attach(ctx, target.URL, sets)
	if err != nil {
		return cutoverDatabase{}, err
	}
	ledger, err := db.ReadMigrationLedger(ctx, d)
	var unit MigrationUnit
	if err == nil && c.From != 0 {
		unit, err = c.match(ctx, d, track, ledger, registry)
	}
	if err != nil {
		d.Close()
		return cutoverDatabase{}, err
	}
	return cutoverDatabase{database: d, track: track, ledger: ledger, unit: unit}, nil
}

func (c databaseChange) match(ctx context.Context, d *db.DB, track db.MigrationTrack, ledger db.MigrationLedger, registry Registry) (MigrationUnit, error) {
	identity, err := d.Identity(ctx)
	if err != nil {
		return MigrationUnit{}, err
	}
	if identity != c.Identity {
		return MigrationUnit{}, errors.New("configured database no longer matches the database admitted for cutover")
	}
	unit, found := registry.MatchMigration(track, ledger)
	if !found || !unit.RequiresStoppedBackup() || unit.migration.FromGeneration != c.From {
		return MigrationUnit{}, fmt.Errorf("candidate has no applicable controlled migration for %s generation %d", track, c.From)
	}
	return unit, nil
}
