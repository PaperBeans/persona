// Anti-vacuity self-checks for helpers/layout-focus-invariants.ts. Each synthetic negative DOM must be rejected by the
// declarative geometry/focus helpers; each positive DOM passes. These run in a real Chromium layout, so they prove the
// helper detects overflow, clip ancestry, sibling overlap, unreachable Tab targets, focus escaping a dialog, focus behind
// an inert/aria-hidden layer and focus not restored after Escape.
import { expect, test } from "@playwright/test";
import {
  collectGeometryViolations,
  expectActiveFocusValid,
  expectEscapeRestoresFocus,
  expectFocusContained,
  expectFocusStepsValid,
  expectLayoutInvariants,
  expectFocusSnapshotValid,
  expectTabReaches,
  focusSnapshotFailures,
  walkTabFocus,
} from "./helpers/layout-focus-invariants";

test.use({ viewport: { width: 800, height: 600 } });

async function rejection(run: () => Promise<unknown>): Promise<string> {
  try {
    await run();
  } catch (error) {
    return error instanceof Error ? error.message : String(error);
  }
  throw new Error("expected the invariant helper to reject the synthetic negative DOM");
}

const BUTTONS = "<style>button{display:inline-block;width:90px;height:32px;padding:0;border:0}</style>";

test("geometry helper accepts a clean layout and rejects overflow, overlap, clipping and bad hit targets", async ({ page }) => {
  // Positive control: two non-overlapping, in-viewport, bounded buttons inside one declared scope.
  await page.setContent(`${BUTTONS}<div id="scope" style="position:relative;width:320px;height:120px">
    <button id="a" style="position:absolute;left:8px;top:8px">A</button>
    <button id="b" style="position:absolute;left:120px;top:8px">B</button>
  </div>`);
  const clean = await expectLayoutInvariants(page, {
    root: "#scope",
    controls: "button",
    overlapContainers: ["#scope"],
    minControls: 2,
    minOverlapPairs: 1,
  });
  expect(clean.violations).toEqual([]);
  expect(clean.checkedControls).toBe(2);

  // Document horizontal overflow.
  await page.setContent(`${BUTTONS}<div style="width:2000px;height:8px"></div><button id="ok">OK</button>`);
  let report = await collectGeometryViolations(page, { controls: "button" });
  expect(report.violations.map((v) => v.kind)).toContain("overflow");
  expect(await rejection(() => expectLayoutInvariants(page, { controls: "button" }))).toContain("overflow");

  // Container horizontal overflow.
  await page.setContent(`${BUTTONS}<div id="clip" style="width:80px;height:40px;overflow:visible"><div style="width:240px;height:20px"></div></div><button id="ok">OK</button>`);
  report = await collectGeometryViolations(page, { controls: "button", overflowContainers: ["#clip"] });
  expect(report.violations.map((v) => v.kind)).toContain("overflow");
  expect(report.violations.some((v) => v.detail.includes("#clip"))).toBe(true);

  // Overlapping sibling interactive controls.
  await page.setContent(`${BUTTONS}<div id="scope" style="position:relative;width:320px;height:120px">
    <button id="a" style="position:absolute;left:8px;top:8px;width:120px">A</button>
    <button id="b" style="position:absolute;left:80px;top:8px;width:120px">B</button>
  </div>`);
  report = await collectGeometryViolations(page, { controls: "button", overlapContainers: ["#scope"] });
  expect(report.violations.map((v) => v.kind)).toContain("overlap");
  expect(report.violations.some((v) => v.detail.includes("overlap 48x32"))).toBe(true);
  expect(await rejection(() => expectLayoutInvariants(page, { root: "#scope", controls: "button", overlapContainers: ["#scope"] }))).toContain("overlap");

  // A control clipped by an overflow-hidden ancestor.
  await page.setContent(`${BUTTONS}<div style="width:100px;height:50px;overflow:hidden">
    <button id="clipped" style="display:block;width:220px">Wide action</button>
  </div>`);
  report = await collectGeometryViolations(page, { controls: "button" });
  expect(report.violations.map((v) => v.kind)).toContain("clipped");
  expect(report.violations.some((v) => v.kind === "clipped" && v.detail.includes("clipped (right"))).toBe(true);

  // A hidden clipping ancestor inside a scrollable ancestor is still a defect: scrolling the outer container
  // cannot reach content clipped by a nested overflow:hidden box.
  await page.setContent(`${BUTTONS}<div id="scroller" style="width:300px;height:120px;overflow-x:auto;overflow-y:hidden">
    <div id="inner" style="width:100px;height:50px;overflow:hidden">
      <button id="nested-wide" style="display:block;width:220px">Nested wide</button>
    </div>
  </div><button id="ok">OK</button>`);
  report = await collectGeometryViolations(page, { controls: "button", overflowContainers: ["#scroller"] });
  expect(report.violations.some((v) => v.kind === "clipped" && v.detail.includes("right") && v.detail.includes("#inner"))).toBe(true);
  const nestedClipError = await rejection(() => expectLayoutInvariants(page, { controls: "button", overflowContainers: ["#scroller"] }));
  expect(nestedClipError).toContain("#inner");

  // A control clipped only by its own scrollable ancestor remains reachable by scrolling that axis.
  await page.setContent(`${BUTTONS}<div id="scroll-only" style="width:100px;height:50px;overflow-x:auto;overflow-y:hidden">
    <button id="scroll-wide" style="display:block;width:220px">Scrollable wide</button>
  </div>`);
  report = await collectGeometryViolations(page, { controls: "button", overflowContainers: ["#scroll-only"] });
  expect(report.violations.filter((v) => v.kind === "clipped")).toEqual([]);

  // An outer hidden window around an inner scrollport does not clip scrolling content (the list inside a modal).
  await page.setContent(`${BUTTONS}<div id="window" style="width:160px;height:56px;overflow:hidden">
    <div id="list" style="width:100%;height:56px;overflow-y:auto">
      <button style="display:block;width:140px">Row 1</button><button style="display:block;width:140px">Row 2</button>
      <button style="display:block;width:140px">Row 3</button><button style="display:block;width:140px">Row 4</button>
    </div>
  </div>`);
  report = await collectGeometryViolations(page, { controls: "button", overflowContainers: ["#window"] });
  expect(report.violations.filter((v) => v.kind === "clipped")).toEqual([]);

  // Zero-size, below-minimum and unbounded hit targets.
  await page.setContent(`${BUTTONS}<button id="zero" style="display:block;width:0;height:0">Zero</button>`);
  report = await collectGeometryViolations(page, { controls: "button" });
  expect(report.violations.map((v) => v.kind)).toContain("zero-hit-target");

  await page.setContent(`${BUTTONS}<button id="tiny" style="display:block;width:10px;height:10px">Tiny</button>`);
  const defaultThreshold = await collectGeometryViolations(page, { controls: "button" });
  expect(defaultThreshold.violations).toEqual([]);
  report = await collectGeometryViolations(page, { controls: "button", minHitWidth: 24, minHitHeight: 24 });
  const belowMinimum = report.violations.find((v) => v.kind === "zero-hit-target" && v.detail.includes("below minimum 24x24"));
  expect(belowMinimum).toBeTruthy();
  expect(belowMinimum?.detail).toContain("10x10");
  const belowMinimumError = await rejection(() => expectLayoutInvariants(page, { controls: "button", minHitWidth: 24, minHitHeight: 24 }));
  expect(belowMinimumError).toContain("below minimum 24x24");

  await page.setContent(`${BUTTONS}<button id="huge" style="display:block;width:2000px">Huge</button>`);
  report = await collectGeometryViolations(page, { controls: "button" });
  expect(report.violations.map((v) => v.kind)).toContain("unbounded-hit-target");
  expect(await rejection(() => expectLayoutInvariants(page, { controls: "button" }))).toContain("unbounded-hit-target");

  // Missing selectors fail closed instead of silently passing.
  await page.setContent(`${BUTTONS}<button id="ok">OK</button>`);
  report = await collectGeometryViolations(page, { controls: "button", overflowContainers: ["#absent"], overlapContainers: ["#missing"] });
  expect(report.violations.filter((v) => v.kind === "missing-selector")).toHaveLength(2);

  // A declared selector whose matches are all hidden must report a violation instead of relying on documentElement.
  await page.setContent(`${BUTTONS}<div id="hidden-clip" hidden style="width:80px;height:40px"><div style="width:240px;height:20px"></div></div>
    <div id="hidden-overlap" hidden><button id="hidden-a">A</button><button id="hidden-b">B</button></div>
    <button id="ok">OK</button>`);
  report = await collectGeometryViolations(page, { controls: "button", overflowContainers: ["#hidden-clip"], overlapContainers: ["#hidden-overlap"] });
  expect(report.violations.filter((v) => v.kind === "hidden-selector")).toHaveLength(2);
  expect(report.violations.some((v) => v.kind === "hidden-selector" && v.detail.includes("#hidden-clip") && v.detail.includes("none visible"))).toBe(true);
  const hiddenSelectorError = await rejection(() => expectLayoutInvariants(page, { controls: "button", overflowContainers: ["#hidden-clip"] }));
  expect(hiddenSelectorError).toContain("#hidden-clip");
  expect(hiddenSelectorError).toContain("none visible");
});

