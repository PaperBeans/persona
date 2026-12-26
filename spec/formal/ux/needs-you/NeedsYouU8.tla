---- MODULE NeedsYouU8 ----
(* Bounded L1 TLA+ model of the U8 needs-you / owner-attention cross-surface
   conservation contract (docs/review/ux-invariants.md,
   docs/operations/dual-track-verification.md).

   Modeled facts:
   * Two owner requests (r1 owned by the main scope, r2 owned by direction d1)
     move through the lifecycle phases active, deferred, dismissed,
     briefingHeld, canWait, parked, superseded, supervisorHeld and resolved
     (r2 is bounded to active and canWait, the states the rollup and
     direction-scope probes need).
   * Count surfaces are partitioned by scope: mainTray and mainBadge for the
     main scope, d1Tree for direction d1, plus the pipeline dock. The dock is
     either the owning surface of a cardless role_pipeline owner action or a
     view of the same slot; it never adds a second count.
   * Parent-child rollup: r1 is the parent and r2 is the child. In
     parentWaiting the visible parent carries the child's action (the child is
     not counted separately); in parentParked the parent is suppressed and the
     child's action is counted on its own.
   * Visibility of r1: visible, folded, overflow, archived and muted. Muted
     rows stay listed but are not counted (listed_not_counted); archived and
     overflow rows are not listed; the visible section header never counts
     overflow.
   * One canonical server projection P(t) carries the phase, owner scope,
     visibility, rollup and pipeline state; clients compute counts from P.
     Snapshots and pushes are generation fenced: a snapshot from generation 0
     carries the initial active state and must never override a client that has
     applied generation 1 (answered, dismissed, deferred or handed-off items).
     The client view is abstracted by viewActive1 and viewSynced1 (view equals
     the current phase); lastPush records whether the last push was applied or
     rejected. Core summary and legacy direction tree counts are reconciled
     from the canonical total at convergence; phase/rollup transitions leave
     the legacy tree lagging in a non-converged state so transient drift is
     reachable before reconciliation, while clientRows never exceeds the
     canonical request count.
   * Unknown server counts remain reported as "unknown", never silently 0.
     The client report state is an independent variable updated by Init and the
     count-availability transitions.

   Strict = TRUE models the current guards. Strict = FALSE is the ablation
   that disables the guards (suppression, visibility, rollup carrying, scope
   fencing, dock view ownership and snapshot fencing) and must be caught by
   TLC. *)

EXTENDS Integers, TLC

CONSTANT Strict

Reqs == {"r1", "r2"}
Phases == {"active", "deferred", "dismissed", "briefingHeld", "canWait", "parked", "superseded", "supervisorHeld", "resolved"}
Phases2 == {"active", "canWait"}
SuppressedPhases == {"deferred", "dismissed", "briefingHeld", "canWait", "parked", "superseded", "supervisorHeld", "resolved"}
Owners == {"main", "d1"}
Visibilities == {"visible", "folded", "overflow", "archived", "muted"}
Slots == {"mainTray", "mainBadge", "dock"}
MainSurfaces == {"mainTray", "mainBadge"}
D1Surfaces == {"d1Tree"}
ScopeSurfaces(scope) == IF scope = "main" THEN MainSurfaces ELSE D1Surfaces
Surfaces == {"mainTray", "mainBadge", "d1Tree", "dock"}
ReportedStates == {"unknown", "zero", "counted"}
PushStates == {"none", "applied", "rejected"}

VARIABLES
  phase1, phase2,       (* server-canonical lifecycle phase per request *)
  viewActive1,          (* client view of r1 is still the active state *)
  viewSynced1,          (* client view of r1 equals the canonical phase *)
  visible1,             (* visibility policy of r1 *)
  slot1,                (* owning slot of r1: mainTray, mainBadge or dock *)
  pipeline,             (* r1 is a cardless role_pipeline owner action *)
  fenced1,              (* client applied a non-active local/snapshot state *)
  rollup,               (* none | parentWaiting | parentParked *)
  gen,                  (* server projection generation in 0..1 *)
  appliedGen,           (* last client-applied snapshot generation in 0..1 *)
  pendingReads,         (* at most one in-flight read generation: {} or {0} or {1} *)
  serverKnown,          (* server count projection is known *)
  reported,             (* client-reported count state: unknown | zero | counted *)
  clientRows,           (* client-displayed request rows; never more than canonical 2 *)
  coreSummary,          (* Core task summary count *)
  legacyTree,           (* legacy direction-tree count *)
  lastPush              (* none | applied | rejected: last push outcome *)

vars == <<phase1, phase2, viewActive1, viewSynced1, visible1, slot1, pipeline,
          fenced1, rollup, gen, appliedGen, pendingReads, serverKnown,
          reported, clientRows, coreSummary, legacyTree, lastPush>>

(* ---------------------------------------------------------------------------
   Static per-request accessors
   --------------------------------------------------------------------------- *)

OwnerOf(r) == IF r = "r1" THEN "main" ELSE "d1"
PhaseOf(r) == IF r = "r1" THEN phase1 ELSE phase2
SlotOf(r) == IF r = "r1" THEN slot1 ELSE "d1Tree"
VisibleOf(r) == IF r = "r1" THEN visible1 ELSE "visible"
PipelineOf(r) == IF r = "r1" THEN pipeline ELSE FALSE

SurfaceScope(s) ==
  IF s = "d1Tree" THEN "d1"
  ELSE IF s \in MainSurfaces THEN "main"
  ELSE "pipeline"

ScopeHome(r) == IF OwnerOf(r) = "main" THEN "mainTray" ELSE "d1Tree"

(* ---------------------------------------------------------------------------
   Policy guards
   --------------------------------------------------------------------------- *)

