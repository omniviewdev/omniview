import { describe, expect, it } from 'vitest';
import { restorePanel } from './persist';
import type { TabContext } from '../tabs/types';
import { codeOf, drawnText } from '../title';
import { boot, session, tabProblems, tool, type Harness } from './testing';
import { TITLE_MAX } from './selectors';
import type { SessionItem } from './types';

// What a session tab says of itself, of the plugin's words (the connection the host knows is the last suite's) (SCT1, TI1; the mock's `labelParts`, shell-panel.js:207-221): its title, an ordinal for the second and later session of one title and one scope, and its scope ONLY
// when it is needed to tell two open sessions of one title apart. A tab that has no twin carries no scope: the scope is a fact of the session (its card says it), not of every tab. The accessible name is
// what the tab draws and nothing less: a name that holds the scope for a tab that draws none, or leaves out one it draws, is a tab a speech user cannot call by what they see (WCAG 2.5.3).

const HOST_TOOLS = [tool('terminal', 'Terminal', 10), tool('logs', 'Logs', 20)];

/** The tabs of a tool, in strip order. */
const tabsOf = (h: Harness, toolId: string): SessionItem[] =>
  h.store.selectors.sessionIds(h.snapshot(), toolId).map((id) => {
    const item = h.store.selectors.sessionItem(h.snapshot(), id);
    if (item === undefined) {
      throw new Error(`the strip lists ${id} and it has no item`);
    }

    return item;
  });

const namesOf = (h: Harness, toolId: string): string[] =>
  tabsOf(h, toolId).map((item) => item.name);
const scopesOf = (h: Harness, toolId: string): string[] =>
  tabsOf(h, toolId).map((item) => item.scope);

