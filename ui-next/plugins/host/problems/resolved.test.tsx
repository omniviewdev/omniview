import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { MenuHost } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Row } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import type { Resolved } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/history/models';
import type { OpenSubject } from '../../../shell/panel/subject';
import type { PluginSource } from '../../loader/pluginSource';
import { HomeContent } from '../home/homePage';
import ProblemsTool from './ProblemsTool';
import { createHostProblems } from './store';
import { createResolved, resolvedOf } from './resolved';
import { fakeProblemsService } from './testing';

// What resolved, as a person sees it: the group under the open problems, and the card of Home. The host's service is a fake that says what resolved.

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

async function violationsOf(element: Element): Promise<string[]> {
  if (!('axe' in window)) {
    new Function(AXE).call(window);
  }

  const axe = Reflect.get(window, 'axe') as Axe;
  const { violations } = await axe.run(element, {
    rules: { 'color-contrast': { enabled: false } },
  });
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
  id,
  source: 'alerts',
  key: id,
  severity: 'error',
  label: `Label ${id}`,
  title: `The sentence of ${id}.`,
  sourceName: 'alpha',
  targetName: `item ${id}`,
  subject: { kind: 'plugin', plugin: 'alpha' },
  firstSeen: at(2, 14),
  lastSeen: at(2, 14),
  count: 1,
  state: '',
  ...over,
});

const resolved = (id: string, over: Partial<Resolved> = {}): Resolved => ({
  row: row(id),
  at: at(2, 31),
  times: 1,
  ...over,
});

const gaps = [
  {
    plugin: 'alpha',
    connection: 'c-1',
    gaps: [
      { from: at(3, 0), to: at(5, 0), why: 'asleep' },
      { from: at(6, 0), to: at(8, 0), why: 'asleep' },
    ],
  },
];

function world() {
  const service = fakeProblemsService();
  const host = createHostProblems(
    service.api,
    (plugin) => plugin,
    (_plugin, connection) => (connection === 'c-1' ? 'staging' : undefined),
  );
  host.attach();
  return { service, host, open: vi.fn<OpenSubject>() };
}