IsSuppressedPhase(r) == IF Strict THEN PhaseOf(r) \in SuppressedPhases ELSE FALSE

CarriedChild(r) == IF Strict THEN (r = "r2" /\ rollup = "parentWaiting") ELSE FALSE

CountedVisibility(r) ==
  IF Strict THEN ((r = "r1" /\ visible1 \in {"visible", "folded", "overflow"}) \/ r = "r2") ELSE TRUE

InScope(r, s) == IF Strict THEN SurfaceScope(s) = OwnerOf(r) ELSE (SurfaceScope(s) = OwnerOf(r) \/ gen = 1)

DockOwns(r) == IF Strict THEN (r = "r1" /\ slot1 = "dock") ELSE PipelineOf(r)

Listed(r) ==
  PhaseOf(r) = "active" /\ ~CarriedChild(r) /\
  (IF r = "r1" THEN visible1 \in {"visible", "folded", "muted"} ELSE TRUE)
ListedNotCounted(r) ==
  Listed(r) /\ (IF r = "r1" THEN visible1 = "muted" ELSE FALSE)

CountableActive(r) ==
  PhaseOf(r) = "active"
  /\ (IF r = "r1" THEN visible1 \in {"visible", "folded", "overflow"} ELSE TRUE)
  /\ ~CarriedChild(r)
  /\ serverKnown

HasActiveCount ==
  \E r \in Reqs :
    PhaseOf(r) = "active"
    /\ (IF r = "r1" THEN visible1 \in {"visible", "folded", "overflow"} ELSE TRUE)
    /\ ~CarriedChild(r)

(* ---------------------------------------------------------------------------
   Derived counts
   --------------------------------------------------------------------------- *)

DockCount(r) ==
  IF ~serverKnown \/ ~CountedVisibility(r) \/ IsSuppressedPhase(r) \/ CarriedChild(r) THEN 0
  ELSE IF PipelineOf(r) /\ DockOwns(r) THEN 1
  ELSE 0

Count(r, s) ==
  IF ~serverKnown \/ ~CountedVisibility(r) \/ IsSuppressedPhase(r) \/ CarriedChild(r) THEN 0
  ELSE IF s = "dock" THEN DockCount(r)
  ELSE IF s = "d1Tree" THEN (IF r = "r2" THEN 1 ELSE (IF InScope(r, s) /\ SlotOf(r) /= "dock" THEN 1 ELSE 0))
  ELSE IF s = "mainTray" THEN (IF r = "r1" /\ slot1 = "mainTray" THEN 1 ELSE 0)
  ELSE IF s = "mainBadge" THEN (IF r = "r1" /\ slot1 = "mainBadge" THEN 1
                                ELSE IF r = "r1" /\ rollup = "none" /\ ~Strict /\ gen = 1 /\ slot1 /= "dock" THEN 1 ELSE 0)
  ELSE 0

SumAll(r) ==
  Count(r, "mainTray") + Count(r, "mainBadge") + Count(r, "d1Tree") + Count(r, "dock")

SumScope(r, scope) ==
  IF scope = "main" THEN Count(r, "mainTray") + Count(r, "mainBadge") ELSE Count(r, "d1Tree")

CanonicalTotal == SumAll("r1") + SumAll("r2")

HeaderCount(r) ==
  IF Strict /\ r = "r1" /\ visible1 = "overflow" THEN 0 ELSE SumAll(r)

SnapshotPhase(g, r) == IF g = 0 THEN "active" ELSE PhaseOf(r)

Converged ==
  /\ appliedGen = gen
  /\ pendingReads = {}
  /\ viewSynced1

CountedVisibility1(vis) ==
  IF Strict THEN vis \in {"visible", "folded", "overflow"} ELSE TRUE

(* Next-state canonical count total for the projection variables. This mirrors
   SumAll("r1") + SumAll("r2") with the changed variables passed explicitly so
   coreSummary can follow the canonical total eagerly while legacyTree lags
   until convergence or explicit reconciliation. *)
R1TotalFor(ph, vis, slot, pipe, ru, known, g) ==
  IF ~known \/ ~CountedVisibility1(vis) \/
     (IF Strict THEN ph \in SuppressedPhases ELSE FALSE)
  THEN 0
  ELSE
    (IF pipe /\ (IF Strict THEN slot = "dock" ELSE TRUE) THEN 1 ELSE 0)
    + (IF ~Strict /\ g = 1 /\ slot /= "dock" THEN 1 ELSE 0)
    + (IF slot = "mainTray" THEN 1 ELSE 0)
    + (IF slot = "mainBadge" THEN 1
       ELSE IF ru = "none" /\ ~Strict /\ g = 1 /\ slot /= "dock" THEN 1 ELSE 0)

R2TotalFor(ph, ru, known) ==
  IF ~known \/ (IF Strict THEN ph \in SuppressedPhases ELSE FALSE)
     \/ (IF Strict THEN ru = "parentWaiting" ELSE FALSE)
  THEN 0 ELSE 1

TotalFor(ph1, ph2, vis, slot, pipe, ru, known, g) ==
  R1TotalFor(ph1, vis, slot, pipe, ru, known, g) + R2TotalFor(ph2, ru, known)

RowsFor(ph1, ph2, vis, ru) ==
  (IF ph1 = "active" /\ vis \in {"visible", "folded", "muted"} THEN 1 ELSE 0)
  + (IF ph2 = "active" /\
        ~(IF Strict THEN ru = "parentWaiting" ELSE FALSE) THEN 1 ELSE 0)

TotalNow ==
  TotalFor(phase1, phase2, visible1, slot1, pipeline, rollup, serverKnown, gen)

RowsNow ==
  RowsFor(phase1, phase2, visible1, rollup)

