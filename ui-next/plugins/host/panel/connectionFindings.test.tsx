import {
  useConnectionFindings,
  type ConnectionFindingsOfV1,
  type ConnectionFindingsV1,
  type FindingsHostV1,
} from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { CoverageRow } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import type { Row } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
// The reader is a chunk of its own. Loaded here, its first load is not part of the first test's time.
import '../checks/connectionFindings';
import { fakeFindingService, hostError } from '../checks/testing';
import { pageFindingsOf } from './findingsHost';
import { createHostProblems } from '../problems/store';
import { fakeProblemsService } from '../problems/testing';

// `ctx.findings.connection` read with `useConnectionFindings`, over a host that holds what a test says. The plugin is `alpha`; `fixture/check` is one of its checks.

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const TYPE = 'group::v1::Widget';
const address = {
  provider: 'p',
  authority: 'a-1',
  type: TYPE,
  id: 'w-1',
  scope: [{ dimension: 'area', value: 'north' }],
};
const OF: ConnectionFindingsOfV1 = {
  connection: 'c-1',
  scope: { dimension: 'area', values: ['north'] },
};

const row = (over: Partial<Row> = {}): Row => ({
  id: 'r-1',
  source: 'checks',
  key: 'f:f-1',
  severity: 'error',
  label: 'Widget without replicas',
  title: 'widget w-1 has no replica.',
  sourceName: 'alpha',
  targetName: 'w-1',
  subject: { kind: 'resource', plugin: 'alpha', connection: 'c-1', reference: { address } },
  labels: { check: 'fixture/check', type: TYPE },
  firstSeen: '2026-12-01T10:00:00Z',
  lastSeen: '2026-12-02T10:00:00Z',
  count: 3,
  state: 'open',
  ...over,
});

const judged = (over: Partial<CoverageRow> = {}): CoverageRow => ({
  type: TYPE,
  check: 'fixture/check',
  evaluated: 1,
  cleared: 1,
  unknown: {},
  skipped: 0,
  evidenceErrors: 0,
  quarantined: false,
  refused: [],
  ...over,
});

type Prepare = (findings: ReturnType<typeof fakeFindingService>) => void;

const MUTED = 'is:snoozed is:suppressed severity:>=warning -is:unknown';

/**
 * A host whose one check of the plugin targets the type and has judged it, and whose list holds these rows. `list` is what it says beside them: findings that were put away, records its bounds left out, checks of the plugin it refused, that it
 * lags behind what the checks of the connection say, how the connection stands among those the checks read (`mine`, `null` where they do not read it), and that another one has not answered yet.
 */
function host(
  prepare: Prepare = () => undefined,
  rows: Row[] = [],
  list: {
    readonly muted?: number;
    readonly mutedRows?: Row[];
    readonly leftOut?: number;
    readonly notLoaded?: number;
    readonly behind?: boolean;
    readonly slow?: boolean;
    readonly mine?: { readonly answered: boolean; readonly off?: boolean } | null;
  } = {},
) {
  const findings = fakeFindingService();
  findings.runsChecks([{ id: 'fixture/check' }]);
  findings.covers({ rows: [judged()] });
  findings.listsAfter([rows]);
  const { search, checks } = findings.api;
  vi.spyOn(findings.api, 'search').mockImplementation(async (encoded) => {
    const answer = await search(encoded);
    const asked: { query: string; cursor: string; limit: number } = JSON.parse(encoded);
    const put = list.mutedRows ?? [];
    const at = Number(asked.cursor);
    const after = at + asked.limit;
    const mine =
      list.mine === null
        ? []
        : [{ plugin: 'alpha', connection: 'c-1', ...(list.mine ?? { answered: true }) }];
    // The other one is another plugin's connection of the same id.
    const reads = [...mine, { plugin: 'beta', connection: 'c-1', answered: list.slow !== true }];
    // The host says it is checking while it lags behind any connection's checks, or one has not answered.
    const checking = list.behind === true || reads.some((one) => !one.answered);
    return (
      answer && {
        ...answer,
        reads,
        checking,
        behind: list.behind ?? false,
        leftOut: list.leftOut ?? 0,
        ...(asked.query === MUTED
          ? {
              rows: put.slice(at, after),
              cursor: after < put.length ? String(after) : '',
              total: list.muted ?? put.length,
            }
          : {}),
      }
    );
  });
  vi.spyOn(findings.api, 'checks').mockImplementation(async (encoded) => {
    const answer = await checks(encoded);
    return (
      answer && {
        ...answer,
        notLoaded: Array.from({ length: list.notLoaded ?? 0 }, () => ({
          check: 'fixture/broken',
          field: 'when',
          message: 'does not compile',
        })),
      }
    );
  });
  prepare(findings);
  const service = fakeProblemsService(findings);
  const problems = createHostProblems(
    service.api,
    (plugin) => plugin,
    () => undefined,
  );
  problems.attach();
  return { findings, handle: pageFindingsOf(problems)('alpha') };
}

