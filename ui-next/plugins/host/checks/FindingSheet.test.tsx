import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { MenuHost } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Row } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import type { OpenSubject } from '../../../shell/panel/subject';
import ProblemsTool from '../problems/ProblemsTool';
import { createHostProblems } from '../problems/store';
import { fakeProblemsService } from '../problems/testing';
import { explanationOf, fakeFindingService, hostError } from './testing';

// The sheet of one finding, through the Problems tool that opens it, over a host that holds what the test says. jsdom lays nothing out, so the table's region gets the size a browser would give it.

Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 600 : 0;
} });
Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 1117 : 0;
} });

/** The source of axe-core, from the kit package that depends on it (the root has none), run in the test's own window. */
const AXE = readFileSync(createRequire(path.join(path.dirname(fileURLToPath(import.meta.url)), '../../../../packages/kit/package.json')).resolve('axe-core/axe.min.js'), 'utf8');

type Axe = { readonly run: (context: Element, options: Record<string, unknown>) => Promise<{ readonly violations: ReadonlyArray<{ readonly id: string }> }> };

/** The ids of the rules of axe-core that `element` breaks. The colours are the probe's: jsdom paints nothing. */
async function violationsOf(element: Element): Promise<string[]> {
  if (!('axe' in window)) {
    new Function(AXE).call(window);
  }

  // What axe-core puts on the window, which has no type of its own here.
  const axe = Reflect.get(window, 'axe') as Axe;
  const { violations } = await axe.run(element, { rules: { 'color-contrast': { enabled: false } } });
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

const address = { provider: 'p', type: 'group::v1::Widget', id: 'w-1', scope: [{ dimension: 'area', value: 'north' }] };

const row = (over: Partial<Row> = {}): Row => ({
  id: 'r-1', source: 'checks', key: 'f:f-1', severity: 'error', label: 'Widget without replicas', title: 'widget w-1 has no replica.', sourceName: 'alpha', targetName: 'w-1',
  subject: { kind: 'resource', plugin: 'alpha', connection: 'c-1', reference: { address } }, firstSeen: '', lastSeen: '', count: 3, state: 'open', ...over,
});

const OTHER = row({ id: 'r-2', key: 'f:f-2', label: 'Gadget is late', title: 'gadget g-1 is late.', targetName: 'g-1' });

function mount(rows: Row[] = [row()], findings = fakeFindingService()) {
  const service = fakeProblemsService(findings);
  const problems = createHostProblems(service.api, (plugin) => (plugin === 'alpha' ? 'Alpha Cloud' : plugin));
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

const detailsButton = async (label = 'Widget without replicas', target = 'w-1') => screen.findByRole('button', { name: `Details of ${label} (${target})` });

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
  it('opens from the row\'s details button, asks the host by the finding\'s id, and gives the focus back to the button on Escape', async () => {
    const { user, findings } = mount();
    const opener = await detailsButton();

    await openSheet(user);

    expect(findings.asked.map((one) => JSON.parse(one) as unknown)).toContainEqual({ plugin: 'alpha', connection: 'c-1', id: 'f-1' });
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

    await user.click(screen.getByRole('cell', { name: 'w-1' }));

    expect(await screen.findByRole('dialog')).toBeInTheDocument();
    expect(open).not.toHaveBeenCalled();
  });

  it('opens the resource and closes', async () => {
    const { user, open } = mount();
    await openSheet(user);

    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Open resource' }));

    expect(open).toHaveBeenCalledWith({ kind: 'resource', plugin: 'alpha', connection: 'c-1', address }, expect.anything());
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('gives no details button to a row that is no finding', async () => {
    mount([row({ source: 'connections', key: 'connection', subject: { kind: 'connection', plugin: 'alpha', connection: 'c-1' } })]);

    expect(await screen.findByRole('button', { name: 'Open w-1' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Details of/ })).toBeNull();
  });
});

describe('what the sheet shows', () => {
  it('says the sentence, the severity, the check, the object, the evidence as text and the steps', async () => {
    const { user } = mount([row()], fakeFindingService(explanationOf({
      finding: { declaredSeverity: 'warning' },
      detail: {
        evidence: [
          { name: 'replicas', value: 0 }, { name: 'image', value: '<b>v1</b>' }, { name: 'limit', value: null }, { name: 'ports', value: [80, 443] },
          { name: 'token', value: '[REDACTED]' }, { name: 'age', reason: 'over-budget' },
        ],
        transitions: [{ kind: 'opened', at: '2026-12-01T10:00:00Z' }, { kind: 'updated', at: '2026-12-02T10:00:00Z' }],
      },
    })));
    const sheet = await openSheet(user);

    expect(within(sheet).getByRole('heading', { name: 'Widget without replicas' })).toBeInTheDocument();
    expect(sheet).toHaveTextContent('error, declared warning');
    expect(sheet).toHaveTextContent('reliability');
    expect(sheet).toHaveTextContent('A widget with no replica serves nothing.');
    expect(sheet).toHaveTextContent('group::v1::Widget w-1');
    expect(sheet).toHaveTextContent('area north');
    const values = within(sheet).getByRole('heading', { name: 'Evidence' }).parentElement!;
    expect([...values.querySelectorAll('dt')].map((term) => [term.textContent, term.nextElementSibling?.textContent])).toEqual([
      ['replicas', '0'], ['image', '<b>v1</b>'], ['limit', 'null'], ['ports', '[80,443]'], ['token', '[REDACTED]'], ['age', 'No value: over the limit'],
    ]);
    expect(values.querySelector('b')).toBeNull();
    expect(within(sheet).getByRole('list', { name: 'History' })).toHaveTextContent(/Opened.*Changed/);
  });

  it('draws documentation and evidence that carry markup as inert text, and opens a link only through the host', async () => {
    const hostile = [
      '<script>window.ran = true</script>', '<img src=x onerror="window.ran = true">', '![remote](https://example.test/pixel.png)', '[run](javascript:window.ran=true)',
      '[guide](https://example.test/guide)',
    ].join('\n\n');
    const { user, findings } = mount([row()], fakeFindingService(explanationOf({
      check: { docs: hostile, description: '<img src=y>' },
      detail: { evidence: [{ name: '<i>name</i>', value: '<img src=z onerror="window.ran = true">' }] },
    })));
    const sheet = await openSheet(user);
    const link = await within(sheet).findByRole('link', { name: 'guide' });

    expect(sheet.querySelectorAll('script, img, i, iframe')).toHaveLength(0);
    expect(sheet.querySelector('a[href^="javascript:"]')).toBeNull();
    await user.click(link);
    expect(findings.opened).toEqual(['https://example.test/guide']);
    expect('ran' in window).toBe(false);
  });

  it('says why a finding is hidden, and by what', async () => {
    const findings = fakeFindingService(explanationOf({ finding: { state: 'suppressed', suppressedBy: 's-1' } }));
    findings.suppressed([{ id: 's-1', scope: 'finding', reason: 'accepted-risk', note: 'Agreed on Monday.', author: 'person', created: '2026-12-01T10:00:00Z' }]);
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

describe('each button sends exactly its action\'s input', () => {
  const where = { plugin: 'alpha', connection: 'c-1' };

  it('suppresses this finding', async () => {
    const { user, findings } = mount();
    await openSheet(user);

    await user.click(button('Suppress')!);
    await user.click(button('Suppress')!);

    expect(findings.runs).toEqual([{ action: 'omniview/checks.suppress.v1', input: { ...where, scope: 'finding', finding: 'f-1' } }]);
  });

  it('suppresses a check within a part of the connection, with a reason, a note and an expiry', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: false, now: new Date('2026-12-10T00:00:00Z'), toFake: ['Date'] });
    const { user, findings } = mount();
    const sheet = await openSheet(user);
    await user.click(button('Suppress')!);

    await user.selectOptions(within(sheet).getByRole('combobox', { name: 'What to hide' }), 'This check where area is north');
    await user.selectOptions(within(sheet).getByRole('combobox', { name: 'Reason' }), 'Handled elsewhere');
    await user.type(within(sheet).getByRole('textbox', { name: 'Note' }), 'Ticket 4');
    await user.selectOptions(within(sheet).getByRole('combobox', { name: 'Ends' }), 'In 7 days');
    await user.click(button('Suppress')!);

    expect(findings.runs).toEqual([{ action: 'omniview/checks.suppress.v1', input: { ...where, scope: 'check-in', finding: 'f-1', dimension: 'area', reason: 'handled-elsewhere', note: 'Ticket 4', expires: '2026-12-17T00:00:00.000Z' } }]);
  });

  it('suppresses a connection with no finding named', async () => {
    const { user, findings } = mount();
    const sheet = await openSheet(user);
    await user.click(button('Suppress')!);

    await user.selectOptions(within(sheet).getByRole('combobox', { name: 'What to hide' }), 'Every finding on this connection');
    await user.click(button('Suppress')!);

    expect(findings.runs).toEqual([{ action: 'omniview/checks.suppress.v1', input: { ...where, scope: 'connection' } }]);
  });

  it('removes the suppression that hides the finding', async () => {
    const { user, findings } = mount([row()], fakeFindingService(explanationOf({ finding: { state: 'suppressed', suppressedBy: 's-1' } })));
    await openSheet(user);

    await user.click(button('Unsuppress')!);

    expect(findings.runs).toEqual([{ action: 'omniview/checks.unsuppress.v1', input: { ...where, suppression: 's-1' } }]);
  });

  it('snoozes the row until it changes, or until a time', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: false, now: new Date('2026-12-10T00:00:00Z'), toFake: ['Date'] });
    const { user, findings } = mount();
    const sheet = await openSheet(user);

    await user.click(await within(sheet).findByRole('button', { name: 'Snooze' }));
    await user.click(button('Snooze')!);
    await user.click(await within(sheet).findByRole('button', { name: 'Snooze' }));
    await user.selectOptions(within(sheet).getByRole('combobox', { name: 'Ends' }), 'In 1 hour');
    await user.click(button('Snooze')!);

    expect(findings.runs).toEqual([
      { action: 'omniview/problems.snooze.v1', input: { id: 'r-1' } },
      { action: 'omniview/problems.snooze.v1', input: { id: 'r-1', until: '2026-12-10T01:00:00.000Z' } },
    ]);
  });

  it('shows a snoozed row again', async () => {
    const findings = fakeFindingService();
    findings.lists({ state: 'snoozed' });
    const { user } = mount([row()], findings);
    const sheet = await openSheet(user);

    await user.click(await within(sheet).findByRole('button', { name: 'Show again' }));

    expect(findings.runs).toEqual([{ action: 'omniview/problems.snooze.v1', input: { id: 'r-1', clear: true } }]);
    expect(button('Snooze')).toBeNull();
  });

  it('turns the check off', async () => {
    const { user, findings } = mount();
    await openSheet(user);

    await user.click(button('Turn check off')!);

    expect(findings.runs).toEqual([{ action: 'omniview/checks.set_enabled.v1', input: { ...where, check: 'fixture/check', enabled: false } }]);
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

  it('says in the host\'s words why a change was not made', async () => {
    const { user, findings } = mount();
    const sheet = await openSheet(user);
    findings.refuses(hostError('UNAVAILABLE', 'The change was not completed.'));

    await user.click(button('Turn check off')!);

    expect(await within(sheet).findByRole('alert')).toHaveTextContent('The change was not completed.');
    expect(button('Turn check off')).toBeInTheDocument();
  });

  it('reaches every button by keyboard', async () => {
    // The sheet wraps Tab at its ends, which it finds by what has a box: jsdom lays nothing out.
    vi.spyOn(HTMLElement.prototype, 'getClientRects').mockReturnValue([new DOMRect()] as unknown as DOMRectList);
    const { user } = mount();
    const sheet = await openSheet(user);
    await within(sheet).findByRole('button', { name: 'Snooze' });
    const reached = new Set<string>();

    for (let step = 0; step < 12; step += 1) {
      await user.tab();
      expect(sheet.contains(document.activeElement)).toBe(true);
      reached.add((document.activeElement!).getAttribute('aria-label') ?? (document.activeElement!).textContent ?? '');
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
      findings.holds(explanationOf({ finding: { state: 'resolved', resolution: 'cleared', resolvedAt: '2026-12-03T10:00:00Z' } }));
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
      findings.holds(explanationOf({ finding: { staleCause: 'forbidden', staleAt: '2026-12-03T10:00:00Z' } }));
    });

    expect(await within(sheet).findByText(/Not confirmed: reading it is not allowed\./)).toBeInTheDocument();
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
    expect(within(sheet).getByRole('heading', { name: 'Widget without replicas' })).toBeInTheDocument();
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
    expect(await within(sheet).findByText('Couldn\'t read the finding')).toBeInTheDocument();

    findings.holds(explanationOf());
    await user.click(within(sheet).getByRole('button', { name: 'Retry' }));

    expect(await within(sheet).findByText('A widget with no replica serves nothing.')).toBeInTheDocument();
    expect(within(sheet).queryByText('Couldn\'t read the finding')).toBeNull();
  });
});