describe("the scope of a session tab: only to tell twins apart (the mock's rule)", () => {
  it('is not drawn for a session that has no twin: its tab is its title, whatever scope the session has', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(session('logs', 'host', 'orders-api/app', { scope: 'north-yard' }));
    const [only] = tabsOf(h, 'logs');
    expect(only).toMatchObject({ title: 'orders-api/app', scope: '', name: 'orders-api/app' });
    // The session itself still has its scope: the card and the saved session read it there.
    expect(h.snapshot().sessions.s1?.scope).toBe('north-yard');
  });

  it('is drawn on both tabs when two sessions share a title and not a scope, and each name carries its own', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(session('logs', 'host', 'orders-api/app', { scope: 'north-yard' }));
    h.store.openSession(session('logs', 'host', 'orders-api/app', { scope: 'south-yard' }));
    expect(scopesOf(h, 'logs')).toEqual(['north-yard', 'south-yard']);
    expect(namesOf(h, 'logs')).toEqual([
      'orders-api/app · north-yard',
      'orders-api/app · south-yard',
    ]);
  });

  it('is taken away from the other tab when its twin closes, and comes back when a twin of another scope opens again', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(session('logs', 'host', 'orders-api/app', { scope: 'north-yard' }));
    h.store.openSession(session('logs', 'host', 'orders-api/app', { scope: 'south-yard' }));
    h.store.closeSession('s2');
    expect(tabsOf(h, 'logs')).toMatchObject([{ id: 's1', scope: '', name: 'orders-api/app' }]);
    h.store.openSession(session('logs', 'host', 'orders-api/app', { scope: 'south-yard' }));
    expect(namesOf(h, 'logs')).toEqual([
      'orders-api/app · north-yard',
      'orders-api/app · south-yard',
    ]);
    // The one that is left after the FIRST closes is the one that loses it, as well.
    h.store.closeSession('s1');
    expect(tabsOf(h, 'logs')).toMatchObject([{ id: 's3', scope: '', name: 'orders-api/app' }]);
  });

  it('is not drawn for sessions of different titles, however many scopes there are: a title tells them apart already', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(session('logs', 'host', 'orders-api/app', { scope: 'north-yard' }));
    h.store.openSession(session('logs', 'host', 'orders-api/migrate', { scope: 'south-yard' }));
    h.store.openSession(session('logs', 'host', 'ledger-sync/app', { scope: 'east-dock' }));
    expect(scopesOf(h, 'logs')).toEqual(['', '', '']);
    expect(namesOf(h, 'logs')).toEqual(['orders-api/app', 'orders-api/migrate', 'ledger-sync/app']);
  });

  it('is drawn only on the titles that are shared: a third session with a title of its own has none', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(session('logs', 'host', 'orders-api/app', { scope: 'north-yard' }));
    h.store.openSession(session('logs', 'host', 'orders-api/migrate', { scope: 'north-yard' }));
    h.store.openSession(session('logs', 'host', 'orders-api/app', { scope: 'south-yard' }));
    expect(namesOf(h, 'logs')).toEqual([
      'orders-api/app · north-yard',
      'orders-api/migrate',
      'orders-api/app · south-yard',
    ]);
  });

  it('is not drawn for twins of ONE scope: an ordinal tells them apart, the first having none', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    for (let i = 0; i < 3; i += 1) {
      h.store.openSession(session('logs', 'host', 'orders-api/app', { scope: 'north-yard' }));
    }

    expect(scopesOf(h, 'logs')).toEqual(['', '', '']);
    expect(namesOf(h, 'logs')).toEqual([
      'orders-api/app',
      'orders-api/app (2)',
      'orders-api/app (3)',
    ]);
  });

  it('puts the ordinal before the scope, in the order the tab draws them, when twins differ in both', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(session('logs', 'host', 'orders-api/app', { scope: 'north-yard' }));
    h.store.openSession(session('logs', 'host', 'orders-api/app', { scope: 'south-yard' }));
    h.store.openSession(session('logs', 'host', 'orders-api/app', { scope: 'north-yard' }));
    expect(namesOf(h, 'logs')).toEqual([
      'orders-api/app · north-yard',
      'orders-api/app · south-yard',
      'orders-api/app (2) · north-yard',
    ]);
    expect(tabsOf(h, 'logs').map((item) => item.tail.endsWith(' (2)'))).toEqual([
      false,
      false,
      true,
    ]);
  });

  it('draws the scope of a session that has one and says nothing for its twin that has none: the two are told apart by it', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(session('logs', 'host', 'orders-api/app', { scope: 'north-yard' }));
    h.store.openSession(session('logs', 'host', 'orders-api/app'));
    expect(namesOf(h, 'logs')).toEqual(['orders-api/app · north-yard', 'orders-api/app']);
  });

  it("keeps the tools apart: a title that another tool also has is nobody's twin", () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(session('terminal', 'host', 'zsh', { scope: 'dev' }));
    h.store.openSession(session('logs', 'host', 'zsh', { scope: 'prod' }));
    expect(namesOf(h, 'terminal')).toEqual(['zsh']);
    expect(namesOf(h, 'logs')).toEqual(['zsh']);
  });

  it("counts the sessions that are listed and no others: a restored session waits, hidden, for its plugin, and is nobody's twin until the plugin has loaded", () => {
    const saved = restorePanel(
      {
        version: 1,
        open: false,
        height: null,
        tool: null,
        active: {},
        sessions: [
          { id: 'r1', tool: 'logs', plugin: 'acme', title: 'orders-api/app', scope: 'north-yard' },
        ],
      },
      { now: 5_000 },
    );
    if (!saved.ok) {
      throw new Error('the saved panel is readable');
    }

    const h = boot({ initial: saved.state, hostTools: HOST_TOOLS, plugins: { beta: [] } });
    h.store.openSession(
      session('logs', 'beta', 'orders-api/app', { scope: 'south-yard', state: 'running' }),
    );
    expect(h.store.selectors.sessionIds(h.snapshot(), 'logs')).toEqual(['s1']);
    expect(namesOf(h, 'logs')).toEqual(['orders-api/app']);
    h.store.syncPlugins([
      { id: 'acme', tools: [] },
      { id: 'beta', tools: [] },
    ]);
    expect(namesOf(h, 'logs')).toEqual([
      'orders-api/app · north-yard',
      'orders-api/app · south-yard',
    ]);
  });

  it('says the scope of a held session while it is listed beside a twin of another scope', () => {
    const h = boot({ hostTools: HOST_TOOLS, plugins: { acme: [], beta: [] } });
    h.store.openSession(
      session('logs', 'acme', 'orders-api/app', { scope: 'north-yard', state: 'running' }),
    );
    h.store.openSession(
      session('logs', 'beta', 'orders-api/app', { scope: 'south-yard', state: 'running' }),
    );
    h.store.syncPlugins([{ id: 'beta', tools: [] }]);
    expect(h.snapshot().sessions.s1).toMatchObject({ held: true, state: 'ended' });
    expect(namesOf(h, 'logs')).toEqual([
      'orders-api/app · north-yard',
      'orders-api/app · south-yard',
    ]);
  });
});

