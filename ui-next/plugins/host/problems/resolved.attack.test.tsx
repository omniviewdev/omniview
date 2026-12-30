import { MenuHost, TooltipHost } from '@omniviewdev/kit';
import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Row } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import type { Resolved } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/history/models';
import type { OpenSubject } from '../../../shell/panel/subject';
import type { PluginSource } from '../../loader/pluginSource';
import { HomeContent } from '../home/homePage';
import ProblemsTool from './ProblemsTool';
import { createResolved, resolvedOf } from './resolved';
import { createHostProblems } from './store';
import { fakeProblemsService } from './testing';

// What a person meets when something goes wrong or nothing is open: the card's code that does not arrive, a page that cannot be read, a search, a gap that still runs.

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

const lost = vi.hoisted(() => ({ card: false }));
vi.mock('./HomeResolved', async (importOriginal) => {
  const real = await importOriginal<{ readonly default: unknown }>();
  return {
    get default() {
      if (lost.card) {
        throw new Error('the chunk was not found');
      }

      return real.default;
    },
  };
});

afterEach(() => {
  cleanup();
  lost.card = false;
  vi.useRealTimers();
});

const at = (days: number, hours: number, minutes = 0): string => {
  const day = new Date();
  day.setDate(day.getDate() - days);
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
  firstSeen: at(0, 2, 14),
  lastSeen: at(0, 2, 14),
  count: 1,
  state: '',
  ...over,
});
const resolved = (id: string, over: Partial<Resolved> = {}): Resolved => ({
  row: row(id),
  at: at(0, 2, 31),
  times: 1,
  ...over,
});
const running = [
  { plugin: 'alpha', connection: 'c-1', gaps: [{ from: at(0, 0, 1), why: 'not connected' }] },
];

const PLUGINS: PluginSource = { getSnapshot: () => NONE, subscribe: () => () => undefined };
const NONE: ReturnType<PluginSource['getSnapshot']> = [];

function world() {
  const service = fakeProblemsService();
  const host = createHostProblems(
    service.api,
    (plugin) => plugin,
    (_plugin, connection) => connection,
  );
  host.attach();
  return { service, host, open: vi.fn<OpenSubject>() };
}

const home = (host: ReturnType<typeof world>['host']) => (
  <MenuHost>
    <TooltipHost />
    <HomeContent
      plugins={PLUGINS}
      connections={undefined}
      empty={false}
      onOpenPlugin={vi.fn()}
      problems={{ host, open: vi.fn(), showProblems: vi.fn() }}
    />
  </MenuHost>
);

const panel = (host: ReturnType<typeof world>['host'], open: OpenSubject) => (
  <MenuHost>
    <ProblemsTool problems={host} open={open} />
  </MenuHost>
);

describe('what resolved, when something goes wrong', () => {
  it('leaves Home standing when the card does not arrive, and shows it at a later try', async () => {
    lost.card = true;
    const { service, host } = world();
    service.resolves({ rows: [resolved('a')] });
    const first = render(home(host));
    await act(
      async () =>
        new Promise((done) => {
          setTimeout(done, 20);
        }),
    );
    expect(screen.getByRole('heading', { level: 1, name: 'Home' })).toBeDefined();
    expect(screen.queryByRole('region', { name: 'Resolved' })).toBeNull();
    first.unmount();
    lost.card = false;
    render(home(host));
    expect(await screen.findByRole('region', { name: 'Resolved' })).toBeDefined();
  });

  it('draws the plugins alone on a Home with no connection and nothing resolved', async () => {
    const { host } = world();
    render(home(host));
    await act(async () => Promise.resolve());
    expect(document.querySelector('[data-home-part="yours"]')).toBeNull();
    expect(screen.queryByRole('region', { name: 'Connections' })).toBeNull();
  });

  it('says in one line that nothing is open, over what resolved', async () => {
    const { service, host, open } = world();
    service.resolves({ rows: [resolved('a')] });
    render(panel(host, open));
    await screen.findByRole('button', { name: /^Resolved/ });
    expect(
      screen.getByText('No problems found').closest('[data-shell-part="panelEmpty"]'),
    ).toBeNull();
  });

  it('lists a problem that is open again once, as open', async () => {
    const user = userEvent.setup();
    const { service, host, open } = world();
    service.holds([row('a', { state: 'open' })]);
    service.resolves({ rows: [resolved('a'), resolved('b')] });
    render(panel(host, open));
    await user.click(await screen.findByRole('button', { name: /^Resolved/ }));
    expect(screen.getAllByText('Label a')).toHaveLength(1);
    expect(screen.getByText('Label b')).toBeDefined();
    // The word is said to a person who hears the row.
    expect(screen.getByText('Label b').closest('tr')?.textContent).toContain('Resolved');
  });

  it('takes the search away when all of what resolved is asked for', async () => {
    const user = userEvent.setup();
    const { service, host, open } = world();
    service.resolves({ rows: [resolved('a')] });
    render(panel(host, open));
    await screen.findByRole('button', { name: /^Resolved/ });
    await user.type(screen.getByRole('searchbox', { name: 'Search problems' }), 'x');
    expect(screen.queryByRole('button', { name: /^Resolved/ })).toBeNull();
    act(() => {
      resolvedOf(host).showAll();
    });
    expect(await screen.findByRole('button', { name: /^Resolved/ })).toBeDefined();
    expect(screen.getByRole<HTMLInputElement>('searchbox', { name: 'Search problems' }).value).toBe(
      '',
    );
  });

  it('says of a gap that runs since when, not how long, and dates what is a week old', async () => {
    const { service, host } = world();
    const api = {
      ...service.api,
      resolved: async () => ({
        rows: [resolved('a', { row: row('a', { firstSeen: at(8, 10) }), at: at(8, 11) })],
        cursor: '',
        total: 1,
        since: at(8, 9),
        gaps: running,
        revision: 1,
      }),
    };
    const list = createResolved({ ...host, api });
    const stop = list.subscribe(() => undefined);
    await vi.waitFor(() => {
      expect(list.getSnapshot().unseen).toBe('Not seen since 12:01 AM');
    });
    expect(list.getSnapshot().since).toMatch(/\d{1,2} \p{L}{3}|\p{L}{3} \d{1,2}/u);
    stop();
  });

  it('words the times again when the day turns', async () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date(2026, 11, 25, 23, 59));
    const { service, host } = world();
    const api = {
      ...service.api,
      resolved: async () => ({
        rows: [],
        cursor: '',
        total: 0,
        since: new Date(2026, 11, 25, 18, 4).toISOString(),
        gaps: [],
        revision: 1,
      }),
    };
    const list = createResolved({ ...host, api });
    const stop = list.subscribe(() => undefined);
    await vi.advanceTimersByTimeAsync(10);
    expect(list.getSnapshot().since).toBe('6:04 PM');
    await vi.advanceTimersByTimeAsync(2 * 60_000);
    expect(list.getSnapshot().since).toBe('Fri 6:04 PM');
    stop();
    expect(vi.getTimerCount()).toBeLessThanOrEqual(1);
  });

  it('has the connections of the gaps within reach of the keyboard', async () => {
    const { service, host } = world();
    service.resolves({ rows: [resolved('a')], gaps: running });
    render(home(host));
    const card = within(await screen.findByRole('region', { name: 'Resolved' }));
    expect(card.getByRole('button', { name: /^Not seen/ })).toBeDefined();
  });
});
