import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { MenuHost, timeText } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { heldDrafts } from '../../../shell/core/drafts';
import type { Row } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import type { OpenSubject } from '../../../shell/panel/subject';
import ProblemsTool from '../problems/ProblemsTool';
import { createHostProblems } from '../problems/store';
import { fakeProblemsService } from '../problems/testing';
import { FindingDetail } from './FindingDetail';
import { explanationOf, fakeFindingService, hostError } from './testing';

// The sheet of one finding, through the Problems tool that opens it, over a host that holds what the test says. jsdom lays nothing out, so the table's region gets the size a browser would give it.

Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 1117 : 0;
  },
});

/** The source of axe-core, from the kit package that depends on it (the root has none), run in the test's own window. */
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

/** The ids of the rules of axe-core that `element` breaks. The colours are the probe's: jsdom paints nothing. */
async function violationsOf(element: Element): Promise<string[]> {
  if (!('axe' in window)) {
    new Function(AXE).call(window);
  }

  // What axe-core puts on the window, which has no type of its own here.
  const axe = Reflect.get(window, 'axe') as Axe;
  const { violations } = await axe.run(element, {
    rules: { 'color-contrast': { enabled: false } },
  });
  return violations.map((one) => one.id);
}

// jsdom has no modal dialog.
HTMLDialogElement.prototype.showModal = function showModal(this: HTMLDialogElement) {
  this.open = true;
};

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const address = {
  provider: 'p',
  type: 'group::v1::Widget',
  id: 'w-1',
  scope: [{ dimension: 'area', value: 'north' }],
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
  firstSeen: '',
  lastSeen: '',
  count: 3,
  state: 'open',
  ...over,
});

const OTHER = row({
  id: 'r-2',
  key: 'f:f-2',
  label: 'Gadget is late',
  title: 'gadget g-1 is late.',
  targetName: 'g-1',
});

const hostOf = (
  api: ReturnType<typeof fakeProblemsService>['api'],
  connections: (plugin: string, key: string) => string | undefined = () => undefined,
) =>
  createHostProblems(api, (plugin) => (plugin === 'alpha' ? 'Alpha Cloud' : plugin), connections);

function mount(
  rows: Row[] = [row()],
  findings = fakeFindingService(),
  connections?: (plugin: string, key: string) => string | undefined,
) {
  const service = fakeProblemsService(findings);
  const problems = hostOf(service.api, connections);
  const open = vi.fn<OpenSubject>();
  service.holds(rows);
  problems.attach();
  const view = render(
    <MenuHost>
      <ProblemsTool problems={problems} open={open} />
    </MenuHost>,
  );
  return {
    view,
    problems,
    open,
    findings,
    /** The host's list is now these rows. */
    lists: (next: Row[]) => {
      act(() => {
        service.holds(next);
      });
    },
    user: userEvent.setup(),
  };
}

const detailsButton = async (label = 'Widget without replicas', target = 'w-1') =>
  screen.findByRole('button', { name: `Details of ${label} (${target})` });

/** Opens the sheet of the first finding, and waits until the host has answered. */
async function openSheet(user: UserEvent): Promise<HTMLElement> {
  await user.click(await detailsButton());
  const sheet = await screen.findByRole('dialog');
  await within(sheet).findByRole('heading', { name: 'Evidence' });
  return sheet;
}

/** What the browser does on Escape in a modal dialog: jsdom has no modal, so the event is made here. */
const escape = (): void => {
  fireEvent(screen.getByRole('dialog'), new Event('cancel', { cancelable: true }));
};

const button = (name: string) => within(screen.getByRole('dialog')).queryByRole('button', { name });

