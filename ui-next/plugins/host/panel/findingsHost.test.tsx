import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  addressKey,
  useFindings,
  type FindingsHostV1,
  type FindingsV1,
  type GraphResourceTarget,
} from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type {
  Check,
  CoverageAnswer,
  CoverageRow,
} from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import type { Row } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
// The reader is a chunk of its own. Loaded here, its first load is not part of the first test's time.
import '../checks/objectFindings';
import { fakeFindingService } from '../checks/testing';
import { pageFindingsOf } from './findingsHost';
import { createHostProblems } from '../problems/store';
import { fakeProblemsService } from '../problems/testing';

// `ctx.findings` read with `useFindings`, over a host that holds what a test says. The plugin is `alpha`; `fixture/check` is one of its checks.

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
const target = (pluginID = 'alpha', connection = 'c-1'): GraphResourceTarget => ({
  pluginID,
  route: { connection },
  reference: { address },
});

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

type Case = {
  readonly name: string;
  readonly type: string;
  readonly coverage: Partial<Omit<CoverageAnswer, 'rows'>> & {
    readonly reads?: readonly string[];
    readonly rows?: ReadonlyArray<Partial<CoverageRow>>;
  };
  readonly found?: readonly string[];
  readonly gap?: string;
  readonly unjudged?: number;
};

const CASES = JSON.parse(
  readFileSync(
    path.join(
      path.dirname(fileURLToPath(import.meta.url)),
      '../../../../backend/pkg/plugin/resource/testdata/check_coverage_corpus.json',
    ),
    'utf8',
  ),
) as readonly Case[];

type Prepare = (findings: ReturnType<typeof fakeFindingService>) => void;

/** A host whose one check of the plugin targets the type and has judged it. */
function host(prepare: Prepare = () => undefined, rows: Row[] = []) {
  const findings = fakeFindingService();
  findings.runsChecks([{ id: 'fixture/check' }]);
  findings.covers({ rows: [judged()] });
  findings.ofResources(rows);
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
  await act(async () => Promise.resolve());
}