test("keyboard reachability detects controls Tab cannot reach and accepts walkable targets", async ({ page }) => {
  await page.setContent(`${BUTTONS}<button id="first">First</button><button id="second">Second</button>`);
  const forward = await expectTabReaches(page, ["#first", "#second"], { steps: 4 });
  expect(forward.some((step) => step.snapshot.matches.includes("#first"))).toBe(true);
  expect(forward.some((step) => step.snapshot.matches.includes("#second"))).toBe(true);
  expect(forward.some((step) => step.snapshot.focusVisible)).toBe(true);

  // Shift+Tab reaches the preceding control.
  const backward = await expectTabReaches(page, ["#first"], { direction: "backward", startSelector: "#second", steps: 3 });
  expect(backward[0]?.snapshot.matches).toContain("#first");

  // A visible button removed from the tab order never matches the declared target.
  await page.setContent(`${BUTTONS}<button id="first">First</button><button id="skip" tabindex="-1">Skip</button><button id="last">Last</button>`);
  const unreachable = await rejection(() => expectTabReaches(page, ["#skip"], { steps: 4 }));
  expect(unreachable).toContain("did not reach: #skip");

  // A focus target deliberately focused without :focus-visible when Tab traversal is intercepted; the walk's default
  // requireFocusVisible rejects it, the pure validator defaults to the same rule, and an explicit opt-out accepts it.
  await page.setContent(`${BUTTONS}<button id="mouse">Mouse focused</button><script>
    document.addEventListener("keydown", (event) => {
      if (event.key !== "Tab") return;
      event.preventDefault();
      document.querySelector("#mouse").focus({ focusVisible: false });
    });
  </script>`);
  const defaultVisibleFailure = await rejection(() => walkTabFocus(page, { steps: 1 }));
  expect(defaultVisibleFailure).toContain("lacks :focus-visible");
  const relaxed = await walkTabFocus(page, { steps: 1, requireFocusVisible: false });
  expect(relaxed[0]?.snapshot.focusVisible).toBe(false);
  const defaultStepFailure = await rejection(async () => expectFocusStepsValid(relaxed));
  expect(defaultStepFailure).toContain("lacks :focus-visible");
  expectFocusStepsValid(relaxed, { requireFocusVisible: false });
});