describe('the names of the tabs of a tool: the accessible name always tells two of them apart (WCAG 2.4.6, TI1)', () => {
  it('are all different, even when a title looks like an ordinal: the later session is the one that is told another number', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(session('logs', 'host', 'orders-api/app'));
    h.store.openSession(session('logs', 'host', 'orders-api/app'));
    h.store.openSession(session('logs', 'host', 'orders-api/app (2)'));
    const names = namesOf(h, 'logs');
    expect(new Set(names).size).toBe(names.length);
    expect(names).toEqual(['orders-api/app', 'orders-api/app (2)', 'orders-api/app (2) (2)']);
  });

  it("are all different when a title looks like another session's title and scope", () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(session('logs', 'host', 'orders-api/app · north-yard'));
    h.store.openSession(session('logs', 'host', 'orders-api/app', { scope: 'north-yard' }));
    h.store.openSession(session('logs', 'host', 'orders-api/app', { scope: 'south-yard' }));
    const names = namesOf(h, 'logs');
    expect(new Set(names).size).toBe(names.length);
  });

  it('are the text the tab draws: the head and the tail are the title and the ordinal, and the scope a tab shows comes after them in the name', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(
      session('logs', 'host', 'cart-api-7d8c6f49b-f8q4m', { scope: 'north-yard' }),
    );
    h.store.openSession(
      session('logs', 'host', 'cart-api-7d8c6f49b-f8q4m', { scope: 'south-yard' }),
    );
    h.store.openSession(
      session('logs', 'host', 'cart-api-7d8c6f49b-f8q4m', { scope: 'south-yard' }),
    );
    for (const item of tabsOf(h, 'logs')) {
      const ordinal = / \(\d+\)$/.exec(item.tail)?.[0] ?? '';
      expect(
        item.head + item.tail,
        `${item.id}: what the name part of the tab draws is the title and the ordinal`,
      ).toBe(item.title + ordinal);
      expect(
        item.name,
        `${item.id}: the name is the title, the ordinal, then the scope the tab draws`,
      ).toBe(`${item.title}${ordinal}${item.scope === '' ? '' : ` · ${item.scope}`}`);
    }
  });
});

