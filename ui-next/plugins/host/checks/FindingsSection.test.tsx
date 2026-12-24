import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { addressKey } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Row } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import type { OpenSubject } from '../../../shell/panel/subject';
import { createHostProblems } from '../problems/store';
import { fakeProblemsService } from '../problems/testing';
import { FindingsSlot, type FindingsSubject } from './FindingsSlot';
import { fakeFindingService } from './testing';

// The findings of the object a detail page shows, over a host that holds what the test says. jsdom lays nothing out, so the table's region gets the size a browser would give it.

Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 600 : 0;
} });
Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 800 : 0;
} });
HTMLDialogElement.prototype.showModal = function showModal(this: HTMLDialogElement) {
  this.open = true;
};

/** The source of axe-core, from the kit package that depends on it (the root has none). */
const AXE = readFileSync(createRequire(path.join(path.dirname(fileURLToPath(import.meta.url)), '../../../../packages/kit/package.json')).resolve('axe-core/axe.min.js'), 'utf8');

type Axe = { readonly run: (context: Element, options: Record<string, unknown>) => Promise<{ readonly violations: ReadonlyArray<{ readonly id: string }> }> };

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['requestAnimationFrame', 'cancelAnimationFrame'] });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const address = { provider: 'p', authority: 'a-1', type: 'group::v1::Widget', id: 'w-1', scope: [{ dimension: 'area', value: 'north' }] };
const SUBJECT: FindingsSubject = { plugin: 'alpha', connection: 'c-1', address };

const row = (over: Partial<Row> = {}): Row => ({
  id: 'r-1', source: 'checks', key: 'f:f-1', severity: 'error', label: 'Widget without replicas', title: 'widget w-1 has no replica.', sourceName: 'alpha', targetName: 'w-1',
  subject: { kind: 'resource', plugin: 'alpha', connection: 'c-1', reference: { address } }, firstSeen: '', lastSeen: '', count: 3, state: 'open', ...over,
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

async function mount(rows: Row[] = [], prepare: (findings: ReturnType<typeof fakeFindingService>) => void = () => undefined, subject = SUBJECT) {
  const findings = fakeFindingService();
  findings.ofResources(rows);
  prepare(findings);
  const service = fakeProblemsService(findings);
  const problems = createHostProblems(service.api, (plugin) => (plugin === 'alpha' ? 'Alpha Cloud' : plugin), () => undefined);
  problems.attach();
  const open = vi.fn<OpenSubject>();
  const view = render(
    <>
      <p>the page</p>
      <FindingsSlot host={problems} subject={subject} open={open} />
    </>,
  );
  await settle();
  return { view, findings, open };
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
      row({ id: 'r-7', key: 'f:f-7', label: 'Of another connection', subject: { kind: 'resource', plugin: 'alpha', connection: 'c-2', reference: { address } } }),
    ]);

    expect(findings.subjects).toEqual([{ plugin: 'alpha', connection: 'c-1', addressKey: addressKey(address) }]);
    const table = within(section()!).getByRole('table');
    expect(within(table).getAllByRole('row').slice(1).map((one) => one.textContent)).toEqual([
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
    ['its type was refused', { types: [{ type: address.type, reason: 'denied' }] }, 'Not checked: access to its type was refused.'],
    ['its type was listed in part', { types: [{ type: address.type, reason: 'incomplete' }] }, 'Only partly checked: only part of its type was listed.'],
    ['the connection is not read, with no type named', { unread: 'unavailable', types: [] }, 'Not checked: what the connection holds is not read (unavailable).'],
    ['checks are off', { off: true }, 'Not checked: checks are turned off for this connection.'],
    ['the host says a reason this window does not know', { types: [{ type: address.type, reason: 'new-word' }] }, 'Not checked (new-word).'],
  ])('says why it is not clean where %s', async (_, coverage, words) => {
    await mount([], (held) => {
      held.covers(coverage);
    });

    expect(within(section()!).getByRole('status').textContent).toBe(words);
    expect(within(section()!).queryByRole('table')).toBeNull();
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

    expect(within(section()!).getByRole('alert').textContent).toContain('Couldn\'t read the findings of this object');

    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(within(section()!).getByRole('button', { name: 'Retry' }));
    expect(findings.subjects).toHaveLength(2);
    expect(section()?.textContent).toContain('Widget without replicas');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('opens the sheet of a finding, which stays when the finding leaves the section', async () => {
    const { findings } = await mount([row()]);

    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(within(section()!).getByRole('button', { name: 'Details of Widget without replicas (w-1)' }));
    await act(async () => Promise.resolve());
    const sheet = screen.getByRole('dialog');
    expect(within(sheet).getByText('widget w-1 has no replica.')).toBeTruthy();

    await act(async () => {
      findings.ofResources([]);
    });
    expect(section()).toBeNull();
    expect(screen.getByRole('dialog')).toBe(sheet);
  });

  it('is another section for another object', async () => {
    const { view, findings } = await mount([row()]);
    const problems = createHostProblems(fakeProblemsService(findings).api, (plugin) => plugin, () => undefined);

    view.rerender(<FindingsSlot host={problems} subject={{ ...SUBJECT, address: { ...address, id: 'w-2' } }} open={() => undefined} />);
    expect(section()).toBeNull();
    await settle();

    expect(findings.subjects.at(-1)?.addressKey).toBe(addressKey({ ...address, id: 'w-2' }));
    expect(section()).toBeNull();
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

    const { violations } = await (Reflect.get(window, 'axe') as Axe).run(section()!, { rules: { 'color-contrast': { enabled: false } } });

    expect(violations.map((one) => one.id)).toEqual([]);
  });
});