test("focus containment detects a dialog that lets Tab escape to the page", async ({ page }) => {
  await page.setContent(`${BUTTONS}<div role="dialog" id="dialog" tabindex="-1" style="width:300px;padding:12px">
    <button id="d1">Dialog one</button><button id="d2">Dialog two</button>
  </div><button id="behind">Behind the dialog</button><script>
    (() => {
      const dialog = document.querySelector("#dialog");
      const buttons = [...dialog.querySelectorAll("button")];
      dialog.addEventListener("keydown", (event) => {
        if (event.key !== "Tab") return;
        event.preventDefault();
        const index = buttons.indexOf(document.activeElement);
        const next = event.shiftKey ? (index <= 0 ? buttons.length - 1 : index - 1) : (index < 0 || index === buttons.length - 1 ? 0 : index + 1);
        buttons[next].focus();
      });
    })();
  </script>`);
  await page.locator("#d1").focus();
  const trapped = await expectFocusContained(page, { scope: "#dialog", steps: 5, directions: ["forward", "backward"], minDistinct: 2 });
  expect(trapped.every((entry) => entry.snapshot.inRoot)).toBe(true);
  expect(new Set(trapped.map((entry) => entry.snapshot.id)).size).toBe(2);

  // Without a trap, Tab leaves the dialog for the page behind it and the helper fails closed.
  await page.setContent(`${BUTTONS}<div role="dialog" id="dialog" tabindex="-1" style="width:300px;padding:12px">
    <button id="d1">Dialog one</button><button id="d2">Dialog two</button>
  </div><button id="behind">Behind the dialog</button>`);
  await page.locator("#d1").focus();
  const escaped = await rejection(() => expectFocusContained(page, { scope: "#dialog", steps: 2, directions: ["forward"] }));
  expect(escaped).toContain("focus left #dialog");

  // Tab skips a control inside an inert layer; an inert or aria-hidden active snapshot is rejected as invalid focus.
  await page.setContent(`${BUTTONS}<button id="first">First</button><div inert><button id="inert-target">Inert</button></div><button id="last">Last</button>`);
  const inertWalk = await expectTabReaches(page, ["#first", "#last"], { steps: 3 });
  expect(inertWalk.every((entry) => entry.snapshot.label !== "Inert")).toBe(true);
  const validSnapshot = inertWalk[0]!.snapshot;
  expect(focusSnapshotFailures(validSnapshot)).toEqual([]);
  const inertFailure = await rejection(async () => expectFocusSnapshotValid({ ...validSnapshot, inert: true }));
  expect(inertFailure).toContain("inert");
  const ariaHiddenFailure = await rejection(async () => expectFocusSnapshotValid({ ...validSnapshot, ariaHidden: true }));
  expect(ariaHiddenFailure).toContain("aria-hidden");
  // A live control augmented with aria-hidden after it receives focus is rejected by the browser snapshot too.
  await page.setContent(`${BUTTONS}<div aria-hidden="true"><button id="hidden">Hidden</button></div>`);
  await page.locator("#hidden").focus();
  const hiddenFailure = await rejection(() => expectActiveFocusValid(page));
  expect(hiddenFailure).toContain("aria-hidden");
});