describe('what a tab draws of long names', () => {
  /** The two texts of a tab: its name with the ordinal, and its place. */
  const drawnOf = (item: SessionItem): readonly [string, string] => [
    drawnText(item.short ?? [item.head + item.tail]),
    drawnText(item.cut ?? [item.scope]),
  ];
  const cluster = (id: string): TabContext => ({
    plugin: { id: 'acme', name: '' },
    connection: { id, name: id },
  });

  it('keeps the part in which two titles of one place differ', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    for (const colour of ['blue', 'gray']) {
      h.store.openSession(
        session('terminal', 'host', `payments-worker-${colour}-api-0`, {
          context: cluster('eks-prod-eu'),
        }),
      );
    }

    expect(tabsOf(h, 'terminal').map(drawnOf)).toEqual([
      ['…blue-api-0', 'eks-prod-eu'],
      ['…gray-api-0', 'eks-prod-eu'],
    ]);
    expect(namesOf(h, 'terminal')).toEqual([
      'payments-worker-blue-api-0 · eks-prod-eu',
      'payments-worker-gray-api-0 · eks-prod-eu',
    ]);
  });

  it('leaves a long title that is the only one, in a tab that says no place, to the layout, with its twins', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    for (const title of ['zsh', 'build-runner-7d8c6f49b-f8q4m', 'build-runner-7d8c6f49b-f8q4m']) {
      h.store.openSession(session('terminal', 'host', title));
    }

    expect(tabsOf(h, 'terminal').map((item) => [item.short, item.head, item.tail])).toEqual([
      [undefined, 'zsh', ''],
      [undefined, 'build-runner-7d8c6f49b', '-f8q4m'],
      [undefined, 'build-runner-7d8c6f49b', '-f8q4m (2)'],
    ]);
  });

  it('says one cluster by one code, that of its key, whatever the scope beside it', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    const clusters = ['east', 'west'].flatMap((zone) =>
      ['a', 'b'].map((end) => `cluster-${zone}-0123456789-${end}-0123456789-production`),
    );
    for (const name of clusters) {
      for (const scope of ['checkout', 'payments']) {
        h.store.openSession(
          session('terminal', 'host', 'orders', {
            scope,
            context: {
              plugin: { id: 'acme', name: '' },
              connection: { id: `key of ${name}`, name },
            },
          }),
        );
      }
    }

    const said = tabsOf(h, 'terminal').map((item) => drawnOf(item)[1].split(' · '));
    expect(said.map(([, scope]) => scope)).toEqual(
      clusters.flatMap(() => ['checkout', 'payments']),
    );
    expect(said.map(([cluster]) => /\((.*)\)$/.exec(cluster)?.[1])).toEqual(
      clusters.flatMap((name) =>
        ['checkout', 'payments'].map(() => codeOf(`key of ${name}`).slice(0, 4)),
      ),
    );
  });

  // Invariant: what a tab draws never passes to a session of another connection that was open with it, whatever is moved or closed.
  it('never moves a drawn text from one connection to another', () => {
    let seed = 11;
    const next = (below: number): number => {
      seed = (Math.imul(seed, 1_103_515_245) + 12_345) & 0x7f_ff_ff_ff;
      return (seed >>> 8) % below;
    };

    const pick = (from: readonly string[]): string => from[next(from.length)];
    for (let round = 0; round < 60; round += 1) {
      const h = boot({ hostTools: HOST_TOOLS });
      for (let count = 0; count < 12; count += 1) {
        const place = `arn:aws:eks:${pick(['us-east-1', 'eu-west-1'])}:${pick(['123456789012', '123456789345', '998877665544'])}:cluster/${pick(['prod', 'payments-prod'])}-${pick(['a', 'b'])}`;
        h.store.openSession(
          session(
            'terminal',
            'host',
            `payments-worker-${pick(['blue', 'gray'])}-api-${pick(['0', '1'])}`,
            { context: cluster(place) },
          ),
        );
      }

      const stood = new Map<
        string,
        Array<{ readonly place: string; readonly beside: ReadonlySet<string> }>
      >();
      while (tabsOf(h, 'terminal').length > 1) {
        const items = tabsOf(h, 'terminal');
        const beside = new Set(items.map((item) => item.scope));
        for (const item of items) {
          const [, text] = drawnOf(item);
          const before = stood.get(text) ?? [];
          expect(
            before.filter((one) => one.place !== item.scope && one.beside.has(item.scope)),
            text,
          ).toEqual([]);
          stood.set(text, [...before, { place: item.scope, beside }]);
        }

        const { id } = items[next(items.length)];
        if (next(3) === 0) {
          h.store.closeSession(id);
        } else {
          h.store.reorderSession(id, next(items.length));
        }
      }
    }
  });

  // Invariant: two sessions that differ in their title or in their place are never drawn the same, and neither text is longer than its room but for an ordinal.
  it('never draws two sessions the same', () => {
    let seed = 99;
    const next = (below: number): number => {
      seed = (Math.imul(seed, 1_103_515_245) + 12_345) & 0x7f_ff_ff_ff;
      return (seed >>> 8) % below;
    };

    const word = (letters: string, length: number): string =>
      Array.from({ length }, () => letters[next(letters.length)]).join('');
    let cut = 0;
    for (let round = 0; round < 400; round += 1) {
      const letters = ['ab', 'a', 'a-/', 'abcdefgh-:/.', '(2) a'][next(5)];
      const names = Array.from({ length: 4 }, () => {
        const start = word(letters, next(24));
        const end = [word(letters, next(20)), ' (2)', ''][next(3)];
        return Array.from({ length: 2 }, () => `x${start}${word(letters, 1 + next(4))}${end}`);
      }).flat();
      const places = [
        undefined,
        'north',
        ...names.slice(0, 4).map((name) => `${name}${word(letters, next(20))}`),
      ];
      const h = boot({ hostTools: HOST_TOOLS });
      for (let count = 2 + next(8); count > 0; count -= 1) {
        const place = places[next(places.length)];
        h.store.openSession(
          session(
            'terminal',
            'host',
            names[next(names.length)],
            place === undefined ? {} : { context: cluster(place) },
          ),
        );
      }

      const items = tabsOf(h, 'terminal');
      const texts = items.map((item) => JSON.stringify(drawnOf(item)));
      expect(new Set(texts).size, JSON.stringify(items.map((item) => item.name))).toBe(
        items.length,
      );
      for (const item of items) {
        const [name, place] = drawnOf(item);
        cut += item.short === undefined ? 0 : 1;
        expect(place.replace(/\([\da-f]{4,8}\)/, '').length).toBeLessThanOrEqual(31);
        // One that is longer and is not cut here is left to the layout, which keeps its first letters and its end: no other of the strip has both.
        if (item.short === undefined && item.title.length > TITLE_MAX) {
          const ends = (one: SessionItem) => `${one.head.slice(0, 5)}…${one.tail}`;
          expect(
            new Set(items.filter((one) => ends(one) === ends(item)).map((one) => one.title)).size,
            name,
          ).toBe(1);
        }
      }
    }

    expect(cut).toBeGreaterThan(200);
  });
});