async function reading(
  handle: FindingsHostV1,
  of: GraphResourceTarget | undefined = target(),
  readers = 1,
) {
  const said: FindingsV1[] = [];
  function Reads({ at }: { readonly at: number }) {
    const answer = useFindings(handle, of);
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
  return { view, said, answer: (): FindingsV1 => said[0] };
}

const found = (answer: FindingsV1) => (answer.state === 'ready' ? answer.findings : undefined);
const why = (answer: FindingsV1) =>
  answer.state === 'ready' && !answer.checked ? answer.why : undefined;

describe('what a page reads of the findings of its own objects', () => {
  it("answers the open findings of the object that the plugin's own checks made, and nothing else of them", async () => {
    const { findings, handle } = host(
      (held) => {
        held.runsChecks([{ id: 'fixture/check' }, { id: 'fixture/other' }]);
        held.covers({ rows: [judged(), judged({ check: 'fixture/other' })] });
      },
      [
        row(),
        row({
          id: 'r-2',
          key: 'f:f-2',
          stale: true,
          subject: {
            kind: 'resource',
            plugin: 'alpha',
            connection: 'c-1',
            reference: { address },
            part: { kind: 'port', name: 'web' },
          },
          labels: { check: 'fixture/other', type: TYPE },
        }),
        row({ id: 'r-3', key: 'f:f-3', state: 'suppressed' }),
        row({ id: 'r-4', key: 'f:f-4', state: 'snoozed' }),
        row({ id: 'r-5', key: 'f:f-5', state: 'resolving' }),
        row({ id: 'r-6', source: 'alerts', key: 'alert:1' }),
        row({ id: 'r-7', key: 'types:denied' }),
        // Another plugin's check on this plugin's object, which the section shows and the plugin is not told.
        row({
          id: 'r-8',
          key: 'f:f-8',
          title: 'said by another plugin',
          labels: { check: 'elsewhere/check', type: TYPE },
        }),
        row({
          id: 'r-9',
          key: 'f:f-9',
          title: 'of another connection',
          subject: { kind: 'resource', plugin: 'alpha', connection: 'c-2', reference: { address } },
        }),
      ],
    );

    const { answer } = await reading(handle);

    expect(answer()).toEqual({
      state: 'ready',
      checked: true,
      couldNotJudge: 0,
      findings: [
        {
          id: 'f-1',
          check: 'fixture/check',
          severity: 'error',
          sentence: 'widget w-1 has no replica.',
          stale: false,
          firstSeen: '2026-12-01T10:00:00Z',
          lastSeen: '2026-12-02T10:00:00Z',
        },
        {
          id: 'f-2',
          check: 'fixture/other',
          severity: 'error',
          sentence: 'widget w-1 has no replica.',
          stale: true,
          part: { kind: 'port', name: 'web' },
          firstSeen: '2026-12-01T10:00:00Z',
          lastSeen: '2026-12-02T10:00:00Z',
        },
      ],
    });
    expect(findings.subjects).toEqual([
      { plugin: 'alpha', connection: 'c-1', addressKey: addressKey(address) },
    ]);
  });

  it('holds no evidence, and no value that a row carries beside the sentence', async () => {
    const canary = 'canary-7f3a';
    const { findings, handle } = host(undefined, [
      row({
        label: canary,
        targetName: canary,
        category: canary,
        class: canary,
        reason: canary,
        sourceName: canary,
        connectionName: canary,
        labels: { check: 'fixture/check', type: TYPE, 'scope.area': canary },
      }),
    ]);

    const { answer } = await reading(handle);

    expect(found(answer())).toHaveLength(1);
    expect(JSON.stringify(answer())).not.toContain(canary);
    expect(Object.keys(found(answer())![0])).not.toContain('evidence');
    // The evidence is in the finding's detail, which is never asked for.
    expect(findings.asked).toEqual([]);
  });

  it("answers nothing of another plugin's object, and asks the host nothing", async () => {
    const { findings, handle } = host(undefined, [
      row({
        subject: { kind: 'resource', plugin: 'beta', connection: 'c-1', reference: { address } },
      }),
    ]);

    const { answer } = await reading(handle, target('beta'));

    expect(answer()).toEqual({ state: 'unavailable' });
    expect(findings.subjects).toEqual([]);
    expect(findings.listeners.size).toBe(0);
  });

  it('says why a connection that is not served is not checked, which is not no findings', async () => {
    const { handle } = host((held) => {
      held.covers({ unread: 'unavailable' });
    });

    const { answer } = await reading(handle);

    expect(answer()).toEqual({ state: 'ready', checked: false, why: 'unavailable', findings: [] });
  });

  it.each<[string, string, Prepare]>([
    [
      'checks are off for the connection',
      'off',
      (held) => {
        held.covers({ off: true, unread: 'waiting' });
      },
    ],
    [
      'every check of the type is turned off',
      'turned-off',
      (held) => {
        held.runsChecks([{ id: 'fixture/check', enabled: false }]);
        held.covers({ turnedOff: [TYPE] });
      },
    ],
    [
      'the type was refused',
      'denied',
      (held) => {
        held.covers({ types: [{ type: TYPE, reason: 'denied' }] });
      },
    ],
    [
      'no check of the plugin targets the type',
      'no-check',
      (held) => {
        held.runsChecks([{ id: 'fixture/check', type: 'group::v1::Gadget' }]);
      },
    ],
    [
      'only a check of another plugin targets the type',
      'no-check',
      (held) => {
        held.runsChecks([{ id: 'fixture/check', type: 'group::v1::Gadget' }]);
        held.covers({ types: [{ type: TYPE, reason: 'not-followed' }] });
      },
    ],
    [
      "the only check of the type is another provider's",
      'no-check',
      (held) => {
        held.runsChecks([{ id: 'fixture/check', refusals: ['provider'] }]);
      },
    ],
    [
      'no check has judged the type yet',
      'not-yet',
      (held) => {
        held.covers({});
      },
    ],
    [
      'the first pass of a check over the type has not ended',
      'not-yet',
      (held) => {
        held.covers({ rows: [judged({ cleared: 0, first: true })] });
      },
    ],
    [
      'no check could judge the object',
      'could-not-judge',
      (held) => {
        held.covers({ rows: [judged({ cleared: 0, unknown: { missing: 1 } })] });
      },
    ],
    [
      'the values a person set for the only check are refused',
      'could-not-judge',
      (held) => {
        held.runsChecks([{ id: 'fixture/check', refusals: ['params'] }]);
        held.covers({});
      },
    ],
  ])('where %s it is not checked: %s', async (_, reason, prepare) => {
    const { handle } = host(prepare);

    const { answer } = await reading(handle);

    expect(why(answer())).toBe(reason);
    expect(found(answer())).toEqual([]);
  });

  // The host answers agents by the same rules (check_coverage.go), and its test and the section's read the same cases.
  // A case with a check that did not run is of another plugin's check, which a plugin's page is not told of.
  it.each(CASES.filter((one) => !('notRun' in one.coverage)))(
    'decides as the host does: $name',
    async ({
      type,
      coverage: { reads = [], rows = [], ...coverage },
      found: judgedByFinding = [],
      gap,
      unjudged: missed = 0,
    }) => {
      const at = { ...address, type };
      // The checks of the plugin: those of the rows of the type, else one for each type that the checks read, which has had its turn.
      const ofType = rows.filter((each) => each.type === type);
      const checks = reads.flatMap((pattern) =>
        ofType.length > 0
          ? ofType.map((each) => ({ id: each.check, type: pattern }))
          : [{ id: 'p/reads', type: pattern }],
      );
      const { handle } = host(
        (held) => {
          held.runsChecks(checks);
          held.covers({
            ...coverage,
            rows: (ofType.length > 0 ? rows : [{ type, check: 'p/reads', cleared: 1 }]).map(
              (each) => judged({ cleared: 0, ...each }),
            ),
          });
        },
        judgedByFinding.map((check) =>
          row({
            key: `f:${check}`,
            labels: { check, type },
            subject: {
              kind: 'resource',
              plugin: 'alpha',
              connection: 'c-1',
              reference: { address: at },
            },
          }),
        ),
      );

      const { answer } = await reading(handle, {
        pluginID: 'alpha',
        route: { connection: 'c-1' },
        reference: { address: at },
      });

      const unable = gap === undefined && checks.length > 0 && missed >= checks.length;
      expect(why(answer())).toBe(gap ?? (unable ? 'could-not-judge' : undefined));
      if (gap === undefined && !unable) {
        expect(answer()).toMatchObject({ checked: true, couldNotJudge: missed });
      }
    },
  );

  it('counts a check of every type that is stopped, or that skips the type, as one that could not judge', async () => {
    const widgets: ReadonlyArray<Partial<Check>> = [
      { id: 'fixture/check' },
      { id: 'fixture/stopped', type: '*' },
      { id: 'fixture/skips', type: '*' },
    ];
    const { handle } = host((held) => {
      held.runsChecks(widgets);
      held.covers({
        rows: [judged()],
        quarantines: [
          { check: 'fixture/stopped', cause: 'over-budget', at: '2026-12-01T10:00:00Z' },
        ],
        skipped: [{ type: TYPE, checks: ['fixture/skips'] }],
      });
    });

    const { answer } = await reading(handle);

    expect(answer()).toEqual({ state: 'ready', checked: true, couldNotJudge: 2, findings: [] });
  });

  it('follows a finding that appears and clears while the page is shown', async () => {
    const { findings, handle } = host();
    const { answer } = await reading(handle);
    expect(found(answer())).toEqual([]);

    findings.ofResources([row()]);
    await settle();
    expect(found(answer())).toHaveLength(1);

    findings.ofResources([]);
    await settle();
    expect(answer()).toEqual({ state: 'ready', checked: true, couldNotJudge: 0, findings: [] });
  });

  it('keeps nothing of a read that failed, so that what ended is not still shown', async () => {
    const { findings, handle } = host(undefined, [row()]);
    const { answer } = await reading(handle);

    findings.failsSubject();
    findings.changed();
    await settle();

    expect(answer()).toEqual({ state: 'unavailable' });
  });

  it('reads an object once for however many hooks read it, and leaves nothing when they are gone', async () => {
    const { findings, handle } = host(undefined, [row()]);

    const { view, said } = await reading(handle, target(), 3);

    expect(said.map((answer) => found(answer)?.length)).toEqual([1, 1, 1]);
    expect(findings.subjects).toHaveLength(1);

    view.unmount();
    expect(findings.listeners.size).toBe(0);
    findings.changed();
    await settle();
    expect(findings.subjects).toHaveLength(1);

    // A page that comes back reads anew, and shows nothing it held before.
    findings.ofResourcesQuietly([]);
    const again = await reading(handle);
    expect(found(again.answer())).toEqual([]);
    expect(findings.subjects).toHaveLength(2);
  });

  it('reads the coverage and the checks of a connection once for all its objects, and asks for no document', async () => {
    const { findings, handle } = host();
    const other: GraphResourceTarget = {
      pluginID: 'alpha',
      route: { connection: 'c-1' },
      reference: { address: { ...address, id: 'w-2' } },
    };
    function Reads({ of }: { readonly of: GraphResourceTarget }) {
      useFindings(handle, of);
      return null;
    }

    render(
      <>
        <Reads of={target()} />
        <Reads of={other} />
      </>,
    );
    await settle();

    expect(findings.subjects).toHaveLength(2);
    expect(findings.coverageReads).toHaveLength(1);
    expect(findings.checkReads.map((asked) => JSON.parse(asked) as unknown)).toEqual([
      { plugin: 'alpha', connection: 'c-1', withoutDocs: true },
    ]);

    findings.changed();
    await settle();

    expect(findings.subjects).toHaveLength(4);
    expect(findings.coverageReads).toHaveLength(2);
    expect(findings.checkReads).toHaveLength(2);
  });

  it('answers what changed while the read of the connection was out', async () => {
    let release = (): void => undefined;
    const { findings, handle } = host((held) => {
      release = held.waitsCoverage();
    });
    const { answer } = await reading(handle);

    findings.covers({ off: true });
    findings.changed();
    await act(async () => {
      release();
    });
    await settle();

    expect(why(answer())).toBe('off');
  });

  it('is unavailable on a host that gives the page no handle, and loading while the page names no resource', async () => {
    const said: FindingsV1[] = [];
    const { handle } = host();
    function Reads() {
      said[0] = useFindings(undefined, target());
      said[1] = useFindings(handle, undefined);
      return null;
    }

    render(<Reads />);
    await settle();

    expect(said).toEqual([{ state: 'unavailable' }, { state: 'loading' }]);
  });
});