describe('what resolved, in the Problems tool', () => {
  it('is a group under the open ones, closed at first, whose rows open as theirs do', async () => {
    const user = userEvent.setup();
    const { service, host, open } = world();
    service.resolves({
      rows: [resolved('a', { times: 3 }), resolved('b', { after: at(2, 0), at: at(6, 40) })],
      gaps,
    });
    const { container } = render(
      <MenuHost>
        <ProblemsTool problems={host} open={open} />
      </MenuHost>,
    );

    const head = await screen.findByRole('button', { name: /^Resolved/ });
    expect(head.getAttribute('aria-expanded')).toBe('false');
    expect(screen.queryByText('2:14 AM \u2013 2:31 AM')).toBeNull();
    await user.click(head);
    const table = within(screen.getByRole('region', { name: 'Problems' }));
    expect(table.getByText('2:14 AM \u2013 2:31 AM')).toBeDefined();
    expect(table.getByText(/^3 times/)).toBeDefined();
    expect(table.getByText('by 6:40 AM')).toBeDefined();
    await user.click(table.getByRole('button', { name: 'Open item a' }));
    expect(open).toHaveBeenCalledWith({ kind: 'plugin', plugin: 'alpha' }, expect.anything());

    expect(screen.getByText('Not seen 2 times \u00b7 4 h')).toBeDefined();
    await user.click(screen.getByText('staging'));
    expect(screen.getByText('3:00 AM \u2013 5:00 AM')).toBeDefined();
    expect(await violationsOf(container)).toEqual([]);
  });

  it('draws a cause and what resolved with it as one line that says how many, in the tool and on Home', async () => {
    const user = userEvent.setup();
    const { service, host, open } = world();
    service.resolves({
      rows: [
        resolved('a', { row: row('a', { under: 100 }) }),
        resolved('t', {
          row: row('t', { under: 5, thing: { typeName: 'Setting', state: 'missing' } }),
        }),
      ],
    });
    const tool = render(
      <MenuHost>
        <ProblemsTool problems={host} open={open} />
      </MenuHost>,
    );
    await user.click(await screen.findByRole('button', { name: /^Resolved/ }));
    expect(screen.getByText('100 under it')).toBeDefined();
    expect(screen.getByText('5 under it')).toBeDefined();
    // It opens nothing under it: what was under it resolved with it.
    expect(screen.queryByRole('button', { name: /under Label a/ })).toBeNull();
    tool.unmount();

    render(
      <MenuHost>
        <HomeContent
          plugins={PLUGINS}
          connections={undefined}
          empty={false}
          onOpenPlugin={vi.fn()}
          problems={{ host, open, showProblems: vi.fn() }}
        />
      </MenuHost>,
    );
    expect(await screen.findByText(/item a \u00b7 100 under it/)).toBeDefined();
  });

  it('says on a muted cause how many are hidden with it, though nothing opens under it', async () => {
    const { service, host, open } = world();
    service.holds([row('a', { state: 'snoozed', under: 100 }), row('b', { state: 'snoozed' })]);
    render(
      <MenuHost>
        <ProblemsTool problems={host} open={open} />
      </MenuHost>,
    );

    expect(await screen.findByText('100 under it')).toBeDefined();
    expect(screen.queryByRole('button', { name: /under Label a/ })).toBeNull();
  });

  it('keeps the open list as it is without what resolved: no column of connections for those alone', async () => {
    const { service, host, open } = world();
    service.holds([row('o', { state: 'open' })]);
    service.resolves({
      rows: [
        resolved('a', {
          row: row('a', { subject: { kind: 'connection', plugin: 'alpha', connection: 'c-1' } }),
        }),
      ],
    });
    render(
      <MenuHost>
        <ProblemsTool problems={host} open={open} />
      </MenuHost>,
    );
    await screen.findByRole('button', { name: /^Resolved/ });
    expect(screen.queryByRole('columnheader', { name: 'Connection' })).toBeNull();
  });

  it('brings the head of the group into view when all of it is asked for', async () => {
    const { service, host, open } = world();
    service.holds(
      Array.from({ length: 200 }, (_, index) =>
        row(`o${String(index).padStart(3, '0')}`, { state: 'open' }),
      ),
    );
    service.resolves({ rows: [resolved('a')] });
    resolvedOf(host).showAll();
    render(
      <MenuHost>
        <ProblemsTool problems={host} open={open} />
      </MenuHost>,
    );
    await vi.waitFor(() => {
      expect(screen.getByRole('region', { name: 'Problems' }).scrollTop).toBe(200 * 24);
    });
  });

  it('counts a time that two connections were both not seen once, and says each in the tip', async () => {
    const { service, host, open } = world();
    service.resolves({
      rows: [resolved('a')],
      gaps: ['c-1', 'c-2'].map((connection) => ({
        plugin: 'alpha',
        connection,
        gaps: [{ from: at(0, 0), to: at(8, 0), why: 'asleep' }],
      })),
    });
    render(
      <MenuHost>
        <HomeContent
          plugins={PLUGINS}
          connections={undefined}
          empty={false}
          onOpenPlugin={vi.fn()}
          problems={{ host, open, showProblems: vi.fn() }}
        />
      </MenuHost>,
    );
    const unseen = await screen.findByText('Not seen 8 h');
    expect(unseen.closest('[data-ov-tip], [title]')?.getAttribute('data-ov-tip') ?? '').toContain(
      'staging: Not seen 8 h, c-2: Not seen 8 h',
    );
  });

  it('is not drawn where nothing resolved and everything was read', async () => {
    const { host, open } = world();
    render(
      <MenuHost>
        <ProblemsTool problems={host} open={open} />
      </MenuHost>,
    );
    await screen.findByText(/No problems/);
    expect(screen.queryByText('Resolved')).toBeNull();
  });

  it.each([2, 200])(
    'lists the group after the last of %i open ones, which keep their room in a low panel',
    async (open_) => {
      const { service, host, open } = world();
      service.holds(
        Array.from({ length: open_ }, (_, index) =>
          row(`o${String(index).padStart(3, '0')}`, { state: 'open' }),
        ),
      );
      service.resolves({ rows: [resolved('a')] });
      render(
        <MenuHost>
          <ProblemsTool problems={host} open={open} />
        </MenuHost>,
      );

      // The first of the open ones is what is seen first, whatever resolved.
      await screen.findByText('Label o000');
      const table = screen.getByRole('region', { name: 'Problems' });
      await vi.waitFor(() => {
        expect(table.querySelector('[aria-rowcount]')?.getAttribute('aria-rowcount')).toBe(
          String(open_ + 2),
        );
      });
      // The one scroll of the table ends on the group.
      const region = screen.getByRole('region', { name: 'Problems' });
      region.scrollTop = 24 * (open_ + 2);
      fireEvent.scroll(region);
      expect(
        (await within(table).findByText('Resolved')).closest('tr')!.getAttribute('aria-rowindex'),
      ).toBe(String(open_ + 2));
    },
  );
});