describe("what a tab's item holds while the strip changes (MNR-T16: a tab renders when its own face changed)", () => {
  it('stays the same object while nothing the tab says changed, and is a new one when a twin of another scope arrives or leaves', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(session('logs', 'host', 'orders-api/app', { scope: 'north-yard' }));
    h.store.openSession(session('logs', 'host', 'orders-api/move', { scope: 'north-yard' }));
    const alone = h.store.selectors.sessionItem(h.snapshot(), 's1');
    // A session of another title changes nothing of this tab.
    h.store.openSession(session('logs', 'host', 'ledger-sync/app', { scope: 'south-yard' }));
    expect(h.store.selectors.sessionItem(h.snapshot(), 's1')).toBe(alone);
    h.store.openSession(session('logs', 'host', 'orders-api/app', { scope: 'south-yard' }));
    const twinned = h.store.selectors.sessionItem(h.snapshot(), 's1');
    expect(twinned).not.toBe(alone);
    expect(twinned).toMatchObject({ scope: 'north-yard', name: 'orders-api/app · north-yard' });
    h.store.closeSession('s4');
    expect(h.store.selectors.sessionItem(h.snapshot(), 's1')).toMatchObject({
      scope: '',
      name: 'orders-api/app',
    });
    // The tab of another title was never touched by any of it.
    const other = h.store.selectors.sessionItem(h.snapshot(), 's2');
    h.store.openSession(session('logs', 'host', 'orders-api/app', { scope: 'east-dock' }));
    expect(h.store.selectors.sessionItem(h.snapshot(), 's2')).toBe(other);
  });
});

/** What a person who cannot see the strip hears of a tab: its name and, when its session is not running, its state (the panel's accessible name, words.ts). The words are written out here, as the rule says them. */
const heardOf = (h: Harness, toolId: string): string[] =>
  tabsOf(h, toolId).map((item) =>
    item.state === 'running' ? item.name : `${item.name}, ${item.state}`,
  );

describe("what a person who cannot see the strip hears of a tab: its name and its state, and never another tab's (CodeRabbit, selectors.ts, #609)", () => {
  it('tells apart an ended `task` and a running `task, ended` in either order: the later tab is the one that is numbered, and each keeps its state', () => {
    const early = boot({ hostTools: HOST_TOOLS });
    early.store.openSession(session('logs', 'host', 'task', { scope: 'north', state: 'ended' }));
    early.store.openSession(
      session('logs', 'host', 'task, ended', { scope: 'south', state: 'running' }),
    );
    expect(heardOf(early, 'logs')).toEqual(['task, ended', 'task, ended (2)']);
    const late = boot({ hostTools: HOST_TOOLS });
    late.store.openSession(
      session('logs', 'host', 'task, ended', { scope: 'south', state: 'running' }),
    );
    late.store.openSession(session('logs', 'host', 'task', { scope: 'north', state: 'ended' }));
    expect(heardOf(late, 'logs')).toEqual(['task, ended', 'task (2), ended']);
  });

  it('does it for each word a state says: a running `task, failed` beside a failed `task`, and a running `task, starting` beside a starting `task`', () => {
    for (const state of ['failed', 'starting'] as const) {
      const h = boot({ hostTools: HOST_TOOLS });
      h.store.openSession(session('logs', 'host', 'task', { state }));
      h.store.openSession(session('logs', 'host', `task, ${state}`, { state: 'running' }));
      const heard = heardOf(h, 'logs');
      expect(new Set(heard).size, `${state}: ${JSON.stringify(heard)}`).toBe(2);
      expect(heard[0]).toBe(`task, ${state}`);
    }
  });

  it('follows a state that changes: two titles that sound alike only once one has ended are numbered then, and are not any more when it closes', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(session('logs', 'host', 'task', { state: 'running' }));
    h.store.openSession(session('logs', 'host', 'task, ended', { state: 'running' }));
    expect(heardOf(h, 'logs')).toEqual(['task', 'task, ended']);
    h.store.setSessionState('s1', { state: 'ended' });
    expect(heardOf(h, 'logs')).toEqual(['task, ended', 'task, ended (2)']);
    h.store.closeSession('s1');
    expect(heardOf(h, 'logs')).toEqual(['task, ended']);
  });
});

