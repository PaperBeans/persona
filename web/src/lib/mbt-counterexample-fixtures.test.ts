import { readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import {
  deserializeCounterexample,
  isOneMinimalCounterexample,
  minimizeCounterexample,
  runMbt,
  runSequence,
  serializeCounterexample,
  type MbtCounterexample,
  type MbtModel,
} from "../test/mbt-engine";

const FIXTURE_DIR = fileURLToPath(new URL("../../../spec/fixtures/counterexamples/", import.meta.url));

interface PreviewRow {
  requested: string;
  effective: string;
  source: string;
  reason: string;
  unverified_cause?: string;
  owner_confirmable?: boolean;
  revision: string;
  allowed_modes: string[];
  machine: string;
  workspace: string;
  launcher: string;
  host: string;
  agent: string;
}

type PlanPermissionStep =
  | { kind: "preview"; rows: PreviewRow[]; ready_count: number; blocked_count: number }
  | { kind: "confirm"; index: number }
  | { kind: "server_refresh"; rows: PreviewRow[]; ready_count: number; blocked_count: number }
  | { kind: "start" };

type PlanPermissionFixture = MbtCounterexample<PlanPermissionStep>;

interface MutationState {
  displayed: PreviewRow[] | null;
  fresh: PreviewRow[] | null;
  confirmed: number[];
}

interface MutationObserved {
  kind: PlanPermissionStep["kind"];
  outcome: "ok" | "violation";
}

function rowDiffers(a: PreviewRow, b: PreviewRow): boolean {
  return (
    a.revision !== b.revision ||
    a.workspace !== b.workspace ||
    a.machine !== b.machine ||
    a.launcher !== b.launcher ||
    a.agent !== b.agent ||
    a.host !== b.host ||
    a.requested !== b.requested ||
    a.reason !== b.reason ||
    Boolean(a.owner_confirmable) !== Boolean(b.owner_confirmable)
  );
}

// Deliberately buggy mutation: the model trusts a confirmation recorded on the displayed preview and applies it to
// the server's fresh preview even after the preview changed. The shared MBT engine must find and shrink this failure;
// the committed fixture records the resulting 1-minimal trace.
function buggyPlanPermissionModel(fixture: PlanPermissionFixture): MbtModel<MutationState, PlanPermissionStep, MutationObserved> {
  const preview = fixture.minimized_steps.find((step) => step.kind === "preview")!;
  const confirm = fixture.minimized_steps.find((step) => step.kind === "confirm")!;
  const refresh = fixture.minimized_steps.find((step) => step.kind === "server_refresh")!;
  const start = fixture.minimized_steps.find((step) => step.kind === "start")!;
  return {
    name: `u1-${fixture.fixture_id}`,
    initial: () => ({ displayed: null, fresh: null, confirmed: [] }),
    actions: (state) => {
      const options: PlanPermissionStep[] = [preview, confirm, start];
      if (state.confirmed.length > 0) options.push(refresh);
      return options;
    },
    step: (state, action) => {
      switch (action.kind) {
        case "preview":
          return {
            state: { displayed: action.rows, fresh: action.rows, confirmed: [] },
            observed: { kind: action.kind, outcome: "ok" },
          };
        case "confirm": {
          const row = state.displayed?.[action.index];
          const confirmed =
            row && row.reason === "unverified" && row.owner_confirmable === true
              ? [...new Set([...state.confirmed, action.index])]
              : state.confirmed;
          return { state: { ...state, confirmed }, observed: { kind: action.kind, outcome: "ok" } };
        }
        case "server_refresh":
          return { state: { ...state, fresh: action.rows }, observed: { kind: action.kind, outcome: "ok" } };
        case "start": {
          const applied =
            state.displayed && state.fresh
              ? state.confirmed.some((index) => {
                  const before = state.displayed![index];
                  const after = state.fresh![index];
                  return Boolean(before && after && rowDiffers(before, after));
                })
              : false;
          return { state, observed: { kind: action.kind, outcome: applied ? "violation" : "ok" } };
        }
      }
    },
    reference: (_state, action) => ({ kind: action.kind, outcome: "ok" }),
    invariants: ({ observed, expected }) =>
      observed.outcome === expected?.outcome
        ? []
        : [`stale confirmation applied to a changed fresh preview at ${observed.kind}`],
  };
}

function loadFixtures(): { file: string; fixture: PlanPermissionFixture }[] {
  return readdirSync(FIXTURE_DIR)
    .filter((name) => name.endsWith(".json"))
    .sort()
    .map((file) => ({
      file,
      fixture: deserializeCounterexample<PlanPermissionStep>(readFileSync(`${FIXTURE_DIR}${file}`, "utf8")),
    }));
}

const fixtures = loadFixtures();

describe("spec/fixtures/counterexamples provenance", () => {
  it("contains the plan-permissions fixtures", () => {
    expect(fixtures.length).toBeGreaterThanOrEqual(2);
    expect(fixtures.every(({ fixture }) => fixture.domain === "plan-permissions" && fixture.invariant === "U1")).toBe(true);
  });

  for (const { file, fixture } of fixtures) {
    it(`${file}: regenerates and shrinks to the committed 1-minimal steps from its seed`, () => {
      expect(fixture.schema_version).toBe(1);
      expect(fixture.expected.outcome).toBe("refused");
      expect(fixture.expected.mutation).toBe("retain_confirmation_across_refresh");
      expect(fixture.original_length).toBeGreaterThan(fixture.minimized_steps.length);

      const model = buggyPlanPermissionModel(fixture);
      const first = runMbt(model, fixture.seed, { steps: fixture.original_length });
      const second = runMbt(model, fixture.seed, { steps: fixture.original_length });
      expect(first.ok).toBe(false);
      expect(second.ok).toBe(false);
      expect(first.steps.map((step) => step.action)).toEqual(second.steps.map((step) => step.action));
      expect(first.steps.length).toBe(fixture.original_length);
      expect(first.violation?.message).toContain("stale confirmation applied");

      const shrunk = minimizeCounterexample(
        model,
        first.steps.map((step) => step.action),
      );
      expect(shrunk.minimized).toEqual(fixture.minimized_steps);
      expect(isOneMinimalCounterexample(model, fixture.minimized_steps)).toBe(true);
      for (let i = 0; i < fixture.minimized_steps.length; i++) {
        const withoutOne = [...fixture.minimized_steps.slice(0, i), ...fixture.minimized_steps.slice(i + 1)];
        expect(runSequence(model, withoutOne).ok).toBe(true);
      }
    });

    it(`${file}: round-trips through the deterministic serializer`, () => {
      const serialized = serializeCounterexample(fixture);
      expect(deserializeCounterexample<PlanPermissionStep>(serialized)).toEqual(fixture);
      expect(serializeCounterexample(deserializeCounterexample<PlanPermissionStep>(serialized))).toBe(serialized);
    });
  }
});