const PLUGINS: PluginSource = { subscribe: () => () => undefined, getSnapshot: () => NONE };
const NONE: ReturnType<PluginSource['getSnapshot']> = [];

describe('what resolved, when there is more than a page', () => {
  it('reads the newest alone, says so, and says of a connection that is off since when it is not read', async () => {
    const { service, host } = world();
    const asked = vi.fn(async () => ({
      rows: [resolved('a'), resolved('b')],
      cursor: 'more',
      total: 2000,
      since: at(1, 4),
      revision: 1,
      gaps: [
        { plugin: 'alpha', connection: 'c-1', gaps: [{ from: at(14, 2), why: 'not connected' }] },
      ],
    }));
    const list = createResolved({ ...host, api: { ...service.api, resolved: asked } });
    const stop = list.subscribe(() => undefined);
    await vi.waitFor(() => {
      expect(list.getSnapshot().rows.map((one) => one.label)).toEqual(['Label a', 'Label b']);
    });
    list.toggle('resolved');
    expect(
      list
        .getSnapshot()
        .listed.map((one) => one.label)
        .slice(1, 5),
    ).toEqual(['Label a', 'Label b', 'Newest 2 of 2,000', 'staging']);
    expect(list.getSnapshot().listed[0]?.line?.text).toMatch(/^2,000 /);
    expect(list.getSnapshot().gaps[0]?.summary).toBe('Not seen since 2:02 PM');
    expect(asked).toHaveBeenCalledOnce();
    stop();
  });
});

describe('a time that begins and ends in one minute', () => {
  it('is said once', async () => {
    const { service, host } = world();
    service.resolves({
      rows: [resolved('a', { row: row('a', { firstSeen: at(14, 51) }), at: at(14, 51) })],
    });
    const list = createResolved(host);
    const stop = list.subscribe(() => undefined);
    await vi.waitFor(() => {
      expect(list.getSnapshot().rows[0]?.resolved).toBe('2:51 PM');
    });
    stop();
  });
});

describe('what resolved, on Home', () => {
  const draw = () => {
    const { service, host, open } = world();
    const showAll = vi.fn();
    const view = render(
      <MenuHost>
        <HomeContent
          plugins={PLUGINS}
          connections={undefined}
          empty={false}
          onOpenPlugin={vi.fn()}
          problems={{ host, open, showProblems: showAll }}
        />
      </MenuHost>,
    );
    return { service, open, showAll, view };
  };

  const card = async () => screen.findByRole('region', { name: 'Resolved' });

  it('lists the latest five, says since when, and leads to all of them', async () => {
    const user = userEvent.setup();
    const { service, open, showAll, view } = draw();
    expect(screen.queryByRole('region', { name: 'Resolved' })).toBeNull();
    service.resolves({
      rows: ['a', 'b', 'c', 'd', 'e', 'f', 'g'].map((id) => resolved(id)),
      since: at(1, 4),
    });

    const region = within(await card());
    expect(region.getByRole('heading').textContent).toContain('Resolved');
    expect((await card()).textContent).toContain('since 1:04 AM');
    expect((await card()).textContent).not.toContain('Not seen');
    expect(region.getAllByRole('listitem')).toHaveLength(5);
    await user.click(region.getByRole('button', { name: /Label a/ }));
    expect(open).toHaveBeenCalledWith({ kind: 'plugin', plugin: 'alpha' }, undefined);
    await user.click(region.getByRole('button', { name: 'Show all' }));
    expect(showAll).toHaveBeenCalledOnce();
    expect(await violationsOf(view.container)).toEqual([]);
  });

  it('says that there are gaps beside what resolved, and is not there for gaps alone', async () => {
    const { service } = draw();
    service.resolves({ rows: [], total: 0, gaps });
    await act(
      async () =>
        new Promise((done) => {
          setTimeout(done, 20);
        }),
    );
    expect(screen.queryByRole('region', { name: 'Resolved' })).toBeNull();
    service.resolves({ rows: [resolved('a')], gaps });
    expect((await card()).textContent).toContain('Not seen 4 h');
    service.resolves({ rows: [], total: 0, gaps });
    await vi.waitFor(() => {
      expect(screen.queryByRole('region', { name: 'Resolved' })).toBeNull();
    });
  });
});