test("Escape restoration helper accepts a clean restore and rejects focus lost to body or hidden controls", async ({ page }) => {
  const overlayScript = (restore: "trigger" | "body" | "hidden") => `
    <script>
      (() => {
        const open = document.querySelector("#open");
        const overlay = document.querySelector("#overlay");
        open.addEventListener("click", () => {
          overlay.hidden = false;
          document.querySelector("#inside").focus();
        });
        document.addEventListener("keydown", (event) => {
          if (event.key !== "Escape") return;
          overlay.hidden = true;
          if (${JSON.stringify(restore)} === "trigger") open.focus();
          if (${JSON.stringify(restore)} === "hidden") document.querySelector("#gone").focus();
          if (${JSON.stringify(restore)} === "body") document.activeElement && document.activeElement.blur();
        });
      })();
    </script>`;
  const markup = (restore: "trigger" | "body" | "hidden") => `${BUTTONS}
    <button id="open">Open overlay</button>
    <button id="gone" style="display:none">Gone</button>
    <div id="overlay" role="dialog" hidden style="width:300px;padding:12px">
      <button id="inside">Inside</button>
    </div>${overlayScript(restore)}`;

  await page.setContent(markup("trigger"));
  await page.locator("#open").click();
  await expect(page.locator("#overlay")).toBeVisible();
  const restored = await expectEscapeRestoresFocus(page, { overlay: page.locator("#overlay"), trigger: page.locator("#open") });
  expect(restored.id).toBe("open");
  expect(restored.visible).toBe(true);

  await page.setContent(markup("body"));
  await page.locator("#open").click();
  await expect(page.locator("#overlay")).toBeVisible();
  const lost = await rejection(() => expectEscapeRestoresFocus(page, { overlay: page.locator("#overlay"), trigger: page.locator("#open") }));
  expect(lost).toContain("focus returns to the overlay trigger after Escape");

  await page.setContent(markup("hidden"));
  await page.locator("#open").click();
  await expect(page.locator("#overlay")).toBeVisible();
  const hidden = await rejection(() => expectEscapeRestoresFocus(page, { overlay: page.locator("#overlay"), trigger: page.locator("#open") }));
  expect(hidden).toContain("focus returns to the overlay trigger after Escape");
});
