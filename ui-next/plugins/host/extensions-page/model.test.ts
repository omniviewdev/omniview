import type {
  ExtensionEdge,
  ExtensionManifest,
  ExtensionOffer,
  ExtensionPoint,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { describe, expect, it } from 'vitest';
import {
  ExtensionAuthority,
  type Brief,
  type CatalogueEntry,
  type DeclaredExtensionPoint,
  type ExtensionCatalogue,
  type ExtensionSource,
  type ExtensionSwitches,
} from '../extensions/extensionAuthority';
import { type ExtensionState } from '../../../shell/plugins-page/extensionTypes';
import type { ExtensionRecord } from '../extensions/extensionDiagnostics';
import {
  ALL_OFF_REASON,
  buildExtensionsView,
  NO_FILTER,
  selectorKey,
  type EntryRow,
  type ExtensionsFilter,
  type ExtensionsInput,
  type ExtensionsRow,
  type ExtensionSubject,
  type PluginRow,
  type PointRow,
} from './model';

const entry = (
  point: string,
  offer: string,
  state: ExtensionState = 'active',
  sentence = '',
  label = offer.split('/')[1] ?? offer,
  when?: string,
  brief?: Brief,
): CatalogueEntry => ({
  point,
  offer,
  label,
  state,
  sentence,
  ...(when === undefined ? {} : { when }),
  ...(brief === undefined ? {} : { brief }),
});
const catalogue = (patch: Partial<ExtensionCatalogue>): ExtensionCatalogue => ({
  points: [],
  waiting: [],
  refusedSources: new Map(),
  newer: new Map(),
  notRunning: [],
  ...patch,
});
const names: Readonly<Record<string, string>> = {
  owner: 'Owner',
  other: 'Other Owner',
  peer: 'Peer',
  aaa: 'Aaa',
  gone: 'Gone',
};
const on: ExtensionSwitches = { enabled: true, disabled: new Set() };
const declaredTabs: DeclaredExtensionPoint = {
  point: 'owner/tabs',
  sourceGeneration: 'g1',
  declaration: {
    id: 'tabs',
    label: 'Detail tabs',
    protocol: 'owner/item@1',
    kind: 'view',
    fields: { kind: 'string' },
    placement: 'detail-tab',
    contract: { package: '@unit/points', version: '1.2.0', export: 'tabs' },
  },
};

const input = (patch: Partial<ExtensionsInput> = {}): ExtensionsInput => ({
  catalogue: catalogue({}),
  records: new Map(),
  name: (id) => names[id] ?? id,
  source: () => undefined,
  calls: () => undefined,
  declared: () => undefined,
  switches: on,
  ...patch,
});

const tabs = {
  point: 'owner/tabs',
  owner: 'owner',
  version: '2.0.0',
  label: 'Detail tabs',
  placement: 'detail-tab',
  protocol: 'owner/item@1',
  fields: ['kind', 'tag'],
  read: 'owner/rows@1',
} as const;
const menu = {
  point: 'owner/menu',
  owner: 'owner',
  version: '2.0.0',
  label: 'Header menu',
  placement: 'context-menu',
  protocol: 'owner/action@1',
  fields: [],
} as const;
const others = {
  point: 'other/side',
  owner: 'other',
  label: 'Side panels',
  placement: 'sidebar',
  protocol: 'other/panel@1',
  fields: [],
} as const;

const STALE =
  "Peer › Stale was built for a different definition of owner/item@1 than Owner declares. Rebuild Peer against Owner's current contract.";
const BROKEN = 'Peer › Broken failed in Owner › Detail tabs: This view fails on purpose';

const everyState: ExtensionCatalogue = catalogue({
  points: [
    {
      ...tabs,
      entries: [
        entry('owner/tabs', 'aaa/first'),
        entry('owner/tabs', 'peer/broken', 'failed', BROKEN, 'Broken', undefined, {
          problem: 'It failed: This view fails on purpose',
        }),
        entry('owner/tabs', 'peer/stale', 'refused', STALE, 'Stale', undefined, {
          problem:
            'It was built for a different definition of owner/item@1 than the owner declares.',
          remedy: "Rebuild it against the owner's current contract.",
        }),
        entry(
          'owner/tabs',
          'peer/extra',
          'over',
          'Peer › Extra is not shown in Owner › Detail tabs: Peer can show at most 3 of its offers there at a time.',
          'Extra',
          undefined,
          { problem: 'It is not shown: it can show at most 3 of its offers there at a time.' },
        ),
        entry('owner/tabs', 'peer/quiet', 'off', 'Turned off on the Extensions page.'),
      ],
    },
    { ...menu, entries: [] },
    { ...others, entries: [entry('other/side', 'peer/tool')] },
  ],
  waiting: [
    entry(
      'absent/panel',
      'peer/away',
      'waiting',
      'Peer › Away is waiting for absent to declare panel.',
      'Away',
      undefined,
      { problem: 'It is waiting for the owner to declare panel.' },
    ),
  ],
  refusedSources: new Map([['gone', 'extensions.v2.json could not be read.']]),
});

const keys = (rows: readonly ExtensionsRow[]): string[] =>
  rows.map((row) => `${row.kind}:${row.key}`);
const asking = (
  values: Readonly<Record<string, readonly string[]>>,
  text = '',
): ExtensionsFilter => ({
  ...NO_FILTER,
  text,
  clauses: Object.entries(values).map(([field, chosen]) => ({ field, values: chosen })),
});
const statesOf = (subjects: readonly ExtensionSubject[]): Record<ExtensionState, number> => {
  const counts: Record<ExtensionState, number> = {
    active: 0,
    waiting: 0,
    refused: 0,
    failed: 0,
    off: 0,
    over: 0,
  };
  for (const { state } of subjects) {
    counts[state]++;
  }

  return counts;
};
const entriesOf = (rows: readonly ExtensionsRow[]): EntryRow[] =>
  rows.filter((row): row is EntryRow => row.kind === 'entry');
const entryOf = (rows: readonly ExtensionsRow[], offer: string): EntryRow =>
  entriesOf(rows).find((row) => row.offer === offer)!;

describe('the rows of the Extensions page', () => {
  it('groups the points by their owner and lists each point’s extensions in the order the host takes them, then what waits and what was refused', () => {
    const { rows } = buildExtensionsView(input({ catalogue: everyState }), NO_FILTER);
    expect(keys(rows)).toEqual([
      'owner:owner:owner',
      'point:owner/tabs',
      'entry:owner/tabs|aaa/first',
      'entry:owner/tabs|peer/broken',
      'entry:owner/tabs|peer/stale',
      'entry:owner/tabs|peer/extra',
      'entry:owner/tabs|peer/quiet',
      'point:owner/menu',
      'owner:owner:other',
      'point:other/side',
      'entry:other/side|peer/tool',
      'group:waiting',
      'point:waiting:absent/panel',
      'entry:absent/panel|peer/away',
      'group:refused',
      'plugin:refused:gone',
    ]);
  });

  it("says when an extension shows only for what shows: one that is never shown says why and not when, and one that its contributor's limit can leave out says when it is not", () => {
    const never = entry(
      'owner/tabs',
      'peer/never',
      'over',
      'Peer › Never is not shown in Owner › Detail tabs: Peer can show at most 3 of its offers there at a time, and A, B and C come before it and apply wherever it does.',
      'Never',
      'kind equals x',
      {
        problem:
          'It is not shown: it can show at most 3 of its offers there at a time, and A, B and C come before it and apply wherever it does.',
      },
    );
    const some = entry(
      'owner/tabs',
      'peer/some',
      'active',
      '',
      'Some',
      'kind equals x and fewer than 3 of the offers of its plugin before it apply',
    );
    const { rows } = buildExtensionsView(
      input({ catalogue: catalogue({ points: [{ ...tabs, entries: [never, some] }] }) }),
      NO_FILTER,
    );
    expect(entryOf(rows, 'peer/never').why.full).not.toContain('Shows when');
    expect(entryOf(rows, 'peer/some').why.first).toBe(
      'Shows when kind equals x and fewer than 3 of the offers of its plugin before it apply',
    );
  });

  it('says what a point is, what it gives and reads, and who owns it and how its load came to be', () => {
    const view = buildExtensionsView(
      input({
        catalogue: everyState,
        declared: (point) => (point === 'owner/tabs' ? declaredTabs : undefined),
        source: (id) =>
          id === 'owner'
            ? { name: 'Owner', version: '2.0.0', generation: 'abcdef0123456789', dev: true }
            : undefined,
      }),
      NO_FILTER,
    );
    expect(view.rows[0]).toMatchObject({
      kind: 'owner',
      id: 'owner',
      name: 'Owner',
      version: '2.0.0',
      generation: 'abcdef0123456789',
      dev: true,
      points: 2,
      extensions: 5,
    });
    expect(view.rows[1] as PointRow).toMatchObject({
      label: 'Detail tabs',
      what: 'Detail tab · owner/item@1 · contract 1.2.0',
      facts: 'Facts: kind, tag',
      declared: true,
      summary: '1 failed · 1 refused · 1 over the limit · 1 off · 1 active',
    });
    expect(view.rows[7]).toMatchObject({
      kind: 'point',
      label: 'Header menu',
      facts: 'No facts',
      summary: 'Empty',
    });
  });

  it('says every state with the authority’s own sentence, and counts them, a refused plugin among the refusals', () => {
    const view = buildExtensionsView(input({ catalogue: everyState }), NO_FILTER);
    expect(entriesOf(view.rows).map((e) => [e.offer, e.state, e.sentence])).toEqual([
      ['aaa/first', 'active', ''],
      ['peer/broken', 'failed', BROKEN],
      ['peer/stale', 'refused', STALE],
      [
        'peer/extra',
        'over',
        'Peer › Extra is not shown in Owner › Detail tabs: Peer can show at most 3 of its offers there at a time.',
      ],
      ['peer/quiet', 'off', 'Turned off on the Extensions page.'],
      ['peer/tool', 'active', ''],
      ['peer/away', 'waiting', 'Peer › Away is waiting for absent to declare panel.'],
    ]);
    expect(statesOf(view.subjects)).toEqual({
      active: 2,
      waiting: 1,
      refused: 2,
      failed: 1,
      off: 1,
      over: 1,
    });
    expect([view.shown, view.total]).toEqual([8, 8]);
  });

  it('shows the switch of an extension on until it is turned off, and says why it cannot change while every extension is off', () => {
    const view = buildExtensionsView(input({ catalogue: everyState }), NO_FILTER);
    expect(
      entriesOf(view.rows)
        .filter((e) => !e.on)
        .map((e) => e.offer),
    ).toEqual(['peer/quiet']);
    expect(entriesOf(view.rows).every((e) => e.locked === undefined)).toBe(true);
    const allOff = buildExtensionsView(
      input({ catalogue: everyState, switches: { enabled: false, disabled: new Set() } }),
      NO_FILTER,
    );
    expect(entriesOf(allOff.rows).every((e) => e.locked === ALL_OFF_REASON)).toBe(true);
  });

  it('gives each extension its times and the step that is slow, and nothing for what has not run', () => {
    const records = new Map<string, ExtensionRecord>([
      [
        'owner/tabs|peer/broken',
        {
          key: 'owner/tabs|peer/broken',
          point: 'owner/tabs',
          offer: 'peer/broken',
          timings: { load: 1400, render: 80, read: 5 },
          slow: { stage: 'load', ms: 1400, sentence: 'slow' },
        },
      ],
      [
        'owner/tabs|aaa/first',
        {
          key: 'owner/tabs|aaa/first',
          point: 'owner/tabs',
          offer: 'aaa/first',
          timings: { evaluate: 3 },
        },
      ],
    ]);
    const { rows } = buildExtensionsView(input({ catalogue: everyState, records }), NO_FILTER);
    expect(entryOf(rows, 'aaa/first')).toMatchObject({ timings: { evaluate: 3 }, slow: undefined });
    expect(entryOf(rows, 'peer/broken')).toMatchObject({
      timings: { load: 1400, render: 80 },
      slow: 'load',
    });
    expect(entryOf(rows, 'peer/tool')).toMatchObject({ timings: {}, slow: undefined });
  });
});

describe('what a row says in its Why column', () => {
  it('says what is wrong and what to do about it on two lines, without the names the row already says, and keeps the whole sentence for the tooltip', () => {
    const { rows } = buildExtensionsView(input({ catalogue: everyState }), NO_FILTER);
    expect(entryOf(rows, 'peer/stale').why).toEqual({
      first: 'It was built for a different definition of owner/item@1 than the owner declares.',
      second: "Rebuild it against the owner's current contract.",
      full: STALE,
    });
    expect(entryOf(rows, 'peer/extra').why.first).toBe(
      'It is not shown: it can show at most 3 of its offers there at a time.',
    );
    expect(entryOf(rows, 'peer/away').why.first).toBe(
      'It is waiting for the owner to declare panel.',
    );
  });

  it('leaves a plugin\u2019s own message alone: a failure says its stage of the sentence and the message as it was thrown', () => {
    const { rows } = buildExtensionsView(input({ catalogue: everyState }), NO_FILTER);
    expect(entryOf(rows, 'peer/broken').why).toMatchObject({
      first: 'It failed: This view fails on purpose',
      second: '',
      full: BROKEN,
    });
    const named = catalogue({
      points: [
        {
          ...tabs,
          entries: [
            entry(
              'owner/tabs',
              'peer/broken',
              'failed',
              'Peer › Broken failed in Owner › Detail tabs: Owner is not defined. Peer too',
              'Broken',
              undefined,
              { problem: 'It failed: Owner is not defined. Peer too' },
            ),
          ],
        },
      ],
    });
    expect(
      entryOf(buildExtensionsView(input({ catalogue: named }), NO_FILTER).rows, 'peer/broken').why
        .first,
    ).toBe('It failed: Owner is not defined. Peer too');
  });

  it('says the brief as the authority made it, whatever the plugins are called: a name that is also a protocol or a word is never cut out of it', () => {
    const brief = {
      problem: 'It was built for owner/item@1; the owner now declares owner/item@2.',
      remedy: "Rebuild it against the owner's current contract.",
    };
    const odd = catalogue({
      points: [
        {
          ...tabs,
          entries: [
            entry(
              'owner/tabs',
              'it/stale',
              'refused',
              "it › Stale was built for owner/item@1; owner now declares owner/item@2. Rebuild it against owner's current contract.",
              'Stale',
              undefined,
              brief,
            ),
          ],
        },
      ],
    });
    expect(
      entryOf(
        buildExtensionsView(input({ catalogue: odd, name: (id) => id }), NO_FILTER).rows,
        'it/stale',
      ).why,
    ).toMatchObject({ first: brief.problem, second: brief.remedy });
  });

  it('says a sentence that does not start with the extension as it is', () => {
    const { rows } = buildExtensionsView(input({ catalogue: everyState }), NO_FILTER);
    expect(entryOf(rows, 'peer/quiet').why).toMatchObject({
      first: 'Turned off on the Extensions page.',
      second: '',
    });
  });

  it('says when an active extension shows, since active is not showing, and what a developer looks for under it', () => {
    const gated = catalogue({
      points: [
        {
          ...tabs,
          entries: [
            entry(
              'owner/tabs',
              'peer/gated',
              'active',
              '',
              'Gated',
              'tags includes on and kind equals Thing',
            ),
          ],
        },
      ],
    });
    const records = new Map<string, ExtensionRecord>([
      [
        'owner/tabs|peer/gated',
        {
          key: 'owner/tabs|peer/gated',
          point: 'owner/tabs',
          offer: 'peer/gated',
          timings: { load: 5, evaluate: 0 },
        },
      ],
    ]);
    const { rows } = buildExtensionsView(input({ catalogue: gated, records }), NO_FILTER);
    expect(entryOf(rows, 'peer/gated').why).toEqual({
      first: 'Shows when tags includes on and kind equals Thing',
      second: '5 ms load · 0 ms evaluate',
      full: 'Shows when tags includes on and kind equals Thing · 5 ms load · 0 ms evaluate',
    });
    expect(
      buildExtensionsView(input({ catalogue: gated }), { ...NO_FILTER, text: 'kind equals thing' })
        .shown,
    ).toBe(1);
  });

  it('gives the stage and time of a failure, what the contributor\u2019s code asked of its backend and what failed, and the load it came from', () => {
    const records = new Map<string, ExtensionRecord>([
      [
        'owner/tabs|peer/broken',
        {
          key: 'owner/tabs|peer/broken',
          point: 'owner/tabs',
          offer: 'peer/broken',
          timings: { load: 13 },
          failure: {
            stage: 'render',
            sentence: BROKEN,
            message: 'This view fails on purpose',
            at: Date.UTC(2026, 10, 29, 12, 5, 11),
          },
        },
      ],
    ]);
    const { rows } = buildExtensionsView(
      input({
        catalogue: everyState,
        records,
        calls: (id) =>
          id === 'peer'
            ? { calls: 4, failed: 1, last: { call: 'useConnections', at: 1 } }
            : undefined,
        source: (id) =>
          id === 'peer' ? { name: 'Peer', generation: 'abcdef0123456789', dev: true } : undefined,
      }),
      NO_FILTER,
    );
    expect(entryOf(rows, 'peer/broken').why.full).toMatch(
      /^Peer › Broken failed in Owner › Detail tabs: This view fails on purpose · failed at render, \d+:\d\d:\d\d [AP]M · 13 ms load · 4 backend calls, 1 failed, last useConnections · generation abcdef01 · dev-served$/,
    );
    expect(entryOf(rows, 'peer/tool').why).toMatchObject({
      first: '4 backend calls, 1 failed, last useConnections',
      second: 'generation abcdef01 · dev-served',
    });
  });

  it('has nothing to say for an active extension that has not run and has no condition', () => {
    expect(
      entryOf(buildExtensionsView(input({ catalogue: everyState }), NO_FILTER).rows, 'peer/tool')
        .why,
    ).toEqual({ first: '', second: '', full: '' });
  });

  it('describes each menu item, distinguishes backend actions from commands, and finds each by what it does', () => {
    const doing = (offer: string, action: CatalogueEntry['action']): CatalogueEntry => ({
      ...entry('owner/tabs', offer),
      ...(action === undefined ? {} : { action }),
    });
    const actions = catalogue({
      points: [
        {
          ...tabs,
          entries: [
            doing('peer/note', { kind: 'info' }),
            doing('peer/go', { kind: 'openView' }),
            doing('peer/restart', { kind: 'action' }),
            doing('peer/sync', { kind: 'command' }),
            doing('peer/ask', { kind: 'command', confirm: { destructive: false } }),
            doing('peer/wipe', { kind: 'command', confirm: { destructive: true } }),
            doing('peer/card', undefined),
          ],
        },
      ],
    });
    const { rows } = buildExtensionsView(input({ catalogue: actions }), NO_FILTER);
    expect(entriesOf(rows).map((row) => [row.offer, row.action])).toEqual([
      ['peer/note', 'shows information'],
      [
        'peer/go',
        "opens a view in the plugin's sidebar or as a tab; not offered on a page without one",
      ],
      ['peer/restart', 'runs a backend action'],
      ['peer/sync', 'runs a command'],
      ['peer/ask', 'runs a command, asks first'],
      ['peer/wipe', 'runs a command, asks first (destructive)'],
      ['peer/card', ''],
    ]);
    expect(
      keys(
        buildExtensionsView(input({ catalogue: actions }), { ...NO_FILTER, text: 'destructive' })
          .rows,
      ),
    ).toEqual(['owner:owner:owner', 'point:owner/tabs', 'entry:owner/tabs|peer/wipe']);
    expect(
      keys(
        buildExtensionsView(input({ catalogue: actions }), { ...NO_FILTER, text: 'backend action' })
          .rows,
      ),
    ).toEqual(['owner:owner:owner', 'point:owner/tabs', 'entry:owner/tabs|peer/restart']);
  });
});

describe('what a person chose', () => {
  it('finds a plugin by its name or its ID, as the owner of a point and as the plugin that adds to one', () => {
    expect(
      keys(
        buildExtensionsView(input({ catalogue: everyState }), { ...NO_FILTER, text: 'aaa' }).rows,
      ),
    ).toEqual(['owner:owner:owner', 'point:owner/tabs', 'entry:owner/tabs|aaa/first']);
    expect(
      keys(
        buildExtensionsView(input({ catalogue: everyState }), { ...NO_FILTER, text: 'Other Owner' })
          .rows,
      ),
    ).toEqual(['owner:owner:other', 'point:other/side', 'entry:other/side|peer/tool']);
    expect(
      keys(
        buildExtensionsView(input({ catalogue: everyState }), { ...NO_FILTER, text: 'gone' }).rows,
      ),
    ).toEqual(['group:refused', 'plugin:refused:gone']);
  });

  it('lists only the extensions in a state, with the points they are at, and no empty point or owner that holds none', () => {
    const failed = buildExtensionsView(
      input({ catalogue: everyState }),
      asking({ state: ['failed'] }),
    );
    expect(keys(failed.rows)).toEqual([
      'owner:owner:owner',
      'point:owner/tabs',
      'entry:owner/tabs|peer/broken',
    ]);
    expect([failed.shown, failed.total]).toEqual([1, 8]);
    const waiting = buildExtensionsView(
      input({ catalogue: everyState }),
      asking({ state: ['waiting'] }),
    );
    expect(keys(waiting.rows)).toEqual([
      'group:waiting',
      'point:waiting:absent/panel',
      'entry:absent/panel|peer/away',
    ]);
  });

  it('takes any value of one filter and every filter at once, with the search, and hands the filter bar all there is to count', () => {
    const view = buildExtensionsView(
      input({ catalogue: everyState }),
      asking({ state: ['failed', 'off'] }, 'peer'),
    );
    expect(entriesOf(view.rows).map((e) => e.offer)).toEqual(['peer/broken', 'peer/quiet']);
    expect(view.subjects).toHaveLength(8);
    const both = buildExtensionsView(
      input({ catalogue: everyState }),
      asking({ state: ['active'], plugin: ['Peer'] }),
    );
    expect(entriesOf(both.rows).map((e) => e.offer)).toEqual(['peer/tool']);
    expect(
      keys(
        buildExtensionsView(
          input({ catalogue: everyState }),
          asking({ point: ['Other Owner \u203a Side panels'] }),
        ).rows,
      ),
    ).toEqual(['owner:owner:other', 'point:other/side', 'entry:other/side|peer/tool']);
  });

  it('keeps an empty point when the filter asks for that point alone, and for no filter of an extension', () => {
    expect(
      keys(
        buildExtensionsView(
          input({ catalogue: everyState }),
          asking({ point: ['Owner \u203a Header menu'] }),
        ).rows,
      ),
    ).toEqual(['owner:owner:owner', 'point:owner/menu']);
    expect(
      keys(
        buildExtensionsView(input({ catalogue: everyState }), asking({ plugin: ['Peer'] })).rows,
      ),
    ).not.toContain('point:owner/menu');
  });

  it('searches the names, the IDs, the state, the sentence and the condition of an extension, and a point that matches brings the extensions at it', () => {
    const by = (query: string) =>
      keys(
        buildExtensionsView(input({ catalogue: everyState }), { ...NO_FILTER, text: query }).rows,
      ).filter((k) => k.startsWith('entry:'));
    expect(by('this view fails')).toEqual(['entry:owner/tabs|peer/broken']);
    expect(by('REBUILD PEER')).toEqual(['entry:owner/tabs|peer/stale']);
    expect(by('over the limit')).toEqual(['entry:owner/tabs|peer/extra']);
    expect(by('aaa/first')).toEqual(['entry:owner/tabs|aaa/first']);
    expect(by('side panels')).toEqual(['entry:other/side|peer/tool']);
    expect(by('nothing matches this')).toEqual([]);
  });

  it('keeps an empty point when it is asked for, and drops it when the search does not name it', () => {
    expect(
      keys(
        buildExtensionsView(input({ catalogue: everyState }), { ...NO_FILTER, text: 'header menu' })
          .rows,
      ),
    ).toEqual(['owner:owner:owner', 'point:owner/menu']);
    expect(
      keys(
        buildExtensionsView(input({ catalogue: everyState }), { ...NO_FILTER, text: 'aaa' }).rows,
      ),
    ).not.toContain('point:owner/menu');
  });

  it('says whether a search or a filter is in force', () => {
    expect(buildExtensionsView(input({ catalogue: everyState }), NO_FILTER).active).toBe(false);
    expect(
      buildExtensionsView(input({ catalogue: everyState }), { ...NO_FILTER, text: ' ' }).active,
    ).toBe(false);
    expect(
      buildExtensionsView(input({ catalogue: everyState }), asking({ state: ['off'] })).active,
    ).toBe(true);
  });
});

describe('what waits, what was refused and what is not running', () => {
  it('lists the extensions of an owner nobody runs by the point they name, and a plugin that was refused with the host’s sentence', () => {
    const view = buildExtensionsView(
      input({
        catalogue: everyState,
        source: (id) =>
          id === 'gone'
            ? { name: 'Gone', version: '0.1.0', generation: 'zz', dev: false }
            : undefined,
      }),
      NO_FILTER,
    );
    expect(view.rows.filter((row) => row.kind === 'group')).toMatchObject([
      { key: 'waiting', title: 'Waiting for an owner', count: 1 },
      { key: 'refused', title: 'Refused plugins', count: 1 },
    ]);
    expect(view.rows.find((row) => row.key === 'waiting:absent/panel')).toMatchObject({
      kind: 'point',
      label: 'panel',
      what: 'absent does not declare it',
      declared: false,
      summary: '1 waiting',
    });
    expect(view.rows.find((row): row is PluginRow => row.kind === 'plugin')).toMatchObject({
      id: 'gone',
      name: 'Gone',
      version: '0.1.0',
      state: 'refused',
      sentence: 'extensions.v2.json could not be read.',
    });
  });

  it('counts a plugin that was refused: a window with only that plugin shows its row and says one refused of one', () => {
    const only = catalogue({
      refusedSources: new Map([['gone', 'extensions.v2.json could not be read.']]),
    });
    const view = buildExtensionsView(input({ catalogue: only }), NO_FILTER);
    expect(keys(view.rows)).toEqual(['group:refused', 'plugin:refused:gone']);
    expect(statesOf(view.subjects)).toEqual({
      active: 0,
      waiting: 0,
      refused: 1,
      failed: 0,
      off: 0,
      over: 0,
    });
    expect([view.shown, view.total]).toEqual([1, 1]);
    expect(
      buildExtensionsView(input({ catalogue: only }), asking({ state: ['refused'] })).shown,
    ).toBe(1);
    const failedOnly = buildExtensionsView(
      input({ catalogue: only }),
      asking({ state: ['failed'] }),
    );
    expect([
      failedOnly.rows,
      statesOf(failedOnly.subjects).refused,
      failedOnly.shown,
      failedOnly.total,
    ]).toEqual([[], 1, 0, 1]);
    const missed = buildExtensionsView(input({ catalogue: only }), {
      ...NO_FILTER,
      text: 'nothing like it',
    });
    expect([missed.shown, missed.total]).toEqual([0, 1]);
  });

  it('lists what was left out of a plugin made for a later Omniview apart from the refused ones, and counts it as no extension', () => {
    const view = buildExtensionsView(
      input({
        catalogue: catalogue({ newer: new Map([['acme', 'Left out: offers.next.badge']]) }),
      }),
      NO_FILTER,
    );
    expect(view.rows).toMatchObject([
      { kind: 'group', key: 'newer', title: 'Needs a newer Omniview', count: 1 },
      { kind: 'plugin', id: 'acme', state: 'part', sentence: 'Left out: offers.next.badge' },
    ]);
    expect([view.shown, view.total, statesOf(view.subjects).refused]).toEqual([0, 0, 0]);
  });

  it('lists an extension that is off and waits for an owner nobody runs, so that it can be turned on', () => {
    const view = buildExtensionsView(
      input({
        catalogue: catalogue({
          waiting: [
            entry('absent/panel', 'peer/away', 'off', 'Turned off on the Extensions page.'),
          ],
        }),
      }),
      NO_FILTER,
    );
    expect(entriesOf(view.rows)).toMatchObject([{ offer: 'peer/away', state: 'off', on: false }]);
  });

  it('lists the installed plugins that are not running apart, with the sentence why, found by search, hidden while a state is asked for, and counted as no extension', () => {
    const idle = catalogue({
      notRunning: [
        {
          id: 'sleepy',
          name: 'Sleepy',
          version: '1.0.0',
          sentence: 'Turned off, so nothing of its extensions is read. Turn it on to read them.',
        },
      ],
    });
    const view = buildExtensionsView(input({ catalogue: idle }), NO_FILTER);
    expect(view.rows).toMatchObject([
      { kind: 'group', key: 'idle', title: 'Not running', count: 1 },
      {
        kind: 'plugin',
        id: 'sleepy',
        name: 'Sleepy',
        version: '1.0.0',
        state: 'idle',
        sentence: 'Turned off, so nothing of its extensions is read. Turn it on to read them.',
      },
    ]);
    expect([view.shown, view.total, statesOf(view.subjects).refused]).toEqual([0, 0, 0]);
    expect(
      keys(buildExtensionsView(input({ catalogue: idle }), { ...NO_FILTER, text: 'sleepy' }).rows),
    ).toEqual(['group:idle', 'plugin:idle:sleepy']);
    expect(
      buildExtensionsView(input({ catalogue: idle }), { ...NO_FILTER, text: 'other' }).rows,
    ).toEqual([]);
    expect(
      buildExtensionsView(input({ catalogue: idle }), asking({ state: ['active'] })).rows,
    ).toEqual([]);
  });
});

describe('the rows of the real authority', () => {
  const point = 'owner/tabs';
  const locator = { package: '@unit/points', version: '1.2.0', export: 'tabs' };
  const definition = {
    protocol: 'owner/item@1',
    kind: 'view',
    fields: { kind: 'string' },
  } as const;
  const pointOf = {
    ...definition,
    id: 'tabs',
    placement: 'detail-tab',
    label: 'Detail tabs',
    contract: locator,
  } as const satisfies ExtensionPoint;
  const offerOf = {
    ...definition,
    id: 'detail',
    label: 'Detail',
    requests: ['kind'],
  } as const satisfies ExtensionOffer;
  const source = (
    id: string,
    points: readonly ExtensionPoint[],
    offers: readonly ExtensionOffer[],
    bindings: readonly ExtensionEdge[],
    more: Partial<ExtensionSource> = {},
  ): ExtensionSource => {
    const manifest: ExtensionManifest = { schemaVersion: 2, id, points, offers, bindings };
    return {
      id,
      generation: `g-${id}`,
      manifest: JSON.stringify(manifest),
      ordinaryReady: points.length > 0,
      ...more,
    };
  };

  it('is the catalogue as it stands, with a failure from the diagnostics, a condition and a point nobody has filled', async () => {
    const a = new ExtensionAuthority();
    await a.replaceSources([
      source(
        'owner',
        [
          pointOf,
          {
            ...pointOf,
            id: 'empty',
            label: 'Empty point',
            contract: { ...locator, export: 'empty' },
          },
        ],
        [],
        [],
        { name: 'Owner', version: '2.0.0', dev: true },
      ),
      source(
        'peer',
        [],
        [offerOf, { ...offerOf, id: 'gated', label: 'Gated' }],
        [
          { offer: 'detail', target: point },
          { offer: 'gated', target: point, when: [{ field: 'kind', equals: 'Thing' }] },
        ],
        { name: 'Peer', version: '0.4.0' },
      ),
    ]);
    const [binding] = a.point(point);
    a.diagnostics.failed(binding, 'render', new Error('boom'));
    a.diagnostics.timed(binding, 'load', 12);
    const view = buildExtensionsView(
      {
        catalogue: a.catalogue(),
        records: a.diagnostics.getSnapshot().records,
        name: (id) => a.sourceName(id) ?? id,
        source: (id) => a.sourceInfo(id),
        calls: (id) => a.backendCalls(id),
        declared: (id) => a.declaredPoint(id),
        switches: on,
      },
      NO_FILTER,
    );
    // The host declares its own points, so the window lists it as an owner before any plugin: with no offer to either of them.
    expect(keys(view.rows)).toEqual([
      'owner:owner:host',
      'point:host/connection-panel',
      'point:host/list-column',
      'point:host/resource-item',
      'point:host/resource-panel',
      'point:host/resource-section',
      'point:host/resource-tab',
      'point:host/status-bar',
      'point:host/top-bar',
      'owner:owner:owner',
      'point:owner/empty',
      'point:owner/tabs',
      'entry:owner/tabs|peer/detail',
      'entry:owner/tabs|peer/gated',
    ]);
    expect(view.rows[9]).toMatchObject({
      name: 'Owner',
      version: '2.0.0',
      generation: 'g-owner',
      dev: true,
    });
    expect(view.rows[12]).toMatchObject({
      state: 'failed',
      sentence: 'Peer › Detail failed in Owner › Detail tabs: boom',
      timings: { load: 12 },
      version: '0.4.0',
      why: { first: 'It failed: boom' },
    });
    expect(view.rows[13]).toMatchObject({
      state: 'active',
      why: {
        first: 'Shows when kind equals Thing',
        second: expect.stringContaining('0 backend calls') as string,
      },
    });
    expect(view.rows[11]).toMatchObject({
      what: 'Detail tab · owner/item@1 · contract 1.2.0',
      summary: '1 failed · 1 active',
    });
    // A point of the host is told as a point of a plugin is: what it takes and the protocol it is built to, with no contract to name, and nothing in it.
    expect(view.rows[7]).toMatchObject({
      what: 'Status bar item · host/status-item@1',
      summary: 'Empty',
    });
    expect(view.rows[6]).toMatchObject({
      what: 'Resource tab · host/resource-tab@1',
      summary: 'Empty',
    });
    a.dispose();
  });
});

describe('the types of a plugin in development', () => {
  const cog = { provider: 'acme', type: 'cog' };
  const gear = { provider: 'acme', type: 'gear' };
  const said = new Map([
    [selectorKey(cog), { none: true, words: 'In none of 1 open connection: cog' }],
    [selectorKey(gear), { none: false, words: 'In 1 of 1 open connection: gear' }],
  ]);
  const whyOf = (selectors: CatalogueEntry['selectors']) => {
    const made = catalogue({
      points: [
        {
          ...tabs,
          entries: [
            { ...entry('owner/tabs', 'peer/x', 'active', '', 'X', 'type is so'), selectors },
          ],
        },
      ],
    });
    return entryOf(
      buildExtensionsView(
        input({
          catalogue: made,
          served: said,
          source: () => ({ name: 'Peer', generation: 'g', dev: true }),
        }),
        NO_FILTER,
      ).rows,
      'peer/x',
    ).why;
  };

  it('says that a type is served nowhere only where that keeps the extension from showing', () => {
    // One test holds for either of its types; two tests must both hold.
    expect(whyOf([[cog, gear]])).toMatchObject({
      first: 'Shows when type is so',
      full: expect.stringContaining('In none of 1 open connection: cog') as string,
    });
    expect(whyOf([[gear], [cog]])).toMatchObject({
      first: 'In none of 1 open connection: cog',
      second: 'Shows when type is so',
    });
  });
});

describe('a panel of a connection that no page can hold', () => {
  const of = (ofPlugins: readonly string[] | undefined, without: readonly string[]) => {
    const made = catalogue({
      points: [
        {
          ...tabs,
          point: 'host/connection-panel',
          entries: [
            {
              ...entry('host/connection-panel', 'peer/x', 'active', '', 'X'),
              ...(ofPlugins ? { ofPlugins } : {}),
            },
          ],
        },
      ],
    });
    const view = buildExtensionsView(
      input({
        catalogue: made,
        noOverview: (named) => named.length > 0 && named.every((id) => without.includes(id)),
      }),
      NO_FILTER,
    );
    return view.rows.flatMap((row) => (row.kind === 'entry' ? [[row.state, row.why.first]] : []));
  };

  it('is not called active, and says why', () => {
    expect(of(['far'], ['far'])).toEqual([['waiting', 'No overview page']]);
  });

  it('is active where a plugin it names has an overview page', () => {
    expect(of(['far', 'near'], ['far'])[0][0]).toBe('active');
  });
});
