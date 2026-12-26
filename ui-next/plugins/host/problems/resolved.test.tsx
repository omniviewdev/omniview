import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { MenuHost } from '@omniviewdev/kit';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Resolved, Row } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import type { OpenSubject } from '../../../shell/panel/subject';
import type { PluginSource } from '../contributions';
import { HomeContent } from '../homePage';
import ProblemsTool from './ProblemsTool';
import { createResolved } from './resolved';
import { createHostProblems } from './store';
import { fakeProblemsService } from './testing';

// What resolved, as a person sees it: the group under the open problems, and the card of Home. The host's service is a fake that says what resolved.

Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 600 : 0;
} });
Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 1117 : 0;
} });

/** The source of axe-core, from the kit package that depends on it (the root has none), run in the test's own window. */
const AXE = readFileSync(createRequire(path.join(path.dirname(fileURLToPath(import.meta.url)), '../../../../packages/kit/package.json')).resolve('axe-core/axe.min.js'), 'utf8');

type Axe = { readonly run: (context: Element, options: Record<string, unknown>) => Promise<{ readonly violations: ReadonlyArray<{ readonly id: string }> }> };

async function violationsOf(element: Element): Promise<string[]> {
  if (!('axe' in window)) {
    new Function(AXE).call(window);
  }

  const axe = Reflect.get(window, 'axe') as Axe;
  const { violations } = await axe.run(element, { rules: { 'color-contrast': { enabled: false } } });
  return violations.map((one) => one.id);
}

afterEach(cleanup);

/** A time of today, so that it is said by its clock alone. */
const at = (hours: number, minutes: number): string => {
  const day = new Date();
  day.setHours(hours, minutes, 0, 0);
  return day.toISOString();
};

const row = (id: string, over: Partial<Row> = {}): Row => ({
  id, source: 'alerts', key: id, severity: 'error', label: `Label ${id}`, title: `The sentence of ${id}.`, sourceName: 'alpha', targetName: `item ${id}`,
  subject: { kind: 'plugin', plugin: 'alpha' }, firstSeen: at(2, 14), lastSeen: at(2, 14), count: 1, state: '', ...over,
});

const resolved = (id: string, over: Partial<Resolved> = {}): Resolved => ({ row: row(id), at: at(2, 31), times: 1, ...over });

const gaps = [{ plugin: 'alpha', connection: 'c-1', gaps: [{ from: at(3, 0), to: at(5, 0), why: 'asleep' }, { from: at(6, 0), to: at(8, 0), why: 'asleep' }] }];

function world() {
  const service = fakeProblemsService();
  const host = createHostProblems(service.api, (plugin) => plugin, (_plugin, connection) => (connection === 'c-1' ? 'staging' : undefined));
  host.attach();
  return { service, host, list: createResolved(host), open: vi.fn<OpenSubject>() };
}

