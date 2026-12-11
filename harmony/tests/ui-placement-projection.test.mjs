import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { registerHooks } from 'node:module';
import { resolveArkTSImport } from './support/arkts-import.mjs';

registerHooks({
  resolve(specifier, context, next) {
    if (context.parentURL?.includes('/entry/src/main/ets/') && specifier.startsWith('.')) {
      return resolveArkTSImport(specifier, context.parentURL);
    }
    return next(specifier, context);
  }
});

const { projectUIPlacements } = await import('../entry/src/main/ets/core/UIPlacementProjection.ts');
const { conversationHeaderLayout, conversationHeaderPatch, conversationHeaderRows } =
  await import('../entry/src/main/ets/core/ConversationPlacements.ts');
const { cases } = JSON.parse(readFileSync(new URL('../../spec/fixtures/ui-placements/upgrades.json', import.meta.url), 'utf8'));
const tasks = 'core/conversation.tasks';
const voice = 'module/voice/open';
const header = {
  id: 'core/conversation.header',
  entries: [tasks, voice, 'core/conversation.find'],
  variants: ['standard', 'spacious', 'dense', 'slim'],
};

test('Harmony inherits only its form factor in the shared three-layer upgrade fixture', () => {
  const { input, expected } = cases.find(row => row.name === 'three_layers_resolve_each_sheet_before_applying_the_next');
  const compact = expected.views.find(view => view.host === 'harmony');
  for (const recommendation of [input.before, input.after]) {
    const projected = projectUIPlacements(input.layout, recommendation, header, 'compact');
    const shared = compact.projection[0];
    assert.deepEqual(projected, {
      ...shared,
      entries: shared.entries.map(entry => ({ ...entry, binding: { ...entry.binding, hosts: ['harmony'] } })),
    });
    assert.deepEqual(projected.entries.filter(entry => entry.visibility !== 'hidden'), compact.visible);
    const regular = projectUIPlacements(input.layout, recommendation, header, 'regular');
    assert.equal(regular.entries[0].visibility, 'more');
    assert.equal(regular.limit, 5);
    assert.equal(regular.variant, 'spacious');
  }
});

test('the whole accepted baseline precedes overrides and the Harmony scope applies last in each sheet', () => {
  const { input } = cases.find(row => row.name === 'three_layers_resolve_each_sheet_before_applying_the_next');
  const layout = structuredClone(input.layout);
  layout.baseline.unshift({
    scope: 'harmony:compact', region_id: header.id, entries: [{ id: tasks, visibility: 'pinned' }],
    variant: 'dense', limit: 7,
  });
  const project = () => projectUIPlacements(layout, input.after, header, 'compact');
  assert.equal(project().entries[0].visibility, 'hidden', 'global override supersedes client baseline');
  assert.equal(project().variant, 'dense', 'absent override inherits the client baseline variant');
  layout.overrides.unshift({
    scope: 'harmony:compact', region_id: header.id, entries: [{ id: tasks, visibility: 'more' }], limit: 0,
  });
  assert.equal(project().entries[0].visibility, 'more');
  assert.equal(project().limit, 0, 'an explicit zero survives scope resolution');
});

test('an upgraded recommendation never activates an entry or a new host on its own', () => {
  const { input } = cases.find(row => row.name === 'existing_id_gets_its_first_phone_implementation');
  const region = {
    id: 'core/library.toolbar', entries: ['core/library.open', 'core/library.choose'], variants: ['standard'],
  };
  for (const recommendation of [input.before, input.after]) {
    assert.deepEqual(projectUIPlacements(input.layout, recommendation, region, 'compact').entries, []);
  }
  const threeLayers = cases.find(row => row.name === 'three_layers_resolve_each_sheet_before_applying_the_next').input;
  assert.deepEqual(
    projectUIPlacements(threeLayers.layout, threeLayers.after, header, 'regular'),
    projectUIPlacements(threeLayers.layout, threeLayers.before, header, 'regular'),
  );
});

test('the shared upgrade fixture keeps accepted order, grouping, and variant for a bound native host', () => {
  const { input, expected } = cases.find(row => row.name === 'frozen_visibility_order_group_and_variant');
  const layout = structuredClone(input.layout);
  const recommendations = structuredClone([input.before, input.after]);
  // Give this host the same accepted binding as the fixture's two existing hosts.
  for (const sheet of [layout.baseline, ...recommendations.map(value => value.baseline)]) {
    for (const bucket of sheet) {
      for (const entry of bucket.entries ?? []) {
        if (entry.binding?.hosts.includes('ios')) entry.binding.hosts.push('harmony');
      }
    }
  }
  const expectedView = expected.views.find(view => view.host === 'ios');
  for (const recommendation of recommendations) {
    const projection = projectUIPlacements(layout, recommendation, header, 'compact');
    assert.deepEqual(projection.entries.map(entry => ({
      region_id: projection.region_id, id: entry.id, visibility: entry.visibility,
      group: entry.binding.group, variant: projection.variant,
    })), expectedView.visible);
  }
});

test('unknown IDs, visibility values, variants, and scopes leave the inherited projection intact', () => {
  const { input } = cases.find(row => row.name === 'three_layers_resolve_each_sheet_before_applying_the_next');
  const layout = structuredClone(input.layout);
  layout.overrides.push(
    { scope: 'harmony:future', region_id: header.id, limit: 1, variant: 'dense' },
    { scope: 'harmony:regular', region_id: header.id, variant: 'future', order: ['core/future'],
      entries: [{ id: 'core/future', visibility: 'pinned' }, { id: tasks, visibility: 'future' }] },
  );
  assert.deepEqual(
    projectUIPlacements(layout, input.after, header, 'regular'),
    projectUIPlacements(input.layout, input.after, header, 'regular'),
  );
});

