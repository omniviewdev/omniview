import { useConnectionFindings, type ConnectionFindingsOfV1, type ConnectionFindingsV1, type FindingsHostV1 } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { CoverageRow } from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import type { Row } from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
// The reader is a chunk of its own. Loaded here, its first load is not part of the first test's time.
import './checks/connectionFindings';
import { fakeFindingService, hostError } from './checks/testing';
import { pageFindingsOf } from './findingsHost';
import { createHostProblems } from './problems/store';
import { fakeProblemsService } from './problems/testing';

// `ctx.findings.connection` read with `useConnectionFindings`, over a host that holds what a test says. The plugin is `alpha`; `fixture/check` is one of its checks.

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const TYPE = 'group::v1::Widget';
const address = { provider: 'p', authority: 'a-1', type: TYPE, id: 'w-1', scope: [{ dimension: 'area', value: 'north' }] };
const OF: ConnectionFindingsOfV1 = { connection: 'c-1', scope: { dimension: 'area', values: ['north'] } };

const row = (over: Partial<Row> = {}): Row => ({
  id: 'r-1', source: 'checks', key: 'f:f-1', severity: 'error', label: 'Widget without replicas', title: 'widget w-1 has no replica.', sourceName: 'alpha', targetName: 'w-1',
  subject: { kind: 'resource', plugin: 'alpha', connection: 'c-1', reference: { address } }, labels: { check: 'fixture/check', type: TYPE },
  firstSeen: '2026-12-01T10:00:00Z', lastSeen: '2026-12-02T10:00:00Z', count: 3, state: 'open', ...over,
});

const judged = (over: Partial<CoverageRow> = {}): CoverageRow => ({ type: TYPE, check: 'fixture/check', evaluated: 1, cleared: 1, unknown: {}, skipped: 0, evidenceErrors: 0, quarantined: false, refused: [], ...over });

type Prepare = (findings: ReturnType<typeof fakeFindingService>) => void;

/** A host whose one check of the plugin targets the type and has judged it, and whose list holds these rows. */
function host(prepare: Prepare = () => undefined, rows: Row[] = []) {
  const findings = fakeFindingService();
  findings.runsChecks([{ id: 'fixture/check' }]);
  findings.covers({ rows: [judged()] });
  findings.listsAfter([rows]);
  prepare(findings);
  const service = fakeProblemsService(findings);
  const problems = createHostProblems(service.api, (plugin) => plugin, () => undefined);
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

async function reading(handle: FindingsHostV1 | undefined, of: ConnectionFindingsOfV1 = OF, readers = 1) {
  const said: ConnectionFindingsV1[] = [];
  function Reads({ at }: { readonly at: number }) {
    const answer = useConnectionFindings(handle, of);
    said[at] = answer;
    return null;
  }

  const view = render(<>{Array.from({ length: readers }, (_, at) => <Reads key={at} at={at} />)}</>);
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

    expect(findings.searches).toEqual([{ query: 'is:open severity:>=warning -is:unknown', cursor: '', limit: 200, fold: true, checksOf: { plugin: 'alpha', connection: 'c-1' }, scope: OF.scope }]);
    expect(answer()).toEqual({
      state: 'ready', checked: true, total: 1,
      findings: [{ id: 'f-1', check: 'fixture/check', title: 'Widget without replicas', severity: 'error', sentence: 'widget w-1 has no replica.', name: 'w-1', target: { pluginID: 'alpha', route: { connection: 'c-1' }, reference: { address } }, members: 1, stale: false }],
    });
  });

  it('names a row of several after their owner', async () => {
    const { handle } = host(undefined, [row({ members: 3, group: 'g-1', labels: { check: 'fixture/check', owner: 'web', ownerKind: 'Gadget' } })]);
    const { answer } = await reading(handle);

    expect(ready(answer()).findings).toMatchObject([{ id: 'g-1', name: 'web', members: 3 }]);
  });

  it.each([
    ['a type that may not be listed', { types: [{ type: TYPE, reason: 'denied' }], rows: [] }, 'denied'],
    ['a type whose checks are all turned off', { turnedOff: [TYPE], rows: [] }, 'turned-off'],
    ['a type that no check has judged yet', { rows: [] }, 'not-yet'],
    ['a type whose first pass has not ended', { rows: [judged({ cleared: 0, first: true })] }, 'not-yet'],
    ['a check that was stopped', { rows: [judged({ quarantined: true })] }, 'could-not-judge'],
    ['a check that could not decide for some', { rows: [judged({ unknown: { missing: 1 } })] }, 'undecided'],
  ])('names %s, so that an empty list is not none', async (_, coverage, why) => {
    const { handle } = host((findings) => {
      findings.covers(coverage); 
    });
    const { answer } = await reading(handle);

    expect(answer()).toEqual({ state: 'ready', checked: false, why: undefined, notChecked: [{ type: TYPE, why }], total: 0, findings: [] });
  });

  it.each([
    ['checks are off on the connection', (findings: ReturnType<typeof fakeFindingService>) => {
      findings.covers({ off: true }); 
    }, 'off'],
    ['the connection is not read', (findings: ReturnType<typeof fakeFindingService>) => {
      findings.covers({ unread: 'waiting' }); 
    }, 'waiting'],
    ['the plugin has no check', (findings: ReturnType<typeof fakeFindingService>) => {
      findings.runsChecks([]); 
    }, 'no-check'],
  ])('says that %s', async (_, prepare, why) => {
    const { handle } = host(prepare);
    const { answer } = await reading(handle);

    expect(answer()).toEqual({ state: 'ready', checked: false, why, notChecked: [], total: 0, findings: [] });
  });

  it.each([
    ['every check of the plugin on it is off, while a person’s keeps the type on', { enabled: false }, [{ type: TYPE, why: 'turned-off' }], undefined],
    ['no check of the plugin is for this provider', { refusals: ['provider'] }, [], 'no-check'],
  ])('is not checked where %s', async (_, check, notChecked, why) => {
    const { handle } = host((findings) => {
      findings.runsChecks([{ id: 'fixture/check', ...check }]);
      findings.covers({ rows: [] });
    });
    const { answer } = await reading(handle);

    expect(answer()).toEqual({ state: 'ready', checked: false, why, notChecked, total: 0, findings: [] });
  });

  it('reads once for two readers, again at a change, and no longer when the last has left', async () => {
    const { findings, handle } = host(undefined, [row()]);
    const { view, answer } = await reading(handle, OF, 2);

    expect(answer(1)).toBe(answer(0));
    expect(findings.searches).toHaveLength(1);
    expect(findings.coverageReads).toHaveLength(1);

    await act(async () => {
      findings.changed();
    });
    await settle();
    expect(findings.searches).toHaveLength(2);

    view.unmount();
    await act(async () => {
      findings.changed();
    });
    await settle();
    expect(findings.searches).toHaveLength(2);
    expect(findings.listeners.size).toBe(0);
  });

  it('says nothing of a connection that could not be read, and is unavailable on a host that predates it', async () => {
    const { handle } = host((findings) => {
      findings.api.search = async () => Promise.reject(hostError('INTERNAL', 'no'));
    });
    expect((await reading(handle)).answer()).toEqual({ state: 'unavailable' });

    const { connection, ...older } = handle;
    expect((await reading(older)).answer()).toEqual({ state: 'unavailable' });
    expect((await reading(undefined)).answer()).toEqual({ state: 'unavailable' });
  });
});
