import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { addressKey } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { CoverageRow } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import type { Row } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import { CoveredChecks } from '../../../page/coveredChecks';
import { LateSections } from '../../../page/lateSections';
import type { OpenSubject } from '../../../shell/panel/subject';
import { createHostProblems } from '../problems/store';
import { fakeProblemsService } from '../problems/testing';
// The section is a chunk of its own. Loaded here, its first load is not part of the first test's time.
import './FindingsSection';
import { FindingsSlot, type FindingsSubject } from './FindingsSlot';
import { fakeFindingService } from './testing';

// The findings of the object a detail page shows, over a host that holds what the test says. jsdom lays nothing out, so the table's region gets the size a browser would give it.

Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 800 : 0;
  },
});
HTMLDialogElement.prototype.showModal = function showModal(this: HTMLDialogElement) {
  this.open = true;
};

/** The source of axe-core, from the kit package that depends on it (the root has none). */
const AXE = readFileSync(
  createRequire(
    path.join(
      path.dirname(fileURLToPath(import.meta.url)),
      '../../../../packages/kit/package.json',
    ),
  ).resolve('axe-core/axe.min.js'),
  'utf8',
);

type Axe = {
  readonly run: (
    context: Element,
    options: Record<string, unknown>,
  ) => Promise<{ readonly violations: ReadonlyArray<{ readonly id: string }> }>;
};

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['requestAnimationFrame', 'cancelAnimationFrame'] });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const address = {
  provider: 'p',
  authority: 'a-1',
  type: 'group::v1::Widget',
  id: 'w-1',
  scope: [{ dimension: 'area', value: 'north' }],
};
const SUBJECT: FindingsSubject = { plugin: 'alpha', connection: 'c-1', address };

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
  firstSeen: '',
  lastSeen: '',
  count: 3,
  state: 'open',
  ...over,
});

/** The lazy section is fetched after two frames; its first read then answers. */
async function settle() {
  await act(async () => {
    vi.advanceTimersToNextFrame();
    vi.advanceTimersToNextFrame();
  });
  await act(async () => {
    await vi.dynamicImportSettled();
  });
  await act(async () => Promise.resolve());
}

async function mount(
  rows: Row[] = [],
  prepare: (findings: ReturnType<typeof fakeFindingService>) => void = () => undefined,
  subject = SUBJECT,
  covered: ReadonlySet<string> = new Set(),
) {
  const findings = fakeFindingService();
  findings.ofResources(rows);
  prepare(findings);
  const service = fakeProblemsService(findings);
  const problems = createHostProblems(
    service.api,
    (plugin) => (plugin === 'alpha' ? 'Alpha Cloud' : plugin),
    () => undefined,
  );
  problems.attach();
  const open = vi.fn<OpenSubject>();
  const showProblems = vi.fn<() => void>();
  const page = (of: FindingsSubject) => (
    <main data-shell-focus="" tabIndex={-1}>
      <p>the page</p>
      <CoveredChecks value={covered}>
        <FindingsSlot host={problems} subject={of} open={open} showProblems={showProblems} />
      </CoveredChecks>
    </main>
  );
  const view = render(page(subject));
  await settle();
  return {
    view,
    findings,
    service,
    open,
    showProblems,
    /** The same page shows another object. */
    shows: async (next: FindingsSubject) => {
      view.rerender(page(next));
      await settle();
    },
  };
}

const section = () => document.querySelector<HTMLElement>('[data-detail-section="host/findings"]');