const conversation = 'core/conversation.';
const names = ['new-chat', 'share', 'ask-on-side', 'export', 'topics', 'files', 'terminal'];
const headerEntries = names.map((name, index) => ({
  id: conversation + name, visibility: index === 0 ? 'pinned' : 'more', binding: { hosts: ['harmony'] },
}));
const headerRecommendation = {
  digest: 'current-catalog',
  baseline: [
    { scope: 'global', region_id: header.id, entries: headerEntries.slice(0, 5), limit: 4 },
    { scope: 'harmony:compact', region_id: header.id, entries: headerEntries.slice(5) },
  ],
};
const headerRead = (baseline = headerRecommendation.baseline, overrides = []) => ({
  layout: { owner: { kind: 'hub_public', hub_scope: 'example-hub', manager_id: 'carrier' },
    revision: 'accepted', baseline, overrides },
  recommendation: headerRecommendation,
});
const override = (scope, id, visibility) => ({ scope, region_id: header.id, entries: [{ id, visibility }] });

test('native header defaults match the Harmony recommendation on older, upgraded and fresh Hubs', () => {
  for (const scope of ['compact', 'regular']) {
    const expected = headerEntries.slice(0, scope === 'compact' ? 7 : 5).map(({ id, visibility }) => [id, visibility]);
    for (const read of [undefined, headerRead([]), headerRead()]) {
      const layout = conversationHeaderLayout(read, scope);
      assert.deepEqual([...layout.visibility], expected);
      assert.deepEqual(layout.pinned, [conversation + 'new-chat']);
    }
  }
});

test('accepted pins and hidden actions apply only to their form factor and known host bindings', () => {
  const topics = conversation + 'topics', files = conversation + 'files', share = conversation + 'share';
  const read = headerRead(undefined, [
    override('web:compact', share, 'hidden'),
    { ...override('harmony:compact', topics, 'hidden'), entries: [
      { id: topics, visibility: 'hidden' }, { id: files, visibility: 'pinned' },
    ] },
    { ...override('harmony:regular', topics, 'pinned'), entries: [
      { id: topics, visibility: 'pinned' }, { id: files, visibility: 'pinned' },
    ] },
  ]);
  const compact = conversationHeaderLayout(read, 'compact');
  assert.equal(compact.visibility.get(share), 'more');
  assert.equal(compact.visibility.get(topics), 'hidden');
  assert.ok(compact.pinned.includes(files));
  const regular = conversationHeaderLayout(read, 'regular');
  assert.ok(regular.pinned.includes(topics));
  assert.ok(!regular.visibility.has(files));
});

test('the first Harmony visibility edit adopts only the missing binding in the same conditional PATCH', () => {
  const read = headerRead([]);
  for (const [formFactor, count] of [['compact', 7], ['regular', 5]]) {
    for (const id of headerEntries.slice(0, count).map(entry => entry.id)) {
      const target = { scope: 'harmony:' + formFactor, region_id: header.id, id };
      assert.deepEqual(conversationHeaderPatch(read, formFactor, id, 'hidden'), {
        owner: read.layout.owner, revision: 'accepted', operations: [
          { op: 'adopt_recommendation', revision: 'accepted', recommendation_digest: headerRecommendation.digest,
            confirmed: [{ target, leaf: 'binding' }] },
          { op: 'set_visibility', target, visibility: 'hidden' },
        ],
      });
      assert.equal(conversationHeaderPatch(read, formFactor, id, 'restore'), undefined);
    }
  }
  assert.equal(conversationHeaderPatch(read, 'regular', conversation + 'terminal', 'pinned'), undefined);
  assert.deepEqual(read.layout.baseline, []);
});

test('existing bindings require one visibility edit and restore clears only a known local override', () => {
  const id = conversation + 'export';
  const target = { scope: 'harmony:compact', region_id: header.id, id };
  const read = headerRead(undefined, [override('web:compact', id, 'hidden'), override('harmony:regular', id, 'hidden')]);
  assert.deepEqual(conversationHeaderPatch(read, 'compact', id, 'pinned').operations, [
    { op: 'set_visibility', target, visibility: 'pinned' },
  ]);
  assert.equal(conversationHeaderPatch(read, 'compact', id, 'restore'), undefined);
  const local = override(target.scope, id, 'pinned');
  read.layout.overrides.push(local);
  assert.deepEqual(conversationHeaderPatch(read, 'compact', id, 'restore').operations, [
    { op: 'clear_override', target, leaf: 'visibility' },
  ]);
  local.entries[0].visibility = 'future';
  assert.equal(conversationHeaderPatch(read, 'compact', id, 'restore'), undefined);
});

test('layout settings retain acknowledged values during saves and downgrade', () => {
  const id = conversation + 'share';
  const read = headerRead(undefined, [override('harmony:compact', id, 'hidden')]);
  for (const status of ['saving', 'offline', 'unavailable', 'loading', 'legacy']) {
    const rows = conversationHeaderRows(read, 'compact', status);
    assert.equal(rows.find(row => row.id === id).visibility, 'hidden');
    assert.ok(rows.every(row => !row.canEdit && !row.canRestore));
  }
  const conflict = conversationHeaderRows(read, 'compact', 'conflict').find(row => row.id === id);
  assert.equal(conflict.visibility, 'hidden');
  assert.ok(conflict.canEdit && conflict.canRestore);
  assert.equal(conversationHeaderRows(read, 'regular', 'ready').length, 5);
});