// CodeRabbit (selectors.ts, #609, second pass): the drawn name of a tab is its own as well as what is heard, and white space that the accessible name collapses does not tell two tabs apart.
describe('a name of its own for every tab, drawn and heard (CodeRabbit, #609, second pass)', () => {
  it('numbers again a title that looks like the ordinal of another when only its state would keep the names apart: two running `task`, then an ended `task (2)`', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(session('logs', 'host', 'task', { state: 'running' }));
    h.store.openSession(session('logs', 'host', 'task', { state: 'running' }));
    h.store.openSession(session('logs', 'host', 'task (2)', { state: 'ended' }));
    expect(namesOf(h, 'logs')).toEqual(['task', 'task (2)', 'task (2) (2)']);
    expect(heardOf(h, 'logs')).toEqual(['task', 'task (2)', 'task (2) (2), ended']);
  });

  it('tells apart two titles that differ only by white space, which a person who cannot see the strip hears as one name and a sighted one sees as one: `build  job` and `build job`', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(session('logs', 'host', 'build  job', { scope: 'dev', state: 'running' }));
    h.store.openSession(session('logs', 'host', 'build job', { scope: 'dev', state: 'running' }));
    const heard = heardOf(h, 'logs').map((name) => name.replace(/\s+/g, ' ').trim());
    expect(heard).toEqual(['build job', 'build job (2)']);
  });
});