describe('opening and closing', () => {
  it("opens from the row's details button, asks the host by the finding's id, and gives the focus back to the button on Escape", async () => {
    const { user, findings } = mount();
    const opener = await detailsButton();

    await openSheet(user);

    expect(findings.asked.map((one) => JSON.parse(one) as unknown)).toContainEqual({
      plugin: 'alpha',
      connection: 'c-1',
      id: 'f-1',
    });
    escape();
    expect(screen.queryByRole('dialog')).toBeNull();
    await waitFor(() => {
      expect(opener).toHaveFocus();
    });
    expect(findings.listeners.size).toBe(0);
  });

  it('opens from the row itself, where the row is a finding, and goes to no page', async () => {
    const { user, open } = mount();
    await detailsButton();

    await user.dblClick(screen.getByRole('cell', { name: 'w-1' }));

    expect(await screen.findByRole('dialog')).toBeInTheDocument();
    expect(open).not.toHaveBeenCalled();
  });

  it('opens the resource and closes', async () => {
    const { user, open } = mount();
    await openSheet(user);

    await user.click(
      within(screen.getByRole('dialog')).getByRole('button', { name: 'Open resource' }),
    );

    expect(open).toHaveBeenCalledWith(
      { kind: 'resource', plugin: 'alpha', connection: 'c-1', address },
      expect.anything(),
    );
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('gives no details button to a row that is no finding', async () => {
    mount([
      row({
        source: 'connections',
        key: 'connection',
        subject: { kind: 'connection', plugin: 'alpha', connection: 'c-1' },
      }),
    ]);

    expect(await screen.findByRole('button', { name: 'Open w-1' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Details of/ })).toBeNull();
  });
});

describe('what the sheet shows', () => {
  it('says the sentence, the severity, the check, the object, the evidence as text and the steps', async () => {
    const { user } = mount(
      [row()],
      fakeFindingService(
        explanationOf({
          finding: { declaredSeverity: 'warning' },
          detail: {
            evidence: [
              { name: 'replicas', value: 0 },
              { name: 'image', value: '<b>v1</b>' },
              { name: 'limit', value: null },
              { name: 'ports', value: [80, 443] },
              { name: 'token', value: '[REDACTED]' },
              { name: 'age', reason: 'over-budget' },
            ],
            transitions: [
              { kind: 'opened', at: '2026-12-01T10:00:00Z' },
              { kind: 'updated', at: '2026-12-02T10:00:00Z' },
            ],
          },
        }),
      ),
    );
    const sheet = await openSheet(user);

    expect(
      within(sheet).getByRole('heading', { name: 'Widget without replicas' }),
    ).toBeInTheDocument();
    expect(sheet).toHaveTextContent('error, declared warning');
    expect(sheet).toHaveTextContent('reliability');
    expect(sheet).toHaveTextContent('A widget with no replica serves nothing.');
    expect(sheet).toHaveTextContent('group::v1::Widget w-1');
    expect(sheet).toHaveTextContent('area north');
    const values = within(sheet).getByRole('heading', { name: 'Evidence' }).parentElement!;
    expect(
      [...values.querySelectorAll('dt')].map((term) => [
        term.textContent,
        term.nextElementSibling?.textContent,
      ]),
    ).toEqual([
      ['replicas', '0'],
      ['image', '<b>v1</b>'],
      ['limit', 'null'],
      ['ports', '[80,443]'],
      ['token', '[REDACTED]'],
      ['age', 'No value: over the limit'],
    ]);
    expect(values.querySelector('b')).toBeNull();
    expect(within(sheet).getByRole('list', { name: 'History' })).toHaveTextContent(
      /Opened.*Changed/,
    );
  });

  it('draws documentation and evidence that carry markup as inert text, and opens a link only through the host', async () => {
    const hostile = [
      '<script>window.ran = true</script>',
      '<img src=x onerror="window.ran = true">',
      '![remote](https://example.test/pixel.png)',
      '[run](javascript:window.ran=true)',
      '[guide](https://example.test/guide)',
    ].join('\n\n');
    const { user, findings } = mount(
      [row()],
      fakeFindingService(
        explanationOf({
          check: { docs: hostile, description: '<img src=y>' },
          detail: {
            evidence: [{ name: '<i>name</i>', value: '<img src=z onerror="window.ran = true">' }],
          },
        }),
      ),
    );
    const sheet = await openSheet(user);
    const link = await within(sheet).findByRole('link', { name: 'guide' });

    expect(sheet.querySelectorAll('script, img, i, iframe')).toHaveLength(0);
    expect(sheet.querySelector('a[href^="javascript:"]')).toBeNull();
    await user.click(link);
    expect(findings.opened).toEqual(['https://example.test/guide']);
    expect('ran' in window).toBe(false);
  });

  it('says why a finding is hidden, and by what', async () => {
    const findings = fakeFindingService(
      explanationOf({ finding: { state: 'suppressed', suppressedBy: 's-1' } }),
    );
    findings.suppressed([
      {
        id: 's-1',
        scope: 'finding',
        reason: 'accepted-risk',
        note: 'Agreed on Monday.',
        author: 'person',
        created: '2026-12-01T10:00:00Z',
      },
    ]);
    const { user } = mount([row({ state: 'suppressed' })], findings);
    const sheet = await openSheet(user);

    expect(await within(sheet).findByText(/Agreed on Monday\./)).toBeInTheDocument();
    expect(sheet).toHaveTextContent('accepted risk');
    expect(button('Suppress')).toBeNull();
  });

  it('has no accessibility violation', async () => {
    const { user } = mount();
    const sheet = await openSheet(user);
    await within(sheet).findByRole('link', { name: 'guide' });

    expect(await violationsOf(sheet)).toEqual([]);
  });
});

describe("each button sends exactly its action's input", () => {
  const where = { plugin: 'alpha', connection: 'c-1' };

  it('suppresses this finding', async () => {
    const { user, findings } = mount();
    await openSheet(user);

    await user.click(button('Suppress')!);
    await user.click(button('Suppress')!);

    expect(findings.runs).toEqual([
      {
        action: 'omniview/checks.suppress.v1',
        input: { ...where, scope: 'finding', finding: 'f-1' },
      },
    ]);
  });

  it('suppresses a check within a part of the connection, with a reason, a note and an expiry', async () => {
    vi.useFakeTimers({
      shouldAdvanceTime: false,
      now: new Date('2026-12-10T00:00:00Z'),
      toFake: ['Date'],
    });
    const { user, findings } = mount();
    const sheet = await openSheet(user);
    await user.click(button('Suppress')!);

    await user.selectOptions(
      within(sheet).getByRole('combobox', { name: 'What to hide' }),
      'This check where area is north',
    );
    await user.selectOptions(
      within(sheet).getByRole('combobox', { name: 'Reason' }),
      'Handled elsewhere',
    );
    await user.type(within(sheet).getByRole('textbox', { name: 'Note' }), 'Ticket 4');
    await user.selectOptions(within(sheet).getByRole('combobox', { name: 'Ends' }), 'In 7 days');
    await user.click(button('Suppress')!);

    expect(findings.runs).toEqual([
      {
        action: 'omniview/checks.suppress.v1',
        input: {
          ...where,
          scope: 'check-in',
          finding: 'f-1',
          dimension: 'area',
          reason: 'handled-elsewhere',
          note: 'Ticket 4',
          expires: '2026-12-17T00:00:00.000Z',
        },
      },
    ]);
  });

  it('holds a note that was typed as a draft of the window, and no choice alone', async () => {
    const { user } = mount();
    const sheet = await openSheet(user);
    const held = () => heldDrafts().map((draft) => draft.title);
    await user.click(button('Suppress')!);
    await user.selectOptions(
      within(sheet).getByRole('combobox', { name: 'Reason' }),
      'Handled elsewhere',
    );
    expect(held()).toEqual([]);
    await user.type(within(sheet).getByRole('textbox', { name: 'Note' }), 'Ticket 4');
    expect(held()).toEqual(['Suppress finding']);
    await user.click(button('Suppress')!);
    await waitFor(() => {
      expect(held()).toEqual([]);
    });
  });

  it('suppresses a connection with no finding named', async () => {
    const { user, findings } = mount();
    const sheet = await openSheet(user);
    await user.click(button('Suppress')!);

    await user.selectOptions(
      within(sheet).getByRole('combobox', { name: 'What to hide' }),
      'Every finding on this connection',
    );
    await user.click(button('Suppress')!);

    expect(findings.runs).toEqual([
      { action: 'omniview/checks.suppress.v1', input: { ...where, scope: 'connection' } },
    ]);
  });

  it('removes the suppression that hides the finding', async () => {
    const { user, findings } = mount(
      [row()],
      fakeFindingService(explanationOf({ finding: { state: 'suppressed', suppressedBy: 's-1' } })),
    );
    await openSheet(user);

    await user.click(button('Unsuppress')!);

    expect(findings.runs).toEqual([
      { action: 'omniview/checks.unsuppress.v1', input: { ...where, suppression: 's-1' } },
    ]);
  });

  it('snoozes the row until it changes, or until a time', async () => {
    vi.useFakeTimers({
      shouldAdvanceTime: false,
      now: new Date('2026-12-10T00:00:00Z'),
      toFake: ['Date'],
    });
    const { user, findings } = mount();
    const sheet = await openSheet(user);

    await user.click(await within(sheet).findByRole('button', { name: 'Snooze' }));
    await user.click(button('Snooze')!);
    await user.click(await within(sheet).findByRole('button', { name: 'Snooze' }));
    await user.selectOptions(within(sheet).getByRole('combobox', { name: 'Ends' }), 'In 1 hour');
    await user.click(button('Snooze')!);

    expect(findings.runs).toEqual([
      { action: 'omniview/problems.snooze.v1', input: { id: 'r-1' } },
      {
        action: 'omniview/problems.snooze.v1',
        input: { id: 'r-1', until: '2026-12-10T01:00:00.000Z' },
      },
    ]);
  });

  it('shows a snoozed row again', async () => {
    const findings = fakeFindingService();
    findings.lists({ state: 'snoozed' });
    const { user } = mount([row()], findings);
    const sheet = await openSheet(user);

    await user.click(await within(sheet).findByRole('button', { name: 'Show again' }));

    expect(findings.runs).toEqual([
      { action: 'omniview/problems.snooze.v1', input: { id: 'r-1', clear: true } },
    ]);
    expect(button('Snooze')).toBeNull();
  });

  it('turns the check off', async () => {
    const { user, findings } = mount();
    await openSheet(user);

    await user.click(button('Turn check off')!);

    expect(findings.runs).toEqual([
      {
        action: 'omniview/checks.set_enabled.v1',
        input: { ...where, check: 'fixture/check', enabled: false },
      },
    ]);
  });

  it('leaves the sheet as it was when the person says no, the form and what was typed with it', async () => {
    const { user, findings } = mount();
    const sheet = await openSheet(user);
    await user.click(button('Suppress')!);
    await user.type(within(sheet).getByRole('textbox', { name: 'Note' }), 'Not yet');
    findings.refuses(hostError('DECLINED', 'The action was declined.'));
    const before = sheet.textContent;

    await user.click(button('Suppress')!);

    expect(findings.runs).toHaveLength(1);
    expect(sheet.textContent).toBe(before);
    expect(within(sheet).getByRole('textbox', { name: 'Note' })).toHaveValue('Not yet');
  });

  it("says in the host's words why a change was not made", async () => {
    const { user, findings } = mount();
    const sheet = await openSheet(user);
    findings.refuses(hostError('UNAVAILABLE', 'The change was not completed.'));

    await user.click(button('Turn check off')!);

    expect(await within(sheet).findByRole('alert')).toHaveTextContent(
      'The change was not completed.',
    );
    expect(button('Turn check off')).toBeInTheDocument();
  });

  it('reaches every button by keyboard', async () => {
    // The sheet wraps Tab at its ends, which it finds by what has a box: jsdom lays nothing out.
    vi.spyOn(HTMLElement.prototype, 'getClientRects').mockReturnValue([
      new DOMRect(),
    ] as unknown as DOMRectList);
    const { user } = mount();
    const sheet = await openSheet(user);
    await within(sheet).findByRole('button', { name: 'Snooze' });
    const reached = new Set<string>();

    for (let step = 0; step < 12; step += 1) {
      await user.tab();
      expect(sheet.contains(document.activeElement)).toBe(true);
      reached.add(
        document.activeElement!.getAttribute('aria-label') ??
          document.activeElement!.textContent ??
          '',
      );
    }

    for (const name of ['Close', 'Open resource', 'Suppress', 'Snooze', 'Turn check off']) {
      expect(reached).toContain(name);
    }
  });

  it('keeps the focus in the sheet when a form is left', async () => {
    const { user } = mount();
    const sheet = await openSheet(user);

    await user.click(button('Suppress')!);
    await user.click(button('Cancel')!);

    expect(sheet.contains(document.activeElement)).toBe(true);
    expect(button('Suppress')).toHaveFocus();
  });
});

describe('a finding that changes while its sheet is open', () => {
  it('says it cleared, offers nothing that changes it, and stays open when its row leaves the list', async () => {
    const { user, findings, lists } = mount([row(), OTHER]);
    const sheet = await openSheet(user);

    lists([OTHER]);
    act(() => {
      findings.holds(
        explanationOf({
          finding: { state: 'resolved', resolution: 'cleared', resolvedAt: '2026-12-03T10:00:00Z' },
        }),
      );
    });

    expect(await within(sheet).findByText('The finding cleared.')).toBeInTheDocument();
    expect(button('Suppress')).toBeNull();
    expect(button('Snooze')).toBeNull();

    escape();

    // The row it was opened from is gone: the focus goes to the row that took its place.
    await waitFor(async () => {
      expect(await detailsButton('Gadget is late', 'g-1')).toHaveFocus();
    });
  });

  it('gives the focus to the search field when no row is left', async () => {
    const { user, findings, lists } = mount();
    await openSheet(user);
    lists([]);
    act(() => {
      findings.holds(explanationOf({ finding: { state: 'resolved', resolution: 'subject-gone' } }));
    });
    expect(await screen.findByText('The object is gone.')).toBeInTheDocument();

    escape();

    await waitFor(() => {
      expect(screen.getByRole('searchbox')).toHaveFocus();
    });
  });

  it('says the severity it has now', async () => {
    const { user, findings } = mount();
    const sheet = await openSheet(user);

    act(() => {
      findings.holds(explanationOf({ finding: { severity: 'fatal', declaredSeverity: 'error' } }));
    });

    await waitFor(() => {
      expect(sheet).toHaveTextContent('fatal, declared error');
    });
  });

  it('says it is not confirmed when it cannot be evaluated', async () => {
    const { user, findings } = mount();
    const sheet = await openSheet(user);

    act(() => {
      findings.holds(
        explanationOf({ finding: { staleCause: 'forbidden', staleAt: '2026-12-03T10:00:00Z' } }),
      );
    });

    expect(
      await within(sheet).findByText(/Not confirmed: reading it is not allowed\./),
    ).toBeInTheDocument();
  });

  it('says its connection is not checked when it drops, keeps what was read and offers no change', async () => {
    const { user, findings, lists } = mount();
    const sheet = await openSheet(user);
    findings.covers({ unread: 'unavailable' });

    lists([]);
    act(() => {
      findings.holds(hostError('NOT_FOUND', 'The finding was not found.'));
    });

    expect(await within(sheet).findByText(/its connection is not checked now/)).toBeInTheDocument();
    expect(within(sheet).getByText('widget w-1 has no replica.')).toBeInTheDocument();
    expect(button('Suppress')).toBeNull();
    expect(button('Turn check off')).toBeNull();
    expect(button('Snooze')).toBeNull();
  });

  it('says the checks of the connection are off', async () => {
    const { user, findings } = mount();
    const sheet = await openSheet(user);
    findings.covers({ off: true });

    act(() => {
      findings.holds(hostError('NOT_FOUND', 'The finding was not found.'));
    });

    expect(await within(sheet).findByText(/checks are turned off/)).toBeInTheDocument();
  });

  it('says the host holds it no more, on a connection that is checked', async () => {
    const { user, findings } = mount();
    const sheet = await openSheet(user);

    act(() => {
      findings.holds(hostError('NOT_FOUND', 'The finding was not found.'));
    });

    expect(await within(sheet).findByText(/no longer holds this finding/)).toBeInTheDocument();
  });

  it('shows what the row said of a finding whose plugin is gone before anything was read', async () => {
    const findings = fakeFindingService(hostError('NOT_FOUND', 'The finding was not found.'));
    findings.covers({ unread: 'unavailable' });
    findings.lists(undefined);
    const { user } = mount([row({ sourceName: 'Alpha Cloud' })], findings);

    await user.click(await detailsButton());

    const sheet = await screen.findByRole('dialog');
    expect(await within(sheet).findByText(/its connection is not checked now/)).toBeInTheDocument();
    expect(within(sheet).getByText('widget w-1 has no replica.')).toBeInTheDocument();
    expect(
      within(sheet).getByRole('heading', { name: 'Widget without replicas' }),
    ).toBeInTheDocument();
    expect(button('Suppress')).toBeNull();
    expect(button('Open resource')).toBeInTheDocument();
  });

  it('offers no switch for a check that is loaded no more', async () => {
    const { user } = mount([row()], fakeFindingService(explanationOf({ check: null })));
    const sheet = await openSheet(user);

    expect(within(sheet).getByText('The check is not loaded now.')).toBeInTheDocument();
    expect(button('Turn check off')).toBeNull();
  });

  it('says a read failed, and reads again when asked', async () => {
    const findings = fakeFindingService(hostError('UNAVAILABLE', 'The window is not ready.'));
    const { user } = mount([row()], findings);
    await user.click(await detailsButton());
    const sheet = await screen.findByRole('dialog');
    expect(await within(sheet).findByText("Couldn't read the finding")).toBeInTheDocument();

    findings.holds(explanationOf());
    await user.click(within(sheet).getByRole('button', { name: 'Retry' }));

    expect(
      await within(sheet).findByText('A widget with no replica serves nothing.'),
    ).toBeInTheDocument();
    expect(within(sheet).queryByText("Couldn't read the finding")).toBeNull();
  });
});

/** The labels and values of a list of the sheet. */
const facts = (sheet: HTMLElement): Array<[string | null, string | null | undefined]> =>
  [...sheet.querySelectorAll('dt')].map((term) => [
    term.textContent,
    term.nextElementSibling?.textContent,
  ]);

const shownAt = (at: string): string => timeText(Date.parse(at));

describe('what is said of the object and its times', () => {
  it('names the connection as the window does, not by its id', async () => {
    const { user } = mount([row()], fakeFindingService(), (plugin, key) =>
      plugin === 'alpha' && key === 'c-1' ? 'north' : undefined,
    );
    const sheet = await openSheet(user);

    expect(facts(sheet)).toContainEqual(['Connection', 'north']);
  });

  it('gives the id of a connection that the window has no name for', async () => {
    const { user } = mount();
    const sheet = await openSheet(user);

    expect(facts(sheet)).toContainEqual(['Connection', 'c-1']);
  });

  it('says when it was first and last seen, how often it opened, and which part of the object', async () => {
    const { user } = mount(
      [row()],
      fakeFindingService(explanationOf({ finding: { part: { kind: 'container', name: 'app' } } })),
    );
    const sheet = await openSheet(user);

    expect(facts(sheet)).toEqual(
      expect.arrayContaining([
        ['First seen', shownAt('2026-12-01T10:00:00Z')],
        ['Last seen', shownAt('2026-12-02T10:00:00Z')],
        ['Times opened', '3'],
        ['Part', 'container app'],
      ]),
    );
  });

  it.each([
    ['incomplete', 'only part of its type was listed'],
    ['unavailable', 'its type could not be read'],
    ['denied', 'access to its type was refused'],
    ['waiting', 'its type is being listed again'],
    ['over-limit', 'the host reads no more types in the background'],
    [undefined, 'its type was listed again, and it has not been checked since'],
  ])(
    'says of a finding that a relist left unconfirmed, with its type %s, that %s',
    async (reason, words) => {
      const findings = fakeFindingService(explanationOf({ finding: { staleCause: 'relist' } }));
      findings.covers({
        types:
          reason === undefined
            ? []
            : [
                { type: 'group::v1::Other', reason: 'denied' },
                { type: 'group::v1::Widget', reason },
              ],
      });
      const { user } = mount([row()], findings);
      const sheet = await openSheet(user);

      expect(
        await within(sheet).findByText(`Not confirmed: ${words}. The last answer stands.`),
      ).toBeInTheDocument();
    },
  );
});

describe('what hides a finding', () => {
  it.each([
    [{ scope: 'finding' }, 'this finding'],
    [{ scope: 'subject' }, 'every finding on this object'],
    [{ scope: 'check', check: 'fixture/check' }, 'this check on this connection'],
    [{ scope: 'check-in', dimension: 'area', value: 'north' }, 'this check where area is north'],
    [{ scope: 'connection' }, 'every finding on this connection'],
  ])('says what the suppression %o covers, and when it ends', async (covers, words) => {
    const findings = fakeFindingService(
      explanationOf({ finding: { state: 'suppressed', suppressedBy: 's-1' } }),
    );
    findings.suppressed([
      { id: 's-1', created: '2026-12-01T10:00:00Z', expires: '2026-12-31T10:00:00Z', ...covers },
    ]);
    const { user } = mount([row()], findings);
    const sheet = await openSheet(user);

    expect(
      await within(sheet).findByText(
        `Hidden by a suppression of ${words}, until ${shownAt('2026-12-31T10:00:00Z')}.`,
      ),
    ).toBeInTheDocument();
  });

  it('says that the problem is snoozed, and follows the list to know it', async () => {
    const { user, findings, lists } = mount();
    const sheet = await openSheet(user);

    findings.lists({ state: 'snoozed' });
    lists([row(), OTHER]);

    expect(await within(sheet).findByText('Snoozed until it changes.')).toBeInTheDocument();
    expect(button('Show again')).toBeInTheDocument();
  });

  it('says until when a snoozed problem is hidden', async () => {
    const { user, findings, lists } = mount();
    const sheet = await openSheet(user);

    findings.lists({ state: 'snoozed', snoozedUntil: '2026-12-31T10:00:00Z' });
    lists([row(), OTHER]);

    expect(
      await within(sheet).findByText(
        `Snoozed until ${timeText(Date.parse('2026-12-31T10:00:00Z'), 'near')}.`,
      ),
    ).toBeInTheDocument();
  });

  it('says with the end of a muted cause how many are hidden with it, and says it once', async () => {
    const { user, findings, lists } = mount();
    const sheet = await openSheet(user);

    findings.lists({ state: 'snoozed', under: 100 });
    lists([row(), OTHER]);

    expect(
      await within(sheet).findByText('Snoozed until it changes, with 100 under it.'),
    ).toBeInTheDocument();
    expect(within(sheet).queryByText('Under it')).toBeNull();
  });
});

describe('one change at a time', () => {
  it('asks for no other change while one is out, and reads again when it is done', async () => {
    const { user, findings } = mount();
    const sheet = await openSheet(user);
    await within(sheet).findByRole('button', { name: 'Snooze' });
    const done = findings.waits();

    await user.click(button('Turn check off')!);
    await user.click(button('Snooze')!);
    await user.click(button('Turn check off')!);

    expect(findings.runs).toHaveLength(1);
    expect(button('Snooze')).toHaveAttribute('aria-disabled', 'true');
    expect(within(sheet).queryByRole('combobox', { name: 'Ends' })).toBeNull();
    findings.holdsQuietly(explanationOf({ check: { enabled: false } }));
    await act(async () => {
      done();
    });

    await waitFor(() => {
      expect(button('Turn check off')).toBeNull();
    });
  });
});

describe('a form and a finding that comes and goes', () => {
  it('forgets the form when the finding it was for clears', async () => {
    const { user, findings } = mount();
    const sheet = await openSheet(user);
    await user.click(button('Suppress')!);
    await user.type(within(sheet).getByRole('textbox', { name: 'Note' }), 'Old');

    act(() => {
      findings.holds(explanationOf({ finding: { state: 'resolved', resolution: 'cleared' } }));
    });
    await within(sheet).findByText('The finding cleared.');
    act(() => {
      findings.holds(explanationOf({ finding: { count: 4 } }));
    });
    await waitFor(() => {
      expect(button('Suppress')).toBeInTheDocument();
    });

    expect(within(sheet).queryByRole('textbox', { name: 'Note' })).toBeNull();
    await user.click(button('Suppress')!);
    expect(within(sheet).getByRole('textbox', { name: 'Note' })).toHaveValue('');
  });

  it('keeps what was read, and not only what the row said, when the finding cannot be read any more', async () => {
    const { user, findings } = mount();
    const sheet = await openSheet(user);

    act(() => {
      findings.holds(hostError('NOT_FOUND', 'The finding was not found.'));
    });
    await within(sheet).findByText(/no longer holds this finding/);

    expect(within(sheet).getByRole('heading', { name: 'Evidence' })).toBeInTheDocument();
    expect(within(sheet).getByText('A widget with no replica serves nothing.')).toBeInTheDocument();
  });
});

describe('the focus after a pointer', () => {
  it("returns to the row's details button after a press that did not focus it, as a Mac browser's", async () => {
    const { user } = mount();
    const opener = await detailsButton();
    act(() => {
      screen.getByRole('searchbox').focus();
    });

    fireEvent.click(opener);
    await within(await screen.findByRole('dialog')).findByRole('heading', { name: 'Evidence' });
    escape();

    await waitFor(() => {
      expect(opener).toHaveFocus();
    });
    await user.tab();
  });

  it("returns to the row's details button after a sheet opened by the row", async () => {
    const { user } = mount();
    const opener = await detailsButton();

    await user.dblClick(screen.getByRole('cell', { name: 'w-1' }));
    await screen.findByRole('dialog');
    escape();

    await waitFor(() => {
      expect(opener).toHaveFocus();
    });
  });
});

describe("a sheet opened by a finding's ids alone", () => {
  function mountById(
    findings = fakeFindingService(),
    finding = { plugin: 'alpha', connection: 'c-1', id: 'f-1' },
  ) {
    const service = fakeProblemsService(findings);
    const problems = hostOf(service.api, () => 'north');
    problems.attach();
    const open = vi.fn<OpenSubject>();
    const close = vi.fn();
    render(<FindingDetail host={problems} finding={finding} open={open} close={close} />);
    return { findings, open, close, user: userEvent.setup() };
  }

  it("says everything the host says, finds the row of the list and offers what a row's sheet offers", async () => {
    const { findings, open, user } = mountById();
    const sheet = await screen.findByRole('dialog', { name: 'Widget without replicas' });

    await user.click(await within(sheet).findByRole('button', { name: 'Snooze' }));
    await user.click(button('Snooze')!);

    expect(findings.searched[0]).toBe(
      'source:checks plugin:"alpha" connection:"c-1" check:"fixture/check"',
    );
    expect(findings.runs).toEqual([
      { action: 'omniview/problems.snooze.v1', input: { id: 'r-1' } },
    ]);
    expect(sheet).toHaveTextContent('Alpha Cloud \u00b7 w-1');
    expect(sheet).toHaveTextContent('widget w-1 has no replica.');
    await user.click(await within(sheet).findByRole('button', { name: 'Open resource' }));
    expect(open).toHaveBeenCalledWith(
      { kind: 'resource', plugin: 'alpha', connection: 'c-1', address },
      expect.anything(),
    );
  });

  it('finds a row that is on a later page, and quotes what it searches by', async () => {
    const findings = fakeFindingService(explanationOf({ finding: { connection: 'c "1' } }));
    findings.lists({ subject: { kind: 'resource', plugin: 'alpha', connection: 'c "1' } });
    findings.listsAfter([[{ id: 'other', source: 'checks', key: 'f:other' }]]);
    mountById(findings, { plugin: 'alpha', connection: 'c "1', id: 'f-1' });

    const sheet = await screen.findByRole('dialog');
    expect(await within(sheet).findByRole('button', { name: 'Snooze' })).toBeInTheDocument();
    expect(findings.searched).toEqual(
      Array(2).fill('source:checks plugin:"alpha" connection:"c \\"1" check:"fixture/check"'),
    );
  });

  // The search ignores the case of what it is asked, and two connections can hold a finding of one id.
  it('takes the row of its own connection alone, not of one whose id differs in case', async () => {
    const findings = fakeFindingService();
    findings.listsAfter([
      [
        {
          id: 'r-other-connection',
          source: 'checks',
          key: 'f:f-1',
          subject: { kind: 'resource', plugin: 'alpha', connection: 'C-1' },
        },
        {
          id: 'r-other-plugin',
          source: 'checks',
          key: 'f:f-1',
          subject: { kind: 'resource', plugin: 'Alpha', connection: 'c-1' },
        },
      ],
    ]);
    const { user } = mountById(findings);
    const sheet = await screen.findByRole('dialog');

    await user.click(await within(sheet).findByRole('button', { name: 'Snooze' }));
    await user.click(button('Snooze')!);

    expect(findings.runs).toEqual([
      { action: 'omniview/problems.snooze.v1', input: { id: 'r-1' } },
    ]);
  });

  it('says only why, when the host holds nothing to show', async () => {
    mountById(fakeFindingService(hostError('NOT_FOUND', 'The finding was not found.')));

    const sheet = await screen.findByRole('dialog', { name: 'Finding' });

    expect(
      await within(sheet).findByText('The host no longer holds this finding.'),
    ).toBeInTheDocument();
    expect(button('Open resource')).toBeNull();
  });
});

describe('a sheet that stays open', () => {
  it('names the connection anew when the window renames it', async () => {
    let name = 'north';
    const { user, problems } = mount([row()], fakeFindingService(), () => name);
    const sheet = await openSheet(user);

    name = 'north, renamed';
    act(() => {
      problems.renamed();
    });

    expect(facts(sheet)).toContainEqual(['Connection', 'north, renamed']);
  });

  it('keeps the focus in it when the button that had it goes', async () => {
    const { user, findings } = mount();
    const sheet = await openSheet(user);
    const disable = button('Turn check off')!;
    act(() => {
      disable.focus();
    });

    act(() => {
      findings.holds(explanationOf({ check: { enabled: false } }));
    });
    await waitFor(() => {
      expect(button('Turn check off')).toBeNull();
    });

    expect(sheet.contains(document.activeElement)).toBe(true);
    expect(document.activeElement).not.toBe(document.body);
  });
});

describe('the causes of a finding', () => {
  it('says what it is because of and how many problems are under it', async () => {
    const { user, findings } = mount();
    findings.lists({
      cause: { id: 'r-9', name: 'node-7', label: 'Node is not ready', reason: 'it runs on it' },
      under: 100,
      group: 'under:r-1',
    });
    const sheet = await openSheet(user);

    expect(within(sheet).getByText('Caused by')).toBeInTheDocument();
    expect(
      within(sheet).getByRole('button', { name: 'node-7 · Node is not ready' }),
    ).toHaveAttribute('data-ov-tip', 'it runs on it');
    expect(within(sheet).getByRole('button', { name: '100' })).toBeInTheDocument();
  });

  it('says that a finding is part of its owner', async () => {
    const { user, findings } = mount();
    findings.lists({ cause: { name: 'web', part: true } });
    const sheet = await openSheet(user);

    expect(within(sheet).getByText('Part of')).toBeInTheDocument();
  });
});

describe('a check of another plugin than the connection’s', () => {
  it('names that plugin', async () => {
    const { user } = mount(
      [row()],
      fakeFindingService(explanationOf({ finding: { by: 'alpha' } })),
    );

    const sheet = await openSheet(user);

    expect(within(sheet).getByText('Check from')).toBeDefined();
    expect(within(sheet).getByText('Alpha Cloud')).toBeDefined();
  });
});