describe('the findings of the object on a detail page', () => {
  it('lists the open findings of this object, asked by its address key on its own connection', async () => {
    const { findings } = await mount([
      row(),
      row({ id: 'r-2', key: 'f:f-2', label: 'Late, and not confirmed', stale: true }),
      row({ id: 'r-3', key: 'f:f-3', label: 'Hidden by a rule', state: 'suppressed' }),
      row({ id: 'r-4', key: 'f:f-4', label: 'Snoozed', state: 'snoozed' }),
      row({ id: 'r-5', key: 'f:f-5', label: 'Just cleared', state: 'resolving' }),
      row({ id: 'r-6', source: 'alerts', key: 'alert:1', label: 'An alert' }),
      row({
        id: 'r-7',
        key: 'f:f-7',
        label: 'Of another connection',
        subject: { kind: 'resource', plugin: 'alpha', connection: 'c-2', reference: { address } },
      }),
      row({ id: 'r-8', key: 'types:denied', label: 'What was not checked' }),
      row({ id: 'r-9', source: 'alerts', key: 'f:9', label: 'An alert keyed like a finding' }),
    ]);

    expect(findings.subjects).toEqual([
      { plugin: 'alpha', connection: 'c-1', addressKey: addressKey(address) },
    ]);
    const table = within(section()!).getByRole('grid');
    expect(
      within(table)
        .getAllByRole('row')
        .slice(1)
        .map((one) => one.textContent),
    ).toEqual([
      expect.stringContaining('Widget without replicas'),
      expect.stringContaining('Late, and not confirmed (not confirmed)'),
    ]);
  });

  it('draws nothing where the type is covered and nothing is wrong', async () => {
    const { findings } = await mount([], (held) => {
      held.covers({ types: [{ type: 'group::v1::Gadget', reason: 'denied' }] });
    });

    expect(findings.subjects).toHaveLength(1);
    expect(section()).toBeNull();
    expect(screen.getByText('the page')).toBeTruthy();
  });

  it.each([
    [
      'its type was refused',
      { types: [{ type: address.type, reason: 'denied' }] },
      'Not checked: access to its type was refused.',
    ],
    [
      'its type was listed in part',
      { types: [{ type: address.type, reason: 'incomplete' }] },
      'Only partly checked: only part of its type was listed.',
    ],
    [
      'the connection is not read, with no type named',
      { unread: 'unavailable', types: [] },
      'Not checked: what the connection holds is not read (unavailable).',
    ],
    ['checks are off', { off: true }, 'Not checked: checks are turned off for this connection.'],
    [
      'every check of its type is turned off',
      { turnedOff: [address.type] },
      'Not checked: every check of this type is turned off.',
    ],
    [
      'the host says a reason this window does not know',
      { types: [{ type: address.type, reason: 'new-word' }] },
      'Not checked (new-word).',
    ],
  ])('says why it is not clean where %s', async (_, coverage, words) => {
    await mount([], (held) => {
      held.covers(coverage);
    });

    expect(within(section()!).getByRole('status').textContent).toBe(words);
    expect(within(section()!).queryByRole('grid')).toBeNull();
  });

  it('follows the host: a finding that comes is listed, and one that goes leaves with its section', async () => {
    const { findings } = await mount();
    expect(section()).toBeNull();

    await act(async () => {
      findings.ofResources([row()]);
    });
    expect(section()?.textContent).toContain('Widget without replicas');

    await act(async () => {
      findings.ofResources([]);
    });
    expect(section()).toBeNull();
  });

  it('says that the findings could not be read, never that there are none, and reads again on Retry', async () => {
    const { findings } = await mount([row()], (held) => {
      held.failsSubject();
    });

    expect(within(section()!).getByRole('alert').textContent).toContain(
      "Couldn't read the findings of this object",
    );

    await userEvent
      .setup({ advanceTimers: vi.advanceTimersByTime })
      .click(within(section()!).getByRole('button', { name: 'Retry' }));
    expect(findings.subjects).toHaveLength(2);
    expect(section()?.textContent).toContain('Widget without replicas');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('opens the sheet of a finding, which stays when the finding leaves the section', async () => {
    const { findings } = await mount([row()]);

    await userEvent
      .setup({ advanceTimers: vi.advanceTimersByTime })
      .click(
        within(section()!).getByRole('button', {
          name: 'Details of Widget without replicas (w-1)',
        }),
      );
    await act(async () => Promise.resolve());
    const sheet = screen.getByRole('dialog');
    expect(within(sheet).getByText('widget w-1 has no replica.')).toBeTruthy();

    await act(async () => {
      findings.ofResources([]);
    });
    expect(section()).toBeNull();
    expect(screen.getByRole('dialog')).toBe(sheet);
  });

  it('is another section for another object, and for the same object of another connection', async () => {
    const other = { ...address, id: 'w-2' };
    const { findings, shows } = await mount([
      row(),
      row({
        id: 'r-2',
        key: 'f:f-2',
        label: 'Of the second',
        subject: {
          kind: 'resource',
          plugin: 'alpha',
          connection: 'c-1',
          reference: { address: other },
        },
      }),
    ]);

    await shows({ ...SUBJECT, address: other });
    expect(section()?.textContent).toContain('Of the second');
    expect(section()?.textContent).not.toContain('Widget without replicas');

    await shows({ ...SUBJECT, connection: 'c-2' });
    expect(findings.subjects.at(-1)).toEqual({
      plugin: 'alpha',
      connection: 'c-2',
      addressKey: addressKey(address),
    });
    expect(section()).toBeNull();
  });

  it('reads again when the host says that the list of problems changed, and no more once it is gone', async () => {
    const { view, findings, service } = await mount();

    findings.ofResourcesQuietly([row()]);
    await act(async () => {
      service.holds([]);
    });
    expect(section()?.textContent).toContain('Widget without replicas');

    view.unmount();
    const read = findings.subjects.length;
    expect(findings.listeners.size).toBe(0);
    await act(async () => {
      service.holds([]);
      findings.changed();
    });
    expect(findings.subjects).toHaveLength(read);
  });

  it('keeps what it listed when a later read fails, and says that it could not read', async () => {
    const { findings } = await mount([row()]);

    findings.failsSubject();
    await act(async () => {
      findings.changed();
    });

    expect(within(section()!).getByRole('alert')).toBeTruthy();
    expect(section()?.textContent).toContain('Widget without replicas');
  });

  it('takes an answer with nothing in it for a failure, never for a clean object', async () => {
    await mount([], (held) => {
      held.answersNothing();
    });

    expect(within(section()!).getByRole('alert').textContent).toContain(
      "Couldn't read the findings of this object",
    );
  });

  const counts = (over: Partial<CoverageRow>): CoverageRow => ({
    type: address.type,
    check: 'fixture/a',
    cleared: 0,
    unknown: {},
    skipped: 0,
    evidenceErrors: 0,
    quarantined: false,
    refused: [],
    ...over,
  });

  it.each([
    [
      'a check judged nothing of the type',
      [counts({ unknown: { missing: 2 } })],
      '1 check could not judge this resource.',
    ],
    [
      'a check reached no object of it',
      [counts({ skipped: 3 })],
      '1 check could not judge this resource.',
    ],
    [
      'two checks judge nothing of it, one of them refused',
      [
        counts({ unknown: { forbidden: 1 } }),
        counts({ check: 'fixture/b', refused: ['spec.size'] }),
      ],
      '2 checks could not judge this resource.',
    ],
    [
      'a check was stopped after it judged some',
      [counts({ cleared: 2, quarantined: true })],
      '1 check could not judge this resource.',
    ],
  ])('says so in one quiet line, with the way to Problems, where %s', async (_, rows, words) => {
    const { showProblems } = await mount([], (held) => {
      held.covers({ rows });
    });

    expect(within(section()!).queryByRole('status')).toBeNull();
    // The line stands in the heading, on the card's own inset: what is under a heading is for the table, which reaches the edges.
    expect(within(section()!).getByText(words).closest('[data-ov-part="lane"]')).not.toBeNull();
    expect(section()!.querySelector('[data-ov-part="body"]')).toBeNull();
    await userEvent
      .setup({ advanceTimers: vi.advanceTimersByTime })
      .click(within(section()!).getByRole('button', { name: 'Open Problems' }));
    expect(showProblems).toHaveBeenCalledOnce();
  });

  it.each([
    [
      'every check of the type judged what it was given',
      [counts({ cleared: 3 }), counts({ check: 'fixture/b', fired: 1 })],
    ],
    // The counts run since the last full pass: one new object that cannot be judged says nothing of the others.
    [
      'a check cleared some objects and could not judge another',
      [counts({ cleared: 2, unknown: { missing: 1 } })],
    ],
    ['a check fired on some objects and did not reach others', [counts({ fired: 1, skipped: 4 })]],
    [
      'only a check of another type judged nothing',
      [counts({ type: 'group::v1::Gadget', unknown: { missing: 1 } })],
    ],
  ])('draws nothing where %s', async (_, rows) => {
    const { findings } = await mount([], (held) => {
      held.covers({ rows });
    });

    expect(findings.subjects).toHaveLength(1);
    expect(section()).toBeNull();
  });

  it.each(['open', 'suppressed', 'resolving'])(
    'does not say that a check could not judge the object it has a finding on, %s',
    async (state) => {
      // A browser page is not told what fired: the finding is what says that the check judged this object.
      await mount([row({ state, labels: { check: 'fixture/a' } })], (held) => {
        held.covers({ rows: [counts({ unknown: { missing: 1 } })] });
      });

      expect(section()?.textContent ?? '').not.toContain('could not judge');
    },
  );

  it('gives the focus back to the button that was pressed, also where a press does not focus it', async () => {
    await mount([row()]);
    const details = within(section()!).getByRole('button', {
      name: 'Details of Widget without replicas (w-1)',
    });

    fireEvent.click(details);
    await act(async () => Promise.resolve());
    await userEvent
      .setup({ advanceTimers: vi.advanceTimersByTime })
      .click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Close' }));
    await act(async () => Promise.resolve());

    expect(document.activeElement).toBe(details);
  });

  it('gives the focus to the page when the finding cleared while its sheet was open', async () => {
    const { findings } = await mount([row()]);
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    await user.click(
      within(section()!).getByRole('button', { name: 'Details of Widget without replicas (w-1)' }),
    );
    await act(async () => Promise.resolve());

    await act(async () => {
      findings.ofResources([]);
    });
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Close' }));
    await act(async () => Promise.resolve());

    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('main'));
  });

  it('that fails to draw says so in its own card and leaves the page', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    await mount([row({ label: {} as unknown as string })]);

    expect(section()?.textContent).toContain('Findings failed to display.');
    expect(screen.getByText('the page')).toBeTruthy();
  });

  it('has nothing that axe reports', async () => {
    await mount([row()], (held) => {
      held.covers({ types: [{ type: address.type, reason: 'incomplete' }] });
    });
    vi.useRealTimers();
    new Function(AXE).call(window);

    const { violations } = await (Reflect.get(window, 'axe') as Axe).run(section()!, {
      rules: { 'color-contrast': { enabled: false } },
    });

    expect(violations.map((one) => one.id)).toEqual([]);
  });

  it('leaves out the findings a section of the page already says, and with them the card when nothing else is wrong', async () => {
    const rows = [
      row({ labels: { check: 'alpha/replicas' } }),
      row({ id: 'r-2', key: 'f:f-2', label: 'Widget is old', labels: { check: 'alpha/age' } }),
    ];
    const covered = new Set(['alpha/replicas']);
    const { view } = await mount(rows, undefined, SUBJECT, covered);

    expect(screen.queryByText('Widget without replicas')).toBeNull();
    expect(screen.getByText('Widget is old')).not.toBeNull();
    view.unmount();

    await mount(rows.slice(0, 1), undefined, SUBJECT, covered);
    expect(screen.queryByRole('heading', { name: /Findings/ })).toBeNull();
  });

  it("lets a section say only the findings of its own plugin's checks: another's and a person's own stay", async () => {
    const rows = [
      row({ labels: { check: 'beta/replicas' } }),
      row({ id: 'r-2', key: 'f:f-2', label: 'Widget is old', labels: { check: 'user/age' } }),
    ];
    await mount(rows, undefined, SUBJECT, new Set(['beta/replicas', 'user/age']));

    expect(screen.getByText('Widget without replicas')).not.toBeNull();
    expect(screen.getByText('Widget is old')).not.toBeNull();
  });
});

describe('what stands under the findings', () => {
  it.each([
    ['there is something to say', [row()]],
    ['there is nothing to say', []],
  ])('is shown once the section has its first read, where %s', async (_, rows) => {
    const findings = fakeFindingService();
    findings.ofResources(rows);
    const problems = createHostProblems(
      fakeProblemsService(findings).api,
      (plugin) => plugin,
      () => undefined,
    );
    problems.attach();
    render(
      <LateSections>
        <FindingsSlot
          host={problems}
          subject={SUBJECT}
          open={vi.fn<OpenSubject>()}
          showProblems={() => undefined}
        />
        <div data-late="">
          <p>under them</p>
        </div>
      </LateSections>,
    );
    expect(screen.getByText('under them').closest('[data-waiting] [data-late]')).not.toBeNull();
    await settle();
    expect(screen.getByText('under them').closest('[data-waiting] [data-late]')).toBeNull();
  });
});