// A retitle (`retitleSession`: the host learns the shell's name once its create call answers) changes what the tabs are derived from, the title, and the tabs follow with no code of their own: twins, scope, ordinal and the
// name no two tabs share are read from the snapshot (A22).
describe('the tabs after a session is retitled', () => {
  it('makes twins of two sessions that have one title after it, and the scope the model says appears; retitling back takes it away', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(session('terminal', 'host', 'zsh', { scope: 'dev', state: 'running' }));
    h.store.openSession(
      session('terminal', 'host', 'Terminal', { scope: 'prod', state: 'running' }),
    );
    expect(namesOf(h, 'terminal')).toEqual(['zsh', 'Terminal']);
    expect(scopesOf(h, 'terminal')).toEqual(['', '']);
    h.store.retitleSession('s2', 'zsh');
    expect(namesOf(h, 'terminal')).toEqual(['zsh · dev', 'zsh · prod']);
    expect(scopesOf(h, 'terminal')).toEqual(['dev', 'prod']);
    expect(tabProblems(h.snapshot(), h.store.selectors)).toEqual([]);
    h.store.retitleSession('s2', 'Terminal');
    expect(namesOf(h, 'terminal')).toEqual(['zsh', 'Terminal']);
    expect(scopesOf(h, 'terminal')).toEqual(['', '']);
  });

  it('numbers the later of two sessions of one scope that come to share a title: the second is `(2)`, in the order they were opened', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(session('terminal', 'host', 'Terminal'));
    h.store.openSession(session('terminal', 'host', 'bash'));
    h.store.openSession(session('terminal', 'host', 'Terminal'));
    expect(namesOf(h, 'terminal')).toEqual(['Terminal', 'bash', 'Terminal (2)']);
    h.store.retitleSession('s3', 'bash');
    h.store.retitleSession('s1', 'bash');
    expect(namesOf(h, 'terminal')).toEqual(['bash', 'bash (2)', 'bash (3)']);
    expect(tabProblems(h.snapshot(), h.store.selectors)).toEqual([]);
  });

  it('ends the twin treatment of two twins when one is retitled to another title: the ordinal goes, and the scope with it', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(session('terminal', 'host', 'zsh'));
    h.store.openSession(session('terminal', 'host', 'zsh'));
    expect(namesOf(h, 'terminal')).toEqual(['zsh', 'zsh (2)']);
    h.store.retitleSession('s2', 'bash');
    expect(namesOf(h, 'terminal')).toEqual(['zsh', 'bash']);
    expect(tabsOf(h, 'terminal').map((item) => item.tail)).toEqual(['', '']);

    const scoped = boot({ hostTools: HOST_TOOLS });
    scoped.store.openSession(session('terminal', 'host', 'zsh', { scope: 'dev' }));
    scoped.store.openSession(session('terminal', 'host', 'zsh', { scope: 'prod' }));
    expect(scopesOf(scoped, 'terminal')).toEqual(['dev', 'prod']);
    scoped.store.retitleSession('s1', 'bash');
    expect(scopesOf(scoped, 'terminal')).toEqual(['', '']);
    expect(namesOf(scoped, 'terminal')).toEqual(['bash', 'zsh']);
    expect(tabProblems(scoped.snapshot(), scoped.store.selectors)).toEqual([]);
  });

  it('hands the plain name to the next twin when the first of three twins is retitled: the others move up', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    for (let i = 0; i < 3; i += 1) {
      h.store.openSession(session('terminal', 'host', 'zsh'));
    }

    h.store.retitleSession('s1', 'bash');
    expect(namesOf(h, 'terminal')).toEqual(['bash', 'zsh', 'zsh (2)']);
  });

  it("leaves no two tabs heard alike when a retitle makes two titles collide, including a title that reads like another session's name and state", () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(session('logs', 'host', 'task', { scope: 'north', state: 'ended' }));
    h.store.openSession(session('logs', 'host', 'other', { scope: 'south', state: 'running' }));
    h.store.retitleSession('s2', 'task, ended');
    expect(tabProblems(h.snapshot(), h.store.selectors)).toEqual([]);
    expect(heardOf(h, 'logs')).toEqual(['task, ended', 'task, ended (2)']);
    // And the other way: the one that is heard as a name and a state is retitled to the plain name, in the strip's other order.
    h.store.retitleSession('s2', 'task');
    expect(tabProblems(h.snapshot(), h.store.selectors)).toEqual([]);
    expect(namesOf(h, 'logs')).toEqual(['task · north', 'task · south']);
    // A title that looks like an ordinal, and one that differs from another only by white space.
    h.store.retitleSession('s2', 'task (2)');
    expect(tabProblems(h.snapshot(), h.store.selectors)).toEqual([]);
    h.store.openSession(session('logs', 'host', 'build  job', { scope: 'dev', state: 'running' }));
    h.store.openSession(session('logs', 'host', 'x', { scope: 'dev', state: 'running' }));
    h.store.retitleSession('s4', 'build job');
    expect(tabProblems(h.snapshot(), h.store.selectors)).toEqual([]);
    expect(
      heardOf(h, 'logs')
        .slice(2)
        .map((name) => name.replace(/\s+/g, ' ').trim()),
    ).toEqual(['build job', 'build job (2)']);
  });

  it('draws the retitled name the way a session that opened with it is drawn: the strip of a retitle and the strip of an open are the same strip', () => {
    const retitled = boot({ hostTools: HOST_TOOLS });
    retitled.store.openSession(
      session('terminal', 'host', 'Terminal', { scope: 'dev', state: 'running' }),
    );
    retitled.store.openSession(
      session('terminal', 'host', 'Terminal', { scope: 'prod', state: 'ended' }),
    );
    retitled.store.openSession(session('terminal', 'host', 'bash', { state: 'running' }));
    retitled.store.retitleSession('s1', 'zsh');
    retitled.store.retitleSession('s2', 'zsh');
    retitled.store.retitleSession('s3', 'zsh');
    const opened = boot({ hostTools: HOST_TOOLS });
    opened.store.openSession(
      session('terminal', 'host', 'zsh', { scope: 'dev', state: 'running' }),
    );
    opened.store.openSession(session('terminal', 'host', 'zsh', { scope: 'prod', state: 'ended' }));
    opened.store.openSession(session('terminal', 'host', 'zsh', { state: 'running' }));
    expect(tabsOf(retitled, 'terminal')).toEqual(tabsOf(opened, 'terminal'));
  });
});