async function settle() {
  await act(async () => {
    await vi.dynamicImportSettled();
  });
  for (let turn = 0; turn < 3; turn++) {
    await act(async () => Promise.resolve());
  }
}

async function reading(
  handle: FindingsHostV1 | undefined,
  of: ConnectionFindingsOfV1 = OF,
  readers = 1,
) {
  const said: ConnectionFindingsV1[] = [];
  function Reads({ at }: { readonly at: number }) {
    const answer = useConnectionFindings(handle, of);
    said[at] = answer;
    return null;
  }

  const view = render(
    <>
      {Array.from({ length: readers }, (_, at) => (
        <Reads key={at} at={at} />
      ))}
    </>,
  );
  await settle();
  return { view, answer: (at = 0): ConnectionFindingsV1 => said[at] };
}

const ready = (answer: ConnectionFindingsV1) => {
  if (answer.state !== 'ready') {
    throw new Error(`not ready: ${answer.state}`);
  }

  return answer;
};

describe('useConnectionFindings', () => {
  it('asks the list for the open findings, above notes, of the plugin’s checks on the connection, folded and narrowed', async () => {
    const { findings, handle } = host(undefined, [row()]);
    const { answer } = await reading(handle);

    expect(findings.searches).toEqual([
      {
        query: 'is:open severity:>=warning -is:unknown',
        cursor: '',
        limit: 200,
        fold: true,
        checksOf: { plugin: 'alpha', connection: 'c-1' },
        scope: OF.scope,
      },
      {
        query: MUTED,
        cursor: '',
        limit: 500,
        checksOf: { plugin: 'alpha', connection: 'c-1' },
        scope: OF.scope,
      },
    ]);
    expect(answer()).toEqual({
      state: 'ready',
      checked: true,
      total: 1,
      muted: 0,
      mutedTargets: [],
      findings: [
        {
          id: 'f-1',
          check: 'fixture/check',
          title: 'Widget without replicas',
          severity: 'error',
          sentence: 'widget w-1 has no replica.',
          name: 'w-1',
          target: { pluginID: 'alpha', route: { connection: 'c-1' }, reference: { address } },
          members: 1,
          stale: false,
        },
      ],
    });
  });

  it('names a row of several after their owner', async () => {
    const { handle } = host(undefined, [
      row({
        members: 3,
        group: 'g-1',
        labels: { check: 'fixture/check', owner: 'web', ownerKind: 'Gadget' },
      }),
    ]);
    const { answer } = await reading(handle);

    expect(ready(answer()).findings).toMatchObject([{ id: 'g-1', name: 'web', members: 3 }]);
  });

  it('names the two rows of one owner apart where some of its findings are not confirmed', async () => {
    const several = {
      members: 2,
      group: 'g-1',
      labels: { check: 'fixture/check', owner: 'web', ownerKind: 'Gadget' },
    };
    const { handle } = host(undefined, [
      row(several),
      row({ ...several, id: 'r-2', key: 'f:f-2', stale: true }),
    ]);
    const { answer } = await reading(handle);

    expect(ready(answer()).findings.map((finding) => finding.id)).toEqual(['g-1', 'g-1:unsure']);
  });

  it('counts the findings that were put away, so that a page need not say that nothing is wrong over them', async () => {
    const { handle } = host(undefined, [], { muted: 2 });
    const { answer } = await reading(handle);

    expect(answer()).toEqual({
      state: 'ready',
      checked: true,
      total: 0,
      muted: 2,
      mutedTargets: [],
      findings: [],
    });
  });

  it('names the objects that the muted findings are on, each with how many, and nothing else of them', async () => {
    const on = (key: string, id: string) =>
      row({
        key,
        state: 'snoozed',
        targetName: id,
        subject: {
          kind: 'resource',
          plugin: 'alpha',
          connection: 'c-1',
          reference: { address: { ...address, id } },
        },
      });
    const { handle } = host(undefined, [], {
      mutedRows: [
        on('f:f-1', 'w-1'),
        on('f:f-2', 'w-2'),
        on('f:f-3', 'w-1'),
        row({ key: 'f:f-4', subject: { kind: 'none' } }),
      ],
    });
    const { answer } = await reading(handle);
    const target = (id: string) => ({
      pluginID: 'alpha',
      route: { connection: 'c-1' },
      reference: { address: { ...address, id } },
    });

    expect(ready(answer()).muted).toBe(4);
    expect(ready(answer()).mutedTargets).toEqual([
      { target: target('w-1'), count: 2 },
      { target: target('w-2'), count: 1 },
    ]);
  });

  it.each([
    [1200, 3, 1200],
    [6000, 10, 5000],
  ])(
    'reads the objects of %i muted findings a page at a time, up to a bound',
    async (many, pages, told) => {
      const mutedRows = Array.from({ length: many }, (_, index) =>
        row({
          key: `f:f-${String(index)}`,
          subject: {
            kind: 'resource',
            plugin: 'alpha',
            connection: 'c-1',
            reference: { address: { ...address, id: `w-${String(index)}` } },
          },
        }),
      );
      const { findings, handle } = host(undefined, [], { mutedRows });
      const { answer } = await reading(handle);

      expect(
        findings.searches.filter((search) => (search as { query: string }).query === MUTED),
      ).toHaveLength(pages);
      expect(ready(answer()).muted).toBe(many);
      expect(ready(answer()).mutedTargets).toHaveLength(told);
    },
  );

  it.each([
    ['there is a finding, though the list lags', [row()], { behind: true }],
    ['there is a muted one, though the list lags', [], { muted: 1, behind: true }],
    // The list says it is checking for as long as that one takes, which says nothing of this one.
    ['it is another connection that has not answered', [], { slow: true }],
  ])('stays checked where %s', async (_, rows, list) => {
    const { handle } = host(undefined, rows, list);
    const { answer } = await reading(handle);

    expect(ready(answer()).checked).toBe(true);
  });

  it.each([
    ['the list left findings out at its bounds', { leftOut: 1 }, 'left-out'],
    ['a check of the plugin was not loaded', { notLoaded: 1 }, 'not-loaded'],
    ['an empty list lags behind the checks of the connection', { behind: true }, 'not-yet'],
    [
      'an empty list lags while another connection has not answered',
      { behind: true, slow: true },
      'not-yet',
    ],
    [
      'the connection has left those the checks read since the coverage was read, while another has not answered',
      { mine: null, slow: true },
      'not-yet',
    ],
    [
      'the checks of the connection were turned off since the coverage was read, while another has not answered',
      { mine: { answered: true, off: true }, slow: true },
      'not-yet',
    ],
    ['the connection has not answered again', { mine: { answered: false } }, 'not-yet'],
    ['the connection has left, and another plugin reads one of its id', { mine: null }, 'not-yet'],
  ])('is not checked where %s', async (_, list, why) => {
    const { handle } = host(undefined, [], list);
    const { answer } = await reading(handle);

    expect(answer()).toEqual({
      state: 'ready',
      checked: false,
      why,
      notChecked: [],
      total: 0,
      muted: 0,
      mutedTargets: [],
      findings: [],
    });
  });

  it.each([
    [
      'one of two checks never ran for its settings',
      [{ id: 'fixture/check' }, { id: 'fixture/other', refusals: ['params'] }],
      { rows: [judged()] },
      'undecided',
    ],
    [
      'one of two checks leaves out a type that is sensitive',
      [{ id: 'fixture/check' }, { id: 'fixture/other', type: '*' }],
      {
        rows: [judged(), judged({ check: 'fixture/other', cleared: 0 })],
        skipped: [{ type: TYPE, checks: ['fixture/other'] }],
      },
      'undecided',
    ],
    [
      'the only check of a sensitive type leaves it out',
      [{ id: 'fixture/other', type: '*' }],
      { rows: [], skipped: [{ type: TYPE, checks: ['fixture/other'] }] },
      'could-not-judge',
    ],
  ])('is not checked where %s', async (_, checks, coverage, why) => {
    const { handle } = host((findings) => {
      findings.runsChecks(checks);
      findings.covers(coverage);
    });
    const { answer } = await reading(handle);

    expect(answer()).toEqual({
      state: 'ready',
      checked: false,
      why: undefined,
      notChecked: [{ type: TYPE, why }],
      total: 0,
      muted: 0,
      mutedTargets: [],
      findings: [],
    });
  });

  const OFF = 'group::v1::Gadget';
  const ABSENT = 'group::v1::Sprocket';
  const other = { id: 'fixture/other', type: OFF, enabled: false };
  const gone = { id: 'fixture/gone', type: ABSENT };
  const without = { types: [{ type: ABSENT, reason: 'unsupported' }], absent: [ABSENT] };

  it.each([
    [
      'a check that ships off',
      [{ id: 'fixture/check' }, { ...other, maturity: 'incubating' }],
      { turnedOff: [OFF] },
    ],
    [
      'a check that the person turned off',
      [{ id: 'fixture/check' }, { ...other, maturity: 'stable' }],
      { turnedOff: [OFF] },
    ],
    [
      'a type that the connection does not have, which holds nothing',
      [{ id: 'fixture/check' }, gone],
      without,
    ],
    [
      'both kinds beside one that was judged',
      [{ id: 'fixture/check' }, other, gone],
      { ...without, turnedOff: [OFF] },
    ],
  ])('counts no gap for %s', async (_, checks, coverage) => {
    const { handle } = host((findings) => {
      findings.runsChecks(checks);
      findings.covers({ rows: [judged()], ...coverage });
    });
    const { answer } = await reading(handle);

    expect(answer()).toEqual({
      state: 'ready',
      checked: true,
      total: 0,
      muted: 0,
      mutedTargets: [],
      findings: [],
    });
  });

  it.each([
    [
      'every check is off',
      [{ id: 'fixture/check', enabled: false }, other],
      { turnedOff: [TYPE, OFF] },
    ],
    ['the connection has none of the types', [gone], without],
    ['what is not off is not there', [other, gone], { ...without, turnedOff: [OFF] }],
    [
      'every check of the plugin is off, while a person’s keeps the type on',
      [{ id: 'fixture/check', enabled: false }],
      {},
    ],
  ])('is not checked where nothing was looked at: %s', async (_, checks, coverage) => {
    const { handle } = host((findings) => {
      findings.runsChecks(checks);
      findings.covers({ rows: [], ...coverage });
    });
    const { answer } = await reading(handle);

    expect(answer()).toEqual({
      state: 'ready',
      checked: false,
      why: 'nothing-checked',
      notChecked: [],
      total: 0,
      muted: 0,
      mutedTargets: [],
      findings: [],
    });
  });

  // Within a scope only what is scoped by that dimension can be in it. The plugin's other check is of a type that is not.
  const scoped = [
    { type: TYPE, names: ['area'] },
    { type: OFF, names: [] },
  ];
  const unscoped = { id: 'fixture/other', type: OFF };
  const elsewhere = judged({ type: OFF, check: 'fixture/other' });

  it.each([
    [
      'nothing that is on is of a type in the scope',
      [{ id: 'fixture/check', enabled: false }, unscoped],
      { rows: [elsewhere] },
      { checked: false, why: 'nothing-checked', notChecked: [] },
    ],
    [
      'the gap is in a type that is not in the scope',
      [{ id: 'fixture/check' }, unscoped],
      { rows: [judged()], types: [{ type: OFF, reason: 'denied' }] },
      { checked: true },
    ],
    [
      'the host does not say how the type of the gap is scoped',
      [{ id: 'fixture/check' }, unscoped],
      { rows: [judged()], types: [{ type: OFF, reason: 'unsupported' }], dimensions: [scoped[0]] },
      { checked: false, notChecked: [{ type: OFF, why: 'unsupported' }] },
    ],
  ])('within a scope, where %s', async (_, checks, coverage, expected) => {
    const { handle } = host((findings) => {
      findings.runsChecks(checks);
      findings.covers({ dimensions: scoped, ...coverage });
    });
    const { answer } = await reading(handle);

    expect(answer()).toMatchObject(expected);
  });

  it('says nothing of the checks of another plugin that run on what is shared with it', async () => {
    const { handle } = host((findings) => {
      findings.runsChecks([{ id: 'fixture/check' }, { id: 'other/check', by: 'other' }]);
      findings.covers({
        rows: [judged()],
        notRun: [{ type: TYPE, check: 'other/check', plugin: 'other', reason: 'not-asked' }],
      });
    });
    const { answer } = await reading(handle);

    expect(ready(answer())).toMatchObject({ checked: true });
  });

  it('names the types in the order of their ids', async () => {
    const { handle } = host((findings) => {
      findings.runsChecks([{ id: 'fixture/check', type: '*' }]);
      findings.covers({
        types: ['group::v1::Sprocket', 'group::v1::Gadget'].map((type) => ({
          type,
          reason: 'denied',
        })),
        rows: [],
      });
    });
    const { answer } = await reading(handle);

    expect(answer()).toMatchObject({
      notChecked: [
        { type: 'group::v1::Gadget', why: 'denied' },
        { type: 'group::v1::Sprocket', why: 'denied' },
      ],
    });
  });

  it.each([
    [
      'the only check of a type refuses it',
      [{ id: 'fixture/check' }],
      { rows: [judged({ cleared: 0, first: true, refused: ['phase'] })] },
      'could-not-judge',
    ],
    [
      'one of two checks was stopped',
      [{ id: 'fixture/check' }, { id: 'fixture/other' }],
      { rows: [judged(), judged({ check: 'fixture/other', quarantined: true })] },
      'quarantined',
    ],
    [
      'one of two checks is stopped and has no row',
      [{ id: 'fixture/check' }, { id: 'fixture/other' }],
      { rows: [judged()], quarantines: [{ check: 'fixture/other', cause: 'over-budget', at: '' }] },
      'quarantined',
    ],
  ])('names why where %s', async (_, checks, coverage, why) => {
    const { handle } = host((findings) => {
      findings.runsChecks(checks);
      findings.covers(coverage);
    });
    const { answer } = await reading(handle);

    expect(answer()).toMatchObject({ checked: false, notChecked: [{ type: TYPE, why }] });
  });

  it.each([
    ['no value', []],
    ['65 values', Array.from({ length: 65 }, (_, at) => `area-${String(at)}`)],
  ])('refuses a scope of %s, and says why', async (_, values) => {
    const { findings, handle } = host(undefined, [row()]);
    const { answer } = await reading(handle, {
      connection: 'c-1',
      scope: { dimension: 'area', values },
    });

    expect(answer()).toEqual({
      state: 'ready',
      checked: false,
      why: 'bad-scope',
      notChecked: [],
      total: 0,
      muted: 0,
      mutedTargets: [],
      findings: [],
    });
    expect(findings.searches).toEqual([]);
  });

  it.each([
    [
      'a type that may not be listed',
      { types: [{ type: TYPE, reason: 'denied' }], rows: [] },
      'denied',
    ],
    [
      'a type that the host does not follow',
      { types: [{ type: TYPE, reason: 'unsupported' }], rows: [] },
      'unsupported',
    ],
    [
      'a check that ran out of budget after it judged some',
      { rows: [judged({ cleared: 500, skipped: 500 })] },
      'undecided',
    ],
    ['a type that no check has judged yet', { rows: [] }, 'not-yet'],
    [
      'a type whose first pass has not ended',
      { rows: [judged({ cleared: 0, first: true })] },
      'not-yet',
    ],
    ['a check that was stopped', { rows: [judged({ quarantined: true })] }, 'could-not-judge'],
    [
      'a check that could not decide for some',
      { rows: [judged({ unknown: { missing: 1 } })] },
      'undecided',
    ],
  ])('names %s, so that an empty list is not none', async (_, coverage, why) => {
    const { handle } = host((findings) => {
      findings.covers(coverage);
    });
    const { answer } = await reading(handle);

    expect(answer()).toEqual({
      state: 'ready',
      checked: false,
      why: undefined,
      notChecked: [{ type: TYPE, why }],
      total: 0,
      muted: 0,
      mutedTargets: [],
      findings: [],
    });
  });

  it.each([
    [
      'checks are off on the connection',
      (findings: ReturnType<typeof fakeFindingService>) => {
        findings.covers({ off: true });
      },
      'off',
    ],
    [
      'the connection is not read',
      (findings: ReturnType<typeof fakeFindingService>) => {
        findings.covers({ unread: 'waiting' });
      },
      'waiting',
    ],
    [
      'the plugin has no check',
      (findings: ReturnType<typeof fakeFindingService>) => {
        findings.runsChecks([]);
      },
      'no-check',
    ],
  ])('says that %s', async (_, prepare, why) => {
    const { handle } = host(prepare);
    const { answer } = await reading(handle);

    expect(answer()).toEqual({
      state: 'ready',
      checked: false,
      why,
      notChecked: [],
      total: 0,
      muted: 0,
      mutedTargets: [],
      findings: [],
    });
  });

  it('is not checked where no check of the plugin is for this provider', async () => {
    const { handle } = host((findings) => {
      findings.runsChecks([{ id: 'fixture/check', refusals: ['provider'] }]);
      findings.covers({ rows: [] });
    });
    const { answer } = await reading(handle);

    expect(answer()).toEqual({
      state: 'ready',
      checked: false,
      why: 'no-check',
      notChecked: [],
      total: 0,
      muted: 0,
      mutedTargets: [],
      findings: [],
    });
  });

  it('reads once for two readers, again at a change, and no longer when the last has left', async () => {
    const { findings, handle } = host(undefined, [row()]);
    const { view, answer } = await reading(handle, OF, 2);

    expect(answer(1)).toBe(answer(0));
    expect(findings.searches).toHaveLength(2);
    expect(findings.coverageReads).toHaveLength(1);

    await act(async () => {
      findings.changed();
    });
    await settle();
    expect(findings.searches).toHaveLength(4);

    view.unmount();
    await act(async () => {
      findings.changed();
    });
    await settle();
    expect(findings.searches).toHaveLength(4);
    expect(findings.listeners.size).toBe(0);
  });

  it('says nothing of a connection that could not be read, and is unavailable on a host that predates it', async () => {
    const { handle } = host((findings) => {
      vi.spyOn(findings.api, 'search').mockRejectedValue(hostError('INTERNAL', 'no'));
    });
    expect((await reading(handle)).answer()).toEqual({ state: 'unavailable' });

    const { connection, ...older } = handle;
    expect((await reading(older)).answer()).toEqual({ state: 'unavailable' });
    expect((await reading(undefined)).answer()).toEqual({ state: 'unavailable' });
  });
});