describe('what resolved, in the Problems tool', () => {
  it('is a group under the open ones, closed at first, whose rows open as theirs do', async () => {
    const user = userEvent.setup();
    const { service, host, list, open } = world();
    service.resolves({ rows: [resolved('a', { times: 3 }), resolved('b', { after: at(2, 0), at: at(6, 40) })], gaps });
    const { container } = render(
      <MenuHost>
        <ProblemsTool problems={host} open={open} resolved={list} />
      </MenuHost>,
    );

    const head = (await screen.findByText('Resolved')).closest('tr')!;
    expect(head.getAttribute('aria-expanded')).toBe('false');
    expect(screen.queryByText('Label a (02:14 \u2013 02:31 \u00b7 3 times)')).toBeNull();
    await user.click(within(head as HTMLElement).getByText('Resolved'));
    const table = within(screen.getByRole('treegrid', { name: 'Problems' }));
    expect(table.getByText('Label a (02:14 \u2013 02:31 \u00b7 3 times)')).toBeDefined();
    expect(table.getByText('Label b (by 06:40)')).toBeDefined();
    await user.click(table.getByRole('button', { name: 'Open item a' }));
    expect(open).toHaveBeenCalledWith({ kind: 'plugin', plugin: 'alpha' }, expect.anything());

    expect(screen.getByText('Not seen 2 times \u00b7 4 h')).toBeDefined();
    await user.click(screen.getByText('staging'));
    expect(screen.getByText('03:00 \u2013 05:00')).toBeDefined();
    expect(await violationsOf(container)).toEqual([]);
  });

  it('is not drawn where nothing resolved and everything was read', async () => {
    const { host, list, open } = world();
    render(
      <MenuHost>
        <ProblemsTool problems={host} open={open} resolved={list} />
      </MenuHost>,
    );
    await screen.findByText(/No problems/);
    expect(screen.queryByText('Resolved')).toBeNull();
  });

  it.each([2, 200])('lists the group after the last of %i open ones, which keep their room in a low panel', async (open_) => {
    const { service, host, list, open } = world();
    service.holds(Array.from({ length: open_ }, (_, index) => row(`o${String(index).padStart(3, '0')}`, { state: 'open' })));
    service.resolves({ rows: [resolved('a')] });
    render(
      <MenuHost>
        <ProblemsTool problems={host} open={open} resolved={list} />
      </MenuHost>,
    );

    // The first of the open ones is what is seen first, whatever resolved.
    await screen.findByText('Label o000');
    const table = screen.getByRole('treegrid', { name: 'Problems' });
    expect(table.getAttribute('aria-rowcount')).toBe(String(open_ + 2));
    // The one scroll of the table ends on the group.
    const region = screen.getByRole('region', { name: 'Problems' });
    region.scrollTop = 24 * (open_ + 2);
    fireEvent.scroll(region);
    expect((await within(table).findByText('Resolved')).closest('tr')!.getAttribute('aria-rowindex')).toBe(String(open_ + 2));
  });
});

const PLUGINS: PluginSource = { subscribe: () => () => undefined, getSnapshot: () => NONE };
const NONE: ReturnType<PluginSource['getSnapshot']> = [];

describe('what resolved, on Home', () => {
  const draw = () => {
    const { service, list, open } = world();
    const showAll = vi.fn();
    const view = render(
      <MenuHost>
        <HomeContent plugins={PLUGINS} connections={undefined} empty={false} onOpenPlugin={vi.fn()} problems={{ resolved: list, open, showAll }} />
      </MenuHost>,
    );
    return { service, open, showAll, view };
  };

  const card = async () => screen.findByRole('region', { name: 'Resolved' });

  it('lists the latest five, says since when, and leads to all of them', async () => {
    const user = userEvent.setup();
    const { service, open, showAll, view } = draw();
    expect(screen.queryByRole('region', { name: 'Resolved' })).toBeNull();
    service.resolves({ rows: ['a', 'b', 'c', 'd', 'e', 'f', 'g'].map((id) => resolved(id)), since: at(1, 4) });

    const region = within(await card());
    expect(region.getByRole('heading').textContent).toContain('Resolved');
    expect((await card()).textContent).toContain('since 01:04');
    expect((await card()).textContent).not.toContain('Not seen');
    expect(region.getAllByRole('listitem')).toHaveLength(5);
    await user.click(region.getByRole('button', { name: /Label a/ }));
    expect(open).toHaveBeenCalledWith({ kind: 'plugin', plugin: 'alpha' }, undefined);
    await user.click(region.getByRole('button', { name: 'Show all' }));
    expect(showAll).toHaveBeenCalledOnce();
    expect(await violationsOf(view.container)).toEqual([]);
  });

  it('says that there are gaps, and with nothing resolved says only them', async () => {
    const { service } = draw();
    service.resolves({ rows: [resolved('a')], gaps });
    expect((await card()).textContent).toContain('Not seen 4 h');
    expect((await card()).textContent).toMatch(/since .*18:04/);
    service.resolves({ rows: [], total: 0, gaps });
    await vi.waitFor(async () => {
      expect((await card()).textContent).toContain('Not seen 2 times');
      expect((await card()).textContent).toContain('Not seen 4 h');
    });
    expect((await card()).textContent).not.toMatch(/all (fine|clear|good)/i);
    expect(within(await card()).queryByRole('button', { name: 'Show all' })).toBeNull();
  });
});