// G4: the panel is the window's and the page is one tab's, so a session can stand under the page of another connection. It says its own whenever the two could be taken for each other. What a connection is, the host said (`Session.context`).
describe('the connection a session tab names', () => {
  const context = (plugin: string, id: string, name = id): TabContext => ({
    plugin: { id: plugin, name: '' },
    connection: { id, name },
  });
  const at = (h: Harness, toolId: string, page?: TabContext): Array<string | undefined> =>
    h.store.selectors
      .sessionIds(h.snapshot(), toolId)
      .map((id) => h.store.selectors.sessionItem(h.snapshot(), id, page)?.name);

  it('is not said under a page of the same connection, and is under a page of another, of none, and with no page at all', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(
      session('terminal', 'host', 'orders', { context: context('acme', 'n-1', 'north') }),
    );
    expect(at(h, 'terminal', context('acme', 'n-1', 'north'))).toEqual(['orders']);
    expect(at(h, 'terminal', context('acme', 's-1', 'south'))).toEqual(['orders · north']);
    // Another plugin may use the same key for a connection of its own.
    expect(at(h, 'terminal', context('beta', 'n-1', 'north'))).toEqual(['orders · north']);
    expect(at(h, 'terminal', { plugin: { id: 'acme', name: 'Acme' } })).toEqual(['orders · north']);
    expect(at(h, 'terminal')).toEqual(['orders · north']);
  });

  it('is said by every session of a strip that spans two, the one of the page included', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(
      session('terminal', 'host', 'orders', { context: context('acme', 'n-1', 'north') }),
    );
    h.store.openSession(
      session('terminal', 'host', 'orders', { context: context('acme', 's-1', 'south') }),
    );
    h.store.openSession(
      session('terminal', 'host', 'billing', { context: context('acme', 'n-1', 'north') }),
    );
    const page = context('acme', 'n-1', 'north');
    expect(at(h, 'terminal', page)).toEqual([
      'orders · north',
      'billing · north',
      'orders · south',
    ]);
    expect(tabProblems(h.snapshot(), h.store.selectors, page)).toEqual([]);
    h.store.closeSession('s2');
    expect(at(h, 'terminal', page)).toEqual(['orders', 'billing']);
  });

  it('is never said by a session that has none, a local shell, which makes no second place either', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(session('terminal', 'host', 'zsh'));
    h.store.openSession(
      session('terminal', 'host', 'orders', { context: context('acme', 'n-1', 'north') }),
    );
    expect(at(h, 'terminal', context('acme', 'n-1', 'north'))).toEqual(['zsh', 'orders']);
    expect(at(h, 'terminal', context('acme', 's-1', 'south'))).toEqual(['zsh', 'orders · north']);
  });

  it('is the name the host holds, else what the plugin called it, else a word for one with no name, and never the key', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(
      session('logs', 'host', 'orders', {
        scope: 'plugin-north',
        context: context('acme', 'n-1', 'north'),
      }),
    );
    h.store.openSession(
      session('logs', 'host', 'billing', { scope: 'south', context: context('acme', 's-1', '') }),
    );
    h.store.openSession(session('logs', 'host', 'audit', { context: context('acme', 'e-1', '') }));
    expect(at(h, 'logs')).toEqual([
      'orders · north',
      'billing · south',
      'audit · Unnamed connection',
    ]);
  });

  it('leaves the plugin its qualifier for the twins of one connection', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(
      session('logs', 'host', 'orders', {
        scope: 'blue',
        context: context('acme', 'n-1', 'north'),
      }),
    );
    h.store.openSession(
      session('logs', 'host', 'orders', {
        scope: 'green',
        context: context('acme', 'n-1', 'north'),
      }),
    );
    expect(at(h, 'logs', context('acme', 'n-1', 'north'))).toEqual([
      'orders · blue',
      'orders · green',
    ]);
    expect(at(h, 'logs', context('acme', 's-1', 'south'))).toEqual([
      'orders · north · blue',
      'orders · north · green',
    ]);
  });

  it('gives a tab the same item while neither the session nor what it says of the page changed', () => {
    const h = boot({ hostTools: HOST_TOOLS });
    h.store.openSession(
      session('terminal', 'host', 'orders', { context: context('acme', 'n-1', 'north') }),
    );
    const { sessionItem } = h.store.selectors;
    const under = sessionItem(h.snapshot(), 's1', context('acme', 's-1', 'south'));
    // A reader with no page (a notice, a question) in between takes nothing from the tab's own answer.
    sessionItem(h.snapshot(), 's1');
    expect(sessionItem(h.snapshot(), 's1', context('acme', 's-1', 'south'))).toBe(under);
    expect(sessionItem(h.snapshot(), 's1', context('acme', 'e-1', 'east'))).toBe(under);
  });
});