describe('what was not read, with nothing resolved', () => {
  it('says a gap alone in one line, without a heading: since when it lasts, or from when to when', async () => {
    const { service, host } = world();
    service.resolves({
      rows: [],
      total: 0,
      gaps: [
        { plugin: 'alpha', connection: 'c-1', gaps: [{ from: at(14, 2), why: 'not connected' }] },
        {
          plugin: 'alpha',
          connection: 'c-2',
          gaps: [{ from: at(16, 20), to: at(16, 50), why: 'asleep' }],
        },
      ],
    });
    const list = createResolved(host);
    const stop = list.subscribe(() => undefined);
    await vi.waitFor(() => {
      expect(list.getSnapshot().listed.map((one) => one.line?.text)).toEqual([
        'Not seen since 2:02 PM',
        'Not seen 4:20 PM \u2013 4:50 PM',
      ]);
    });
    stop();
  });

  it('draws no heading over nothing', async () => {
    const { service, host, open } = world();
    service.resolves({ rows: [], total: 0, gaps });
    const list = createResolved(host);
    const stop = list.subscribe(() => undefined);
    render(
      <MenuHost>
        <ProblemsTool problems={host} open={open} />
      </MenuHost>,
    );
    await vi.waitFor(() => {
      expect(list.getSnapshot().gaps).toHaveLength(1);
    });
    expect(list.getSnapshot().listed.map((one) => one.label)).toEqual(['staging']);
    expect(screen.queryByText('Resolved')).toBeNull();
    service.resolves({ rows: [resolved('a')], gaps });
    expect(await screen.findByRole('button', { name: /^Resolved/ })).toBeDefined();
    stop();
  });
});

describe('what was not read, of many connections', () => {
  const many = Array.from({ length: 17 }, (_, i) => ({
    plugin: 'alpha',
    connection: `n-${String(i)}`,
    gaps: [{ from: at(14, 2), why: 'not connected' }],
  }));

  it('lists five lines, and one that opens the rest', async () => {
    const { service, host } = world();
    service.resolves({ rows: [resolved('a')], gaps: many });
    const list = createResolved(host);
    const stop = list.subscribe(() => undefined);
    await vi.waitFor(() => {
      expect(list.getSnapshot().gaps).toHaveLength(17);
    });
    list.toggle('resolved');
    expect(list.getSnapshot().listed).toHaveLength(1 + 1 + 5 + 1);
    const more = list.getSnapshot().listed.at(-1)!;
    expect(more.label).toBe('and 12 more');
    list.toggle(more.key);
    expect(list.getSnapshot().listed).toHaveLength(1 + 1 + 17 + 1);
    stop();
  });

  it('puts those that still last first, and opens the rest by Enter or Space with the focus kept', async () => {
    const user = userEvent.setup();
    const { service, host, open } = world();
    const ended = many.map((one, i) =>
      i === 16 ? one : { ...one, gaps: [{ from: at(14, 2), to: at(14, 3), why: 'not connected' }] },
    );
    service.resolves({ rows: [resolved('a')], gaps: ended });
    render(
      <MenuHost>
        <ProblemsTool problems={host} open={open} />
      </MenuHost>,
    );
    await user.click(await screen.findByRole('button', { name: /^Resolved/ }));
    expect(screen.getByText('n-16').closest('tr')?.textContent).toContain('Not seen since 2:02 PM');
    expect(screen.getAllByText(/^n-\d+$/)[0]?.textContent).toMatch(/^n-16/);
    const more = screen.getByRole('button', { name: /and 12 more/ });
    more.focus();
    await user.keyboard('{Enter}');
    expect(more.getAttribute('aria-expanded')).toBe('true');
    expect(screen.getAllByText(/^n-\d+$/)).toHaveLength(17);
    expect(document.activeElement).toBe(more);
    await user.keyboard(' ');
    expect(more.getAttribute('aria-expanded')).toBe('false');
    expect(screen.getAllByText(/^n-\d+$/)).toHaveLength(5);
    expect(document.activeElement).toBe(more);
  });

  it('names five of them in the tip on Home, and counts the others', async () => {
    const { service, host, open } = world();
    service.resolves({ rows: [resolved('a')], gaps: many });
    render(
      <MenuHost>
        <HomeContent
          plugins={PLUGINS}
          connections={undefined}
          empty={false}
          onOpenPlugin={vi.fn()}
          problems={{ host, open, showProblems: vi.fn() }}
        />
      </MenuHost>,
    );
    const region = within(await screen.findByRole('region', { name: 'Resolved' }));
    const said = region.getByRole('button', { name: /^Not seen/ }).getAttribute('data-ov-tip');
    expect(said).toContain('and 12 more');
    expect(said?.split('Not seen')).toHaveLength(6);
  });
});