(* Every transition refreshes the client row count and the eager Core summary.
   The legacy direction tree follows only once the next state is converged, so
   transient drift is reachable while convergence always reconciles it. *)

(* ---------------------------------------------------------------------------
   Initial state
   --------------------------------------------------------------------------- *)

Init ==
  /\ phase1 = "active" /\ phase2 = "active"
  /\ viewActive1 = TRUE /\ viewSynced1 = TRUE
  /\ visible1 = "visible"
  /\ slot1 = "mainTray"
  /\ pipeline = FALSE
  /\ fenced1 = FALSE
  /\ rollup = "none"
  /\ gen = 0
  /\ appliedGen = 0
  /\ pendingReads = {}
  /\ serverKnown = TRUE
  /\ reported = "counted"
  /\ clientRows = 2
  /\ coreSummary = 2
  /\ legacyTree = 2
  /\ lastPush = "none"

(* ---------------------------------------------------------------------------
   Generation-fenced snapshot reads and pushes
   --------------------------------------------------------------------------- *)

StartRead ==
  /\ pendingReads = {}
  /\ pendingReads' = {gen}
  /\ lastPush' = "none"
  /\ clientRows' = RowsNow
  /\ coreSummary' = TotalNow
  /\ legacyTree' =
       IF (TRUE)
       THEN TotalNow
       ELSE legacyTree
  /\ UNCHANGED <<phase1, phase2, viewActive1, viewSynced1, visible1, slot1, pipeline, fenced1, rollup, gen, appliedGen, serverKnown, reported>>

ApplySnapshot(g) ==
  /\ pendingReads = {g}
  /\ pendingReads' = {}
  /\ IF Strict
     THEN IF g >= appliedGen
          THEN (appliedGen' = g
                /\ viewActive1' = (SnapshotPhase(g, "r1") = "active")
                /\ viewSynced1' = (SnapshotPhase(g, "r1") = phase1))
          ELSE (appliedGen' = appliedGen /\ viewActive1' = viewActive1 /\ viewSynced1' = viewSynced1)
     ELSE (appliedGen' = g
           /\ viewActive1' = (SnapshotPhase(g, "r1") = "active")
           /\ viewSynced1' = (SnapshotPhase(g, "r1") = phase1))
  /\ lastPush' = "none"
  /\ clientRows' = RowsNow
  /\ coreSummary' = TotalNow
  /\ legacyTree' =
       IF (TRUE)
       THEN TotalNow
       ELSE legacyTree
  /\ UNCHANGED <<phase1, phase2, visible1, slot1, pipeline, fenced1, rollup, gen, serverKnown, reported>>

PushSnapshot(g) ==
  /\ g \in {0, 1}
  /\ g <= gen
  /\ ((g = 1 /\ gen = 1 /\ phase1 = "active") \/ (g = 0 /\ appliedGen = 1))
  /\ IF Strict /\ g < appliedGen
     THEN (appliedGen' = appliedGen
           /\ viewActive1' = viewActive1
           /\ viewSynced1' = viewSynced1
           /\ lastPush' = "rejected")
     ELSE (appliedGen' = g
           /\ viewActive1' = (SnapshotPhase(g, "r1") = "active")
           /\ viewSynced1' = (SnapshotPhase(g, "r1") = phase1)
           /\ lastPush' = "applied")
  /\ clientRows' = RowsNow
  /\ coreSummary' = TotalNow
  /\ legacyTree' =
       IF (TRUE)
       THEN TotalFor(phase1, phase2, visible1, slot1, pipeline, rollup, serverKnown, gen)
       ELSE legacyTree
  /\ UNCHANGED <<phase1, phase2, visible1, slot1, pipeline, fenced1, rollup, gen, pendingReads, serverKnown, reported>>

ReadTimeout ==
  /\ pendingReads /= {}
  /\ pendingReads' = {}
  /\ lastPush' = "none"
  /\ clientRows' = RowsNow
  /\ coreSummary' = TotalNow
  /\ legacyTree' =
       IF (TRUE)
       THEN TotalNow
       ELSE legacyTree
  /\ UNCHANGED <<phase1, phase2, viewActive1, viewSynced1, visible1, slot1, pipeline, fenced1, rollup, gen, appliedGen, serverKnown, reported>>

(* ---------------------------------------------------------------------------
   Server lifecycle transitions (canonical projection changes)
   --------------------------------------------------------------------------- *)

HoldForBriefing ==
  /\ phase1 = "active"
  /\ phase1' = "briefingHeld"
  /\ viewSynced1' = FALSE
  /\ gen' = 1
  /\ lastPush' = "none"
  /\ clientRows' = RowsFor("briefingHeld", phase2, visible1, rollup)
  /\ coreSummary' = TotalFor("briefingHeld", phase2, visible1, slot1, pipeline, rollup, serverKnown, 1)
  /\ legacyTree' =
       IF (((appliedGen = 1 /\ pendingReads = {} /\ viewSynced1') \/ (coreSummary /= legacyTree)))
       THEN TotalFor("briefingHeld", phase2, visible1, slot1, pipeline, rollup, serverKnown, 1)
       ELSE legacyTree
  /\ UNCHANGED <<phase2, viewActive1, visible1, slot1, pipeline, fenced1, rollup, appliedGen, pendingReads, serverKnown, reported>>

SetCanWait(r) ==
  /\ r \in Reqs
  /\ PhaseOf(r) = "active"
  /\ ~(r = "r1" /\ rollup /= "none")
  /\ phase1' = IF r = "r1" THEN "canWait" ELSE phase1
  /\ phase2' = IF r = "r2" THEN "canWait" ELSE phase2
  /\ viewSynced1' = IF r = "r1" THEN FALSE ELSE viewSynced1
  /\ gen' = 1
  /\ lastPush' = "none"
  /\ clientRows' = RowsFor((IF r = "r1" THEN "canWait" ELSE phase1), (IF r = "r2" THEN "canWait" ELSE phase2), visible1, rollup)
  /\ coreSummary' = TotalFor((IF r = "r1" THEN "canWait" ELSE phase1), (IF r = "r2" THEN "canWait" ELSE phase2), visible1, slot1, pipeline, rollup, serverKnown, 1)
  /\ legacyTree' =
       IF (((appliedGen = 1 /\ pendingReads = {} /\ viewSynced1') \/ (coreSummary /= legacyTree)))
       THEN TotalFor((IF r = "r1" THEN "canWait" ELSE phase1), (IF r = "r2" THEN "canWait" ELSE phase2), visible1, slot1, pipeline, rollup, serverKnown, 1)
       ELSE legacyTree
  /\ UNCHANGED <<viewActive1, visible1, slot1, pipeline, fenced1, rollup, appliedGen, pendingReads, serverKnown, reported>>

Park ==
  /\ phase1 = "active"
  /\ ~(rollup /= "none")
  /\ phase1' = "parked"
  /\ viewSynced1' = FALSE
  /\ gen' = 1
  /\ lastPush' = "none"
  /\ clientRows' = RowsFor("parked", phase2, visible1, rollup)
  /\ coreSummary' = TotalFor("parked", phase2, visible1, slot1, pipeline, rollup, serverKnown, 1)
  /\ legacyTree' =
       IF (((appliedGen = 1 /\ pendingReads = {} /\ viewSynced1') \/ (coreSummary /= legacyTree)))
       THEN TotalFor("parked", phase2, visible1, slot1, pipeline, rollup, serverKnown, 1)
       ELSE legacyTree
  /\ UNCHANGED <<phase2, viewActive1, visible1, slot1, pipeline, fenced1, rollup, appliedGen, pendingReads, serverKnown, reported>>

SupervisedFailure ==
  /\ phase1 = "active"
  /\ ~(rollup /= "none")
  /\ phase1' = "supervisorHeld"
  /\ viewSynced1' = FALSE
  /\ gen' = 1
  /\ lastPush' = "none"
  /\ clientRows' = RowsFor("supervisorHeld", phase2, visible1, rollup)
  /\ coreSummary' = TotalFor("supervisorHeld", phase2, visible1, slot1, pipeline, rollup, serverKnown, 1)
  /\ legacyTree' =
       IF (((appliedGen = 1 /\ pendingReads = {} /\ viewSynced1') \/ (coreSummary /= legacyTree)))
       THEN TotalFor("supervisorHeld", phase2, visible1, slot1, pipeline, rollup, serverKnown, 1)
       ELSE legacyTree
  /\ UNCHANGED <<phase2, viewActive1, visible1, slot1, pipeline, fenced1, rollup, appliedGen, pendingReads, serverKnown, reported>>

(* ---------------------------------------------------------------------------
   Local owner and supervisor actions (optimistic canonical update + fence)
   --------------------------------------------------------------------------- *)

CardAnswer ==
  /\ phase1 = "active"
  /\ ~(rollup /= "none")
  /\ phase1' = "resolved"
  /\ viewActive1' = FALSE
  /\ viewSynced1' = TRUE
  /\ fenced1' = TRUE
  /\ gen' = 1
  /\ appliedGen' = 1
  /\ lastPush' = "none"
  /\ clientRows' = RowsFor("resolved", phase2, visible1, rollup)
  /\ coreSummary' = TotalFor("resolved", phase2, visible1, slot1, pipeline, rollup, serverKnown, 1)
  /\ legacyTree' =
       IF (((appliedGen' = gen' /\ pendingReads = {} /\ viewSynced1') \/ (coreSummary /= legacyTree)))
       THEN TotalFor("resolved", phase2, visible1, slot1, pipeline, rollup, serverKnown, 1)
       ELSE legacyTree
  /\ UNCHANGED <<phase2, visible1, slot1, pipeline, rollup, pendingReads, serverKnown, reported>>

Dismiss ==
  /\ phase1 = "active"
  /\ ~(rollup /= "none")
  /\ phase1' = "dismissed"
  /\ viewActive1' = FALSE
  /\ viewSynced1' = TRUE
  /\ fenced1' = TRUE
  /\ gen' = 1
  /\ appliedGen' = 1
  /\ lastPush' = "none"
  /\ clientRows' = RowsFor("dismissed", phase2, visible1, rollup)
  /\ coreSummary' = TotalFor("dismissed", phase2, visible1, slot1, pipeline, rollup, serverKnown, 1)
  /\ legacyTree' =
       IF (((appliedGen' = gen' /\ pendingReads = {} /\ viewSynced1') \/ (coreSummary /= legacyTree)))
       THEN TotalFor("dismissed", phase2, visible1, slot1, pipeline, rollup, serverKnown, 1)
       ELSE legacyTree
  /\ UNCHANGED <<phase2, visible1, slot1, pipeline, rollup, pendingReads, serverKnown, reported>>

Later ==
  /\ phase1 = "active"
  /\ ~(rollup /= "none")
  /\ phase1' = "deferred"
  /\ viewActive1' = FALSE
  /\ viewSynced1' = TRUE
  /\ fenced1' = TRUE
  /\ gen' = 1
  /\ appliedGen' = 1
  /\ lastPush' = "none"
  /\ clientRows' = RowsFor("deferred", phase2, visible1, rollup)
  /\ coreSummary' = TotalFor("deferred", phase2, visible1, slot1, pipeline, rollup, serverKnown, 1)
  /\ legacyTree' =
       IF (((appliedGen' = gen' /\ pendingReads = {} /\ viewSynced1') \/ (coreSummary /= legacyTree)))
       THEN TotalFor("deferred", phase2, visible1, slot1, pipeline, rollup, serverKnown, 1)
       ELSE legacyTree
  /\ UNCHANGED <<phase2, visible1, slot1, pipeline, rollup, pendingReads, serverKnown, reported>>

SupervisorHandoff ==
  /\ phase1 = "active"
  /\ ~(rollup /= "none")
  /\ phase1' = "supervisorHeld"
  /\ viewActive1' = FALSE
  /\ viewSynced1' = TRUE
  /\ fenced1' = TRUE
  /\ gen' = 1
  /\ appliedGen' = 1
  /\ lastPush' = "none"
  /\ clientRows' = RowsFor("supervisorHeld", phase2, visible1, rollup)
  /\ coreSummary' = TotalFor("supervisorHeld", phase2, visible1, slot1, pipeline, rollup, serverKnown, 1)
  /\ legacyTree' =
       IF (((appliedGen' = gen' /\ pendingReads = {} /\ viewSynced1') \/ (coreSummary /= legacyTree)))
       THEN TotalFor("supervisorHeld", phase2, visible1, slot1, pipeline, rollup, serverKnown, 1)
       ELSE legacyTree
  /\ UNCHANGED <<phase2, visible1, slot1, pipeline, rollup, pendingReads, serverKnown, reported>>

Supersede ==
  /\ phase1 \in {"active", "parked"}
  /\ ~(rollup /= "none")
  /\ phase1' = "superseded"
  /\ viewActive1' = FALSE
  /\ viewSynced1' = TRUE
  /\ fenced1' = TRUE
  /\ gen' = 1
  /\ appliedGen' = 1
  /\ lastPush' = "none"
  /\ clientRows' = RowsFor("superseded", phase2, visible1, rollup)
  /\ coreSummary' = TotalFor("superseded", phase2, visible1, slot1, pipeline, rollup, serverKnown, 1)
  /\ legacyTree' =
       IF (((appliedGen' = gen' /\ pendingReads = {} /\ viewSynced1') \/ (coreSummary /= legacyTree)))
       THEN TotalFor("superseded", phase2, visible1, slot1, pipeline, rollup, serverKnown, 1)
       ELSE legacyTree
  /\ UNCHANGED <<phase2, visible1, slot1, pipeline, rollup, pendingReads, serverKnown, reported>>

Escalate ==
  /\ phase1 \in {"parked", "supervisorHeld"}
  /\ rollup /= "parentParked"
  /\ phase1' = "active"
  /\ viewActive1' = TRUE
  /\ viewSynced1' = TRUE
  /\ fenced1' = FALSE
  /\ gen' = 1
  /\ appliedGen' = 1
  /\ lastPush' = "none"
  /\ clientRows' = RowsFor("active", phase2, visible1, rollup)
  /\ coreSummary' = TotalFor("active", phase2, visible1, slot1, pipeline, rollup, serverKnown, 1)
  /\ legacyTree' =
       IF (((appliedGen' = gen' /\ pendingReads = {} /\ viewSynced1') \/ (coreSummary /= legacyTree)))
       THEN TotalFor("active", phase2, visible1, slot1, pipeline, rollup, serverKnown, 1)
       ELSE legacyTree
  /\ UNCHANGED <<phase2, visible1, slot1, pipeline, rollup, pendingReads, serverKnown, reported>>

BriefingRelease ==
  /\ phase1 = "briefingHeld"
  /\ phase1' = "active"
  /\ viewActive1' = TRUE
  /\ viewSynced1' = TRUE
  /\ fenced1' = FALSE
  /\ gen' = 1
  /\ appliedGen' = 1
  /\ lastPush' = "none"
  /\ clientRows' = RowsFor("active", phase2, visible1, rollup)
  /\ coreSummary' = TotalFor("active", phase2, visible1, slot1, pipeline, rollup, serverKnown, 1)
  /\ legacyTree' =
       IF (((appliedGen' = gen' /\ pendingReads = {} /\ viewSynced1') \/ (coreSummary /= legacyTree)))
       THEN TotalFor("active", phase2, visible1, slot1, pipeline, rollup, serverKnown, 1)
       ELSE legacyTree
  /\ UNCHANGED <<phase2, visible1, slot1, pipeline, rollup, pendingReads, serverKnown, reported>>

(* ---------------------------------------------------------------------------
   Parent-child rollup and cardless pipeline transitions
   --------------------------------------------------------------------------- *)

AttachChild ==
  /\ rollup = "none"
  /\ phase1 = "active" /\ phase2 = "active"
  /\ ~pipeline
  /\ rollup' = "parentWaiting"
  /\ gen' = 1
  /\ lastPush' = "none"
  /\ clientRows' = RowsFor(phase1, phase2, visible1, "parentWaiting")
  /\ coreSummary' = TotalFor(phase1, phase2, visible1, slot1, pipeline, "parentWaiting", serverKnown, 1)
  /\ legacyTree' =
       IF (((appliedGen = 1 /\ pendingReads = {} /\ viewSynced1) \/ (coreSummary /= legacyTree)))
       THEN TotalFor(phase1, phase2, visible1, slot1, pipeline, "parentWaiting", serverKnown, 1)
       ELSE legacyTree
  /\ UNCHANGED <<phase1, phase2, viewActive1, viewSynced1, visible1, slot1, pipeline, fenced1, appliedGen, pendingReads, serverKnown, reported>>

ParkParent ==
  /\ rollup = "parentWaiting"
  /\ rollup' = "parentParked"
  /\ phase1' = "parked"
  /\ viewActive1' = FALSE
  /\ viewSynced1' = TRUE
  /\ gen' = 1
  /\ appliedGen' = 1
  /\ lastPush' = "none"
  /\ clientRows' = RowsFor("parked", phase2, visible1, "parentParked")
  /\ coreSummary' = TotalFor("parked", phase2, visible1, slot1, pipeline, "parentParked", serverKnown, 1)
  /\ legacyTree' =
       IF (((appliedGen' = gen' /\ pendingReads = {} /\ viewSynced1') \/ (coreSummary /= legacyTree)))
       THEN TotalFor("parked", phase2, visible1, slot1, pipeline, "parentParked", serverKnown, 1)
       ELSE legacyTree
  /\ UNCHANGED <<phase2, visible1, slot1, pipeline, fenced1, pendingReads, serverKnown, reported>>

EscalateParent ==
  /\ rollup = "parentParked"
  /\ rollup' = "parentWaiting"
  /\ phase1' = "active"
  /\ viewActive1' = TRUE
  /\ viewSynced1' = TRUE
  /\ fenced1' = FALSE
  /\ gen' = 1
  /\ appliedGen' = 1
  /\ lastPush' = "none"
  /\ clientRows' = RowsFor("active", phase2, visible1, "parentWaiting")
  /\ coreSummary' = TotalFor("active", phase2, visible1, slot1, pipeline, "parentWaiting", serverKnown, 1)
  /\ legacyTree' =
       IF (((appliedGen' = gen' /\ pendingReads = {} /\ viewSynced1') \/ (coreSummary /= legacyTree)))
       THEN TotalFor("active", phase2, visible1, slot1, pipeline, "parentWaiting", serverKnown, 1)
       ELSE legacyTree
  /\ UNCHANGED <<phase2, visible1, slot1, pipeline, pendingReads, serverKnown, reported>>

DetachChild ==
  /\ rollup /= "none"
  /\ rollup' = "none"
  /\ gen' = 1
  /\ lastPush' = "none"
  /\ clientRows' = RowsFor(phase1, phase2, visible1, "none")
  /\ coreSummary' = TotalFor(phase1, phase2, visible1, slot1, pipeline, "none", serverKnown, 1)
  /\ legacyTree' =
       IF (((appliedGen = 1 /\ pendingReads = {} /\ viewSynced1) \/ (coreSummary /= legacyTree)))
       THEN TotalFor(phase1, phase2, visible1, slot1, pipeline, "none", serverKnown, 1)
       ELSE legacyTree
  /\ UNCHANGED <<phase1, phase2, viewActive1, viewSynced1, visible1, slot1, pipeline, fenced1, appliedGen, pendingReads, serverKnown, reported>>

SetPipeline ==
  /\ rollup = "none"
  /\ phase1 = "active"
  /\ ~pipeline
  /\ pipeline' = TRUE
  /\ gen' = 1
  /\ lastPush' = "none"
  /\ clientRows' = RowsNow
  /\ coreSummary' = TotalFor(phase1, phase2, visible1, slot1, TRUE, rollup, serverKnown, 1)
  /\ legacyTree' =
       IF (TRUE)
       THEN TotalFor(phase1, phase2, visible1, slot1, TRUE, rollup, serverKnown, 1)
       ELSE legacyTree
  /\ UNCHANGED <<phase1, phase2, viewActive1, viewSynced1, visible1, slot1, fenced1, rollup, appliedGen, pendingReads, serverKnown, reported>>

PipelineOwnsDock ==
  /\ pipeline
  /\ slot1 /= "dock"
  /\ slot1' = "dock"
  /\ gen' = 1
  /\ lastPush' = "none"
  /\ clientRows' = RowsNow
  /\ coreSummary' = TotalFor(phase1, phase2, visible1, "dock", pipeline, rollup, serverKnown, 1)
  /\ legacyTree' =
       IF (TRUE)
       THEN TotalFor(phase1, phase2, visible1, "dock", pipeline, rollup, serverKnown, 1)
       ELSE legacyTree
  /\ UNCHANGED <<phase1, phase2, viewActive1, viewSynced1, visible1, pipeline, fenced1, rollup, appliedGen, pendingReads, serverKnown, reported>>

ClearPipeline ==
  /\ pipeline
  /\ pipeline' = FALSE
  /\ slot1' = "mainTray"
  /\ gen' = 1
  /\ lastPush' = "none"
  /\ clientRows' = RowsNow
  /\ coreSummary' = TotalFor(phase1, phase2, visible1, "mainTray", FALSE, rollup, serverKnown, 1)
  /\ legacyTree' =
       IF (TRUE)
       THEN TotalFor(phase1, phase2, visible1, "mainTray", FALSE, rollup, serverKnown, 1)
       ELSE legacyTree
  /\ UNCHANGED <<phase1, phase2, viewActive1, viewSynced1, visible1, fenced1, rollup, appliedGen, pendingReads, serverKnown, reported>>

(* ---------------------------------------------------------------------------
   Visibility, slot, count-availability and projection reconciliation
   --------------------------------------------------------------------------- *)

SetMainSlot(s) ==
  /\ s \in MainSurfaces
  /\ ~pipeline
  /\ slot1' = s
  /\ gen' = 1
  /\ clientRows' = RowsNow
  /\ coreSummary' = TotalFor(phase1, phase2, visible1, s, pipeline, rollup, serverKnown, 1)
  /\ legacyTree' =
       IF (TRUE)
       THEN TotalFor(phase1, phase2, visible1, s, pipeline, rollup, serverKnown, 1)
       ELSE legacyTree
  /\ UNCHANGED <<phase1, phase2, viewActive1, viewSynced1, visible1, pipeline, fenced1, rollup, appliedGen, pendingReads, serverKnown, reported, lastPush>>

SetVisibility(v) ==
  /\ v \in Visibilities
  /\ visible1' = v
  /\ gen' = 1
  /\ clientRows' = RowsFor(phase1, phase2, v, rollup)
  /\ coreSummary' = TotalFor(phase1, phase2, v, slot1, pipeline, rollup, serverKnown, 1)
  /\ legacyTree' =
       IF (TRUE)
       THEN TotalFor(phase1, phase2, v, slot1, pipeline, rollup, serverKnown, 1)
       ELSE legacyTree
  /\ UNCHANGED <<phase1, phase2, viewActive1, viewSynced1, slot1, pipeline, fenced1, rollup, appliedGen, pendingReads, serverKnown, reported, lastPush>>

ServerCountUnknown ==
  /\ serverKnown
  /\ serverKnown' = FALSE
  /\ reported' = "unknown"
  /\ gen' = 1
  /\ lastPush' = "none"
  /\ clientRows' = RowsNow
  /\ coreSummary' = TotalFor(phase1, phase2, visible1, slot1, pipeline, rollup, FALSE, 1)
  /\ legacyTree' =
       IF (TRUE)
       THEN TotalFor(phase1, phase2, visible1, slot1, pipeline, rollup, FALSE, 1)
       ELSE legacyTree
  /\ UNCHANGED <<phase1, phase2, viewActive1, viewSynced1, visible1, slot1, pipeline, fenced1, rollup, appliedGen, pendingReads>>

ServerCountKnown ==
  /\ ~serverKnown
  /\ serverKnown' = TRUE
  /\ reported' = "counted"
  /\ gen' = 1
  /\ lastPush' = "none"
  /\ clientRows' = RowsNow
  /\ coreSummary' = TotalFor(phase1, phase2, visible1, slot1, pipeline, rollup, TRUE, 1)
  /\ legacyTree' =
       IF (TRUE)
       THEN TotalFor(phase1, phase2, visible1, slot1, pipeline, rollup, TRUE, 1)
       ELSE legacyTree
  /\ UNCHANGED <<phase1, phase2, viewActive1, viewSynced1, visible1, slot1, pipeline, fenced1, rollup, appliedGen, pendingReads>>

ReconcileProjections ==
  /\ phase1 = "dismissed" /\ phase2 = "active"
  /\ clientRows' = RowsNow
  /\ coreSummary' = TotalNow
  /\ legacyTree' = TotalNow
  /\ lastPush' = "none"
  /\ UNCHANGED <<phase1, phase2, viewActive1, viewSynced1, visible1, slot1, pipeline,
                 fenced1, rollup, gen, appliedGen, pendingReads, serverKnown,
                 reported>>

NormalNext ==
  \/ StartRead
  \/ (\E g \in {0, 1} : ApplySnapshot(g))
  \/ (\E g \in {0, 1} : PushSnapshot(g))
  \/ HoldForBriefing
  \/ (\E r \in Reqs : SetCanWait(r))
  \/ Park
  \/ SupervisedFailure
  \/ CardAnswer
  \/ Dismiss
  \/ Later
  \/ SupervisorHandoff
  \/ Supersede
  \/ Escalate
  \/ BriefingRelease
  \/ AttachChild
  \/ ParkParent
  \/ EscalateParent
  \/ DetachChild
  \/ SetPipeline
  \/ PipelineOwnsDock
  \/ ClearPipeline
  \/ (\E s \in MainSurfaces : SetMainSlot(s))
  \/ (\E v \in Visibilities : SetVisibility(v))
  \/ ServerCountUnknown
  \/ ServerCountKnown
  \/ ReconcileProjections

FaultNext ==
  \/ ReadTimeout

Next == NormalNext \/ FaultNext

Spec == Init /\ [][Next]_vars

(* ---------------------------------------------------------------------------
   U8 safety invariants
   --------------------------------------------------------------------------- *)

TypeOK ==
  /\ gen \in 0..1
  /\ appliedGen \in 0..1
  /\ pendingReads \subseteq {0, 1}
  /\ serverKnown \in BOOLEAN
  /\ reported \in ReportedStates
  /\ clientRows \in 0..3
  /\ coreSummary \in 0..3
  /\ legacyTree \in 0..3
  /\ lastPush \in PushStates
  /\ rollup \in {"none", "parentWaiting", "parentParked"}
  /\ phase1 \in Phases
  /\ phase2 \in Phases2
  /\ viewActive1 \in BOOLEAN /\ viewSynced1 \in BOOLEAN
  /\ visible1 \in Visibilities
  /\ slot1 \in Slots
  /\ pipeline \in BOOLEAN
  /\ fenced1 \in BOOLEAN
  /\ (slot1 = "dock" => pipeline)
  /\ (rollup /= "none" => ~pipeline)

NoDoubleCount ==
  \A r \in Reqs :
    \A scope \in Owners :
      SumScope(r, scope) <= 1

ConservationAtConvergence ==
  Converged =>
    \A r \in Reqs :
      CountableActive(r) => \E s \in Surfaces : Count(r, s) = 1

SuppressedZero ==
  \A r \in Reqs :
    (PhaseOf(r) \in SuppressedPhases) => SumAll(r) = 0

ParentChildOnce ==
  /\ (rollup = "parentWaiting" =>
        (SumAll("r2") = 0 /\ SumScope("r1", OwnerOf("r1")) <= 1))
  /\ (rollup = "parentParked" =>
        (phase1 = "parked" /\ SumAll("r1") = 0 /\ SumAll("r2") <= 1))
  /\ (rollup /= "none" =>
        (SumScope("r1", OwnerOf("r1")) + SumScope("r2", OwnerOf("r2")) <= 1))

PipelineOnce ==
  /\ \A r \in Reqs :
       (Count(r, "dock") = 1 =>
          \A s \in Surfaces \ {"dock"} : Count(r, s) = 0)
  /\ \A r \in Reqs :
       (PipelineOf(r) /\ CountableActive(r) /\ VisibleOf(r) \in {"visible", "folded"} /\ Converged =>
          IF SlotOf(r) = "dock"
          THEN Count(r, "dock") = 1
          ELSE (Count(r, "dock") = 0 /\ Count(r, SlotOf(r)) = 1))

ScopeDisjoint ==
  \A r \in Reqs :
    \A s \in Surfaces :
      (s /= "dock" /\ SurfaceScope(s) /= OwnerOf(r)) => Count(r, s) = 0

NoStaleResurrection ==
  fenced1 => ~viewActive1

VisibilityPolicy ==
  /\ ((phase1 = "active" /\ ~CarriedChild("r1") /\ visible1 = "muted") =>
        (Listed("r1") /\ ListedNotCounted("r1") /\ SumAll("r1") = 0))
  /\ ((phase1 = "active" /\ ~CarriedChild("r1") /\ visible1 = "archived") =>
        (~Listed("r1") /\ ~ListedNotCounted("r1") /\ SumAll("r1") = 0))
  /\ ((phase1 = "active" /\ ~CarriedChild("r1") /\ visible1 = "overflow") =>
        (~Listed("r1") /\ ~ListedNotCounted("r1") /\ HeaderCount("r1") = 0))
  /\ ((phase1 = "active" /\ ~CarriedChild("r1") /\ visible1 \in {"visible", "folded"}) =>
        (Listed("r1") /\ ~ListedNotCounted("r1")))

UnknownNotZero ==
  (~serverKnown) => (reported = "unknown")

SingleSource ==
  /\ clientRows <= 2
  /\ (Converged => (coreSummary = legacyTree))

AllSafe ==
  /\ TypeOK
  /\ NoDoubleCount
  /\ ConservationAtConvergence
  /\ SuppressedZero
  /\ ParentChildOnce
  /\ PipelineOnce
  /\ ScopeDisjoint
  /\ NoStaleResurrection
  /\ VisibilityPolicy
  /\ UnknownNotZero
  /\ SingleSource

(* ---------------------------------------------------------------------------
   Reachability probes (negations so TLC's counterexample is the witness)
   --------------------------------------------------------------------------- *)

ProbeSupervisedFailedStart ==
  ~(phase1 = "supervisorHeld" /\ fenced1 = FALSE /\ gen = 1)

ProbeUnsupervisedFailedStartCounted ==
  ~(phase1 = "active" /\ phase2 = "canWait" /\ gen = 1 /\ serverKnown = TRUE)

ProbeSupersededFenced ==
  ~(phase1 = "superseded" /\ fenced1 = TRUE /\ viewActive1 = FALSE /\ gen = 1)

ProbeCardlessPipelineOwnerAction ==
  ~(pipeline = TRUE /\ slot1 = "mainTray" /\ gen = 1)

ProbePipelineDockOwnsSlot ==
  ~(pipeline = TRUE /\ slot1 = "dock" /\ gen = 1)

ProbeParentParkedChildAction ==
  ~(rollup = "parentParked" /\ phase1 = "parked" /\ phase2 = "active" /\ gen = 1)

ProbeBriefingHeldSuppressed ==
  ~(phase1 = "briefingHeld" /\ gen = 1)

ProbeCanWaitSuppressed ==
  ~(phase1 = "canWait" /\ gen = 1)

ProbeDismissedSuppressed ==
  ~(phase1 = "dismissed" /\ fenced1 = TRUE /\ viewActive1 = FALSE /\ gen = 1)

ProbeLaterDeferred ==
  ~(phase1 = "deferred" /\ fenced1 = TRUE /\ viewActive1 = FALSE /\ gen = 1)

ProbeStaleSnapshotFenced ==
  ~(appliedGen = 1 /\ gen = 1 /\ pendingReads = {0} /\ phase1 = "dismissed")

ProbeOverflowVisibility ==
  ~(visible1 = "overflow" /\ gen = 1)

ProbeMutedListedNotCounted ==
  ~(visible1 = "muted" /\ gen = 1)

ProbeArchivedSuppressed ==
  ~(visible1 = "archived" /\ gen = 1)

ProbeQuietSupervisorHandoff ==
  ~(phase1 = "supervisorHeld" /\ fenced1 = TRUE /\ viewActive1 = FALSE /\ appliedGen = 1)

ProbeUnknownCountReported ==
  ~(serverKnown = FALSE /\ gen = 1 /\ reported = "unknown")

ProbeConvergedAfterSnapshot ==
  ~(phase1 = "briefingHeld" /\ gen = 1 /\ appliedGen = 1 /\ pendingReads = {}
    /\ viewSynced1 = TRUE /\ serverKnown = TRUE /\ lastPush = "none")

ProbePushSnapshotConverged ==
  ~(phase1 = "active" /\ visible1 = "folded" /\ gen = 1 /\ appliedGen = 1
    /\ pendingReads = {} /\ viewSynced1 = TRUE /\ lastPush = "applied")

ProbeStalePushFenced ==
  ~(phase1 = "dismissed" /\ viewActive1 = FALSE /\ fenced1 = TRUE /\ gen = 1
    /\ appliedGen = 1 /\ pendingReads = {} /\ lastPush = "rejected")

ProbeSingleSourceReconciled ==
  ~(phase1 = "active" /\ phase2 = "canWait" /\ gen = 1 /\ appliedGen = 1
    /\ pendingReads = {} /\ viewSynced1 = TRUE /\ coreSummary = 1 /\ legacyTree = 1
    /\ clientRows = 1 /\ lastPush = "applied")

ProbeProjectionDriftObserved ==
  ~(coreSummary /= legacyTree)

====
