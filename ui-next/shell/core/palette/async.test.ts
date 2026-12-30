import { describe, expect, it } from 'vitest';
import { seedChips } from './store';
import { after, answer, command, makePalette, page, resource, type Fixture } from './testing';
import {
  LIMITS,
  TIMING,
  type Candidate,
  type PaletteState,
  type Provider,
  type SearchScope,
} from './types';

// A typed query is immediate; its result frame is not. Only an entire current response can replace the prior response.

type Call = {
  readonly query: string;
  readonly scope: SearchScope;
  readonly signal: AbortSignal;
  readonly at: number;
};

const state = (f: Fixture): PaletteState => f.palette.getSnapshot();
const rows = (f: Fixture): PaletteState['rows'] => state(f).rows;
const titles = (f: Fixture): string[] => rows(f).map((row) => row.title.text);
const sections = (f: Fixture): string[] => state(f).sections.map((section) => section.id);

/** The objects of a connection, asked on demand: takes `ms` of the clock and answers `<query>-api` and `<query>-worker`, or what `rowsOf` says. */
function resources(
  f: Fixture,
  options: {
    readonly ms?: number;
    readonly calls?: Call[];
    readonly honour?: boolean;
    readonly rowsOf?: (query: string) => readonly Candidate[];
    readonly id?: string;
    readonly plugin?: string;
  } = {},
): Provider {
  const { ms = 300, calls = [], honour = true, id = 'stack:names', plugin = 'stack' } = options;
  const rowsOf =
    options.rowsOf ??
    ((query: string) => [
      resource(`${query}-api`, `${query}-api`),
      resource(`${query}-worker`, `${query}-worker`),
    ]);
  return {
    id,
    plugin,
    pluginName: 'Stack',
    pluginIcon: 'boxes',
    title: 'Resources',
    section: { id: 'resources', title: 'Resources' },
    search: async (query, scope, signal) => {
      calls.push({ query, scope, signal, at: f.clock.now() });
      return after(f.clock, ms, rowsOf(query), honour ? signal : undefined);
    },
  };
}

const staticWorld = (f: Fixture): void => {
  f.palette.registerProvider({
    id: 'cloud:pages',
    plugin: 'cloud',
    pluginName: 'Cloud',
    section: 'goto',
    title: 'Pages',
    match: () => [page('charts', 'Charts', { context: 'Helm' })],
  });
  f.palette.registerProvider({
    id: 'host:commands',
    plugin: 'host',
    pluginName: 'Omniview',
    section: 'commands',
    title: 'Commands',
    match: () => [command('install', 'Install chart')],
  });
};

describe('what is in memory first, what is searched below', () => {
  const activeTitle = (f: Fixture): string | undefined => rows(f)[state(f).activeIndex]?.title.text;

  it('shows what is in memory with the key, its first row active, and says in one line what is still searched', async () => {
    const f = makePalette();
    staticWorld(f);
    const calls: Call[] = [];
    f.palette.registerProvider(resources(f, { calls }));
    f.palette.open();
    f.palette.setQuery('cart');

    expect(state(f)).toMatchObject({
      frameQuery: 'cart',
      frameCurrent: true,
      searching: true,
      note: undefined,
    });
    expect(titles(f)).toEqual(['Charts', 'Install chart']);
    expect(activeTitle(f)).toBe('Charts');
    expect(sections(f)).toEqual(['goto', 'commands']);
    expect(state(f).waiting).toBe('Searching Stack\u2026');
    expect(calls).toHaveLength(0);

    const before = state(f);
    await f.clock.advance(450);
    expect(titles(f)).toEqual(['Charts', 'Install chart', 'cart-api', 'cart-worker']);
    expect(state(f)).toMatchObject({
      searching: false,
      waiting: '',
      active: before.active,
      activeIndex: 0,
      focused: false,
      frameRevision: before.frameRevision,
    });
    expect(sections(f)).toEqual(['goto', 'commands', 'stack:resources']);
  });

  it('keeps the rows of the query before where they stood, greyed and not to be used, until their source answers', async () => {
    const f = makePalette();
    f.palette.registerProvider({
      id: 'host:commands',
      plugin: 'host',
      section: 'commands',
      match: () => [command('tools', 'Cart tools')],
    });
    f.palette.registerProvider(resources(f));
    f.palette.open({ query: 'car' });
    await f.clock.advance(450);
    f.palette.setQuery('cart');

    expect(titles(f)).toEqual(['Cart tools', 'car-api', 'car-worker']);
    expect(rows(f).map((row) => row.stale === true)).toEqual([false, true, true]);
    expect(state(f)).toMatchObject({ total: 1, waiting: 'Searching Stack\u2026', activeIndex: 0 });
    // An arrow goes past them, the pointer takes none, and one that is pressed opens nothing.
    f.palette.move(1);
    expect(activeTitle(f)).toBe('Cart tools');
    expect(f.palette.focus(rows(f)[1].id)).toBe(false);
    expect(f.palette.activate(rows(f)[1].id)).toMatchObject({ status: 'refused' });
    expect(f.tabs.ids()).toEqual([]);

    await f.clock.advance(450);
    expect(titles(f)).toEqual(['Cart tools', 'cart-api', 'cart-worker']);
    expect(rows(f).some((row) => row.stale === true)).toBe(false);
  });

  it('keeps the greyed rows unusable after a command is started', async () => {
    const f = makePalette({ run: async () => new Promise<never>(() => undefined) });
    f.palette.registerProvider({
      id: 'host:commands',
      plugin: 'host',
      section: 'commands',
      match: () => [command('tools', 'Cart tools')],
    });
    f.palette.registerProvider(resources(f));
    f.palette.open({ query: 'car' });
    await f.clock.advance(450);
    f.palette.setQuery('cart');
    expect(f.palette.key({ key: 'Enter' }).result).toMatchObject({
      status: 'ran',
      outcome: 'pending',
    });

    expect(
      rows(f)
        .slice(1)
        .map((row) => row.inert),
    ).toEqual([true, true]);
    expect(f.palette.activate(rows(f)[1].id)).toMatchObject({ status: 'refused', reason: 'inert' });
    expect(f.tabs.ids()).toEqual([]);
  });

  it.each([
    [
      'another plugin registers',
      (f: Fixture) => {
        f.palette.registerProvider(
          resources(f, { id: 'cloud:names', plugin: 'cloud', rowsOf: () => [] }),
        );
      },
    ],
    [
      'the host drops what may no longer be shown',
      (f: Fixture) => {
        f.palette.invalidate();
      },
    ],
  ])(
    'keeps a row the person chose chosen while its source is asked again because %s, and Enter waits',
    async (_name, happens) => {
      const f = makePalette();
      f.palette.registerProvider({
        id: 'host:commands',
        plugin: 'host',
        section: 'commands',
        match: () => [command('disconnect', 'Disconnect cart')],
      });
      f.palette.registerProvider(resources(f));
      f.palette.open({ query: 'cart' });
      await f.clock.advance(450);
      f.palette.move(1);
      expect(activeTitle(f)).toBe('cart-api');

      happens(f);
      f.palette.key({ key: 'Enter' });
      expect(f.ran).toEqual([]);
      expect(f.tabs.ids()).toEqual([]);
      await f.clock.advance(450);
      expect(activeTitle(f)).toBe('cart-api');
      expect(state(f).focused).toBe(true);
    },
  );

  it('gives way from a first match that cannot be used to one that a source finds and that can', async () => {
    const f = makePalette();
    f.palette.registerProvider({
      id: 'host:commands',
      plugin: 'host',
      section: 'commands',
      match: () => [command('drain', 'Drain node', { unavailable: 'Not here' })],
    });
    f.palette.registerProvider(
      resources(f, { rowsOf: () => [resource('pool', 'Drain node pool')] }),
    );
    f.palette.open({ query: 'drain' });
    await f.clock.advance(450);

    expect(activeTitle(f)).toBe('Drain node pool');
  });

  it('shows of a searched source that memory leaves no room some rows, and the rest where the person asks for them', async () => {
    const f = makePalette();
    const many = (prefix: string, count: number) =>
      Array.from({ length: count }, (_, at) =>
        page(`${prefix}${String(at)}`, `cart ${prefix} ${String(at)}`),
      );
    f.palette.registerProvider({
      id: 'cloud:pages',
      plugin: 'cloud',
      section: 'goto',
      match: () => many('a', 40),
    });
    f.palette.registerProvider({
      id: 'other:pages',
      plugin: 'other',
      section: { id: 'more', title: 'More' },
      match: () => many('b', 30),
    });
    f.palette.registerProvider(
      resources(f, {
        rowsOf: () =>
          Array.from({ length: 12 }, (_, at) => resource(`r${String(at)}`, `cart-r${String(at)}`)),
      }),
    );
    f.palette.open({ kind: 'goto', query: 'cart' });
    await f.clock.advance(450);
    const below = () => state(f).sections.find((section) => section.below)!.rows;
    expect(below().map((row) => row.title.text)).toEqual([
      'cart-r0',
      'cart-r1',
      'cart-r2',
      'cart-r3',
      'cart-r4',
      '7 more in Stack \u00b7 Resources',
    ]);

    f.palette.activate(below().at(-1)!.id);
    expect(below()).toHaveLength(12);
    expect(activeTitle(f)).toBe('cart-r4');
    expect(state(f).open).toBe(true);
  });

  /** Two plugins, the one first in the order of registration (the rail's) slower than the one after it. */
  const twoPlugins = (f: Fixture): void => {
    f.palette.registerProvider(
      resources(f, {
        id: 'slow:names',
        plugin: 'slow',
        ms: 300,
        rowsOf: (query) => [resource('s', `${query}-slow`)],
      }),
    );
    f.palette.registerProvider(
      resources(f, {
        id: 'quick:names',
        plugin: 'quick',
        ms: 50,
        rowsOf: (query) => [resource('q', `${query}-quick`)],
      }),
    );
    f.palette.open();
    f.palette.setQuery('cart');
  };

  it('puts a source that answers after one behind it in the rail below it, where that one is on screen, so that no row moves', async () => {
    const f = makePalette();
    twoPlugins(f);
    expect(rows(f)).toEqual([]);
    expect(state(f).active).toBe('');

    // Nothing in memory fits: the first row that comes is the one Enter is for, and it stays so when another comes.
    await f.clock.advance(TIMING.debounce + 50);
    expect(titles(f)).toEqual(['cart-quick']);
    expect(activeTitle(f)).toBe('cart-quick');
    await f.clock.advance(300);
    expect(titles(f)).toEqual(['cart-quick', 'cart-slow']);
    expect(activeTitle(f)).toBe('cart-quick');
  });

  it('puts it in its rail place where the one behind it starts past the rows on screen', async () => {
    const f = makePalette();
    staticWorld(f);
    f.palette.registerProvider(
      resources(f, {
        id: 'slow:names',
        plugin: 'slow',
        ms: 300,
        rowsOf: () => [resource('s', 'cart-slow')],
      }),
    );
    f.palette.registerProvider(
      resources(f, {
        id: 'quick:names',
        plugin: 'quick',
        ms: 50,
        rowsOf: () => [resource('q', 'cart-quick')],
      }),
    );
    f.palette.open();
    f.palette.setQuery('cart');
    // Both rows of memory fill the list as far as it is seen.
    f.palette.setShown({ rows: () => 2, active: () => '' });
    await f.clock.advance(1000);

    expect(sections(f)).toEqual(['goto', 'commands', 'slow:resources', 'quick:resources']);
    expect(activeTitle(f)).toBe('Charts');
  });

  it('leads with the top row where a source goes above one whose answer was not drawn yet', async () => {
    const f = makePalette();
    // No row is on screen: the two answers are composed before the list is drawn once.
    f.palette.setShown({ rows: () => 0, active: () => '' });
    twoPlugins(f);
    await f.clock.advance(TIMING.debounce + 1000);

    expect(titles(f)).toEqual(['cart-slow', 'cart-quick']);
    expect(activeTitle(f)).toBe('cart-slow');
  });

  it('leads with the top row of the next query where its two answers come before the list is drawn, and keeps one that was drawn leading', async () => {
    const f = makePalette();
    let drawn = '';
    let onScreen = 0;
    f.palette.setShown({ rows: () => onScreen, active: () => drawn });
    const draw = (): void => {
      drawn = state(f).active;
    };

    twoPlugins(f);
    // The groups of `cart` come to stand in the rail's order, the slow one above, and are drawn so.
    await f.clock.advance(1000);
    draw();
    onScreen = 9;

    // The greyed groups of `cart` keep their places, so nothing is put above anything.
    f.palette.setQuery('carts');
    draw();
    await f.clock.advance(TIMING.debounce + 1000);
    expect(titles(f)).toEqual(['carts-slow', 'carts-quick']);
    expect(activeTitle(f)).toBe('carts-slow');

    f.palette.setQuery('cartsx');
    draw();
    await f.clock.advance(TIMING.debounce + 50);
    draw();
    await f.clock.advance(1000);
    expect(activeTitle(f)).toBe('cartsx-quick');
  });

  it('preselects no other row where a guarded command that was drawn leading leaves, however often the list is read again', () => {
    const f = makePalette();
    let drawn = '';
    f.palette.setShown({ rows: () => 9, active: () => drawn });
    const draw = (): void => {
      drawn = state(f).active;
    };

    let held = [
      command('drain', 'Drain', { command: { id: 'drain', requireReselection: true } }),
      command('other', 'Other'),
    ];
    f.palette.registerProvider({
      id: 'host:commands',
      plugin: 'host',
      section: 'commands',
      match: () => held,
    });
    f.palette.open({ kind: 'commands' });
    draw();
    expect(activeTitle(f)).toBe('Drain');

    held = held.slice(1);
    for (const _read of [1, 2]) {
      f.palette.refresh();
      draw();
      expect(titles(f)).toEqual(['Other']);
      expect(state(f).active).toBe('');
    }
  });

  it('says there are no results only when every source has answered', async () => {
    const f = makePalette();
    staticWorld(f);
    f.palette.registerProvider(resources(f, { rowsOf: () => [] }));
    f.palette.open();
    f.palette.setQuery('zzz');

    expect(state(f)).toMatchObject({
      note: undefined,
      searching: true,
      waiting: 'Searching Stack\u2026',
    });
    expect(sections(f)).toEqual([]);
    await f.clock.advance(450);
    expect(state(f)).toMatchObject({
      note: { type: 'no-results', query: 'zzz' },
      searching: false,
      waiting: '',
    });
  });

  it('takes a key and a click made before a late answer was drawn, and none made on the query before', async () => {
    const f = makePalette();
    staticWorld(f);
    f.palette.registerProvider(resources(f));
    f.palette.open();
    f.palette.setQuery('cha');
    const drawn = state(f).frameRevision;
    await f.clock.advance(450);
    expect(rows(f).length).toBeGreaterThan(2);
    expect(state(f).frameRevision).toBe(drawn);

    f.palette.setQuery('char');
    expect(f.palette.key({ key: 'Enter', frameRevision: drawn }).result).toMatchObject({
      status: 'refused',
    });
    expect(f.palette.activate(state(f).active, undefined, drawn)).toMatchObject({
      status: 'refused',
    });
    expect(f.ran).toEqual([]);
    expect(f.tabs.ids()).toEqual([]);
  });

  it('runs the command whose name was typed to its end on the first Enter, whatever part of it was on screen', async () => {
    const names = [
      'Disconnect prod',
      'Disconnect prod-eu-legacy',
      'Toggle panel',
      'Toggle maximized panel',
      'Close tab',
      'Close window',
      'Home',
      'Reload window',
    ];
    const wrong: string[] = [];
    let ran = 0;
    let asked = 0;
    for (const name of names) {
      for (let length = 1; length < name.length; length += 1) {
        const f = makePalette();
        f.palette.registerProvider({
          id: 'host:commands',
          plugin: 'host',
          section: 'commands',
          match: () => names.map((each) => command(each, each)),
        });
        f.palette.registerProvider(resources(f, { rowsOf: (query) => [resource(query, query)] }));
        f.palette.open({ query: name.slice(0, length) });
        await f.clock.advance(300);
        f.palette.setQuery(name);
        f.palette.key({ key: 'Enter' });
        asked += 1;
        ran += f.ran.length;
        wrong.push(
          ...f.ran
            .filter(({ id }) => id !== name)
            .map(({ id }) => `${name.slice(0, length)}|${name}: ${id}`),
        );
      }
    }

    expect(wrong).toEqual([]);
    expect(ran).toBe(asked);
  });

  it.each([
    [
      'composing with an input method',
      (f: Fixture) => {
        f.palette.compositionStart();
        f.palette.setQuery('home');
        return f.palette.key({ key: 'Enter' });
      },
    ],
    [
      'on a drawing before the last key',
      (f: Fixture) => {
        const drawn = state(f).frameRevision;
        f.palette.setQuery('home');
        return f.palette.key({ key: 'Enter', frameRevision: drawn });
      },
    ],
  ])('runs nothing on Enter %s', async (_name, press) => {
    const f = makePalette();
    f.palette.registerProvider({
      id: 'host:commands',
      plugin: 'host',
      section: 'commands',
      match: () => [command('home', 'Home')],
    });
    f.palette.open({ query: 'hom' });
    press(f);
    expect(f.ran).toEqual([]);
  });

  it('stays on the row the person moved to when an answer comes below it, and is at the first row again after typing', async () => {
    const f = makePalette();
    f.palette.registerProvider({
      id: 'host:commands',
      plugin: 'host',
      section: 'commands',
      match: () => [
        command('home', 'Home'),
        command('homily', 'Homily'),
        command('homes', 'Show homes'),
      ],
    });
    f.palette.registerProvider(resources(f, { rowsOf: (query) => [resource(query, query)] }));
    f.palette.open({ query: 'hom' });
    f.palette.move(1);
    expect(activeTitle(f)).toBe('Homily');
    await f.clock.advance(450);
    expect(titles(f)).toEqual(['Home', 'Homily', 'Show homes', 'hom']);
    expect(state(f)).toMatchObject({ activeIndex: 1, focused: true });

    f.palette.setQuery('home');
    expect(state(f)).toMatchObject({ activeIndex: 0, focused: false });
  });

  /** The host's own index of observed resources, which answers in `ms`. */
  const index = (
    f: Fixture,
    ms: number,
    rowsOf: (query: string) => readonly Candidate[],
  ): Provider => ({
    ...resources(f, { plugin: 'host', id: 'host:resources', ms, rowsOf }),
    local: true,
  });

  it("shows the host's index ranked with the rest of what is in memory, and does the Enter that was pressed while it was asked", async () => {
    const f = makePalette();
    f.palette.registerProvider({
      id: 'host:commands',
      plugin: 'host',
      section: 'commands',
      match: () => [command('tools', 'Cart tools')],
    });
    f.palette.registerProvider(
      index(f, 5, (query) => (query === 'cart' ? [resource('cart', 'cart')] : [])),
    );
    f.palette.open({ query: 'car' });
    await f.clock.advance(100);
    f.palette.setQuery('cart');
    // The list of the query before is still drawn: it is not to be used, and Enter is kept.
    expect(state(f).frameCurrent).toBe(false);
    expect(f.palette.key({ key: 'Enter', frameRevision: state(f).frameRevision })).toEqual({
      handled: true,
    });
    expect(f.ran).toEqual([]);

    await f.clock.advance(TIMING.localDebounce + 5);
    expect(f.tabs.state().tabs[f.tabs.current()]?.location.route).toMatchObject({
      plugin: 'stack',
      params: { name: 'cart' },
    });
    expect(f.ran).toEqual([]);
    expect(state(f).open).toBe(false);
  });

  it('does the arrows that were pressed while the index was asked, and not the Enter that followed them on a list nobody saw', async () => {
    const f = makePalette();
    f.palette.registerProvider({
      id: 'host:commands',
      plugin: 'host',
      section: 'commands',
      match: () => [command('tools', 'Cart tools'), command('wheel', 'Cart wheel')],
    });
    f.palette.registerProvider(index(f, 5, () => []));
    f.palette.open();
    f.palette.setQuery('cart');
    f.palette.key({ key: 'ArrowDown' });
    f.palette.key({ key: 'Enter' });
    await f.clock.advance(TIMING.localDebounce + 5);
    expect(activeTitle(f)).toBe('Cart wheel');
    expect(f.ran).toEqual([]);
  });

  it('does not do a kept Enter on a place that is offered because nothing answers what was typed', async () => {
    const f = makePalette();
    f.palette.registerProvider({
      id: 'cloud:pages',
      plugin: 'cloud',
      section: 'goto',
      match: () => [page('home', 'Cloud', { kind: 'home' })],
    });
    f.palette.registerProvider(index(f, 5, () => []));
    f.palette.open();
    f.palette.setQuery('zzz');
    f.palette.key({ key: 'Enter' });
    await f.clock.advance(500);
    expect(state(f).note).toEqual({ type: 'no-results', query: 'zzz' });
    expect(titles(f)).toEqual(['Cloud']);
    expect(f.tabs.ids()).toEqual([]);
  });

  it.each([
    ['runs a command whose name the text begins', command('x', 'Cart wheel'), ['x']],
    [
      'runs no command that the text does not begin, though its words match',
      command('x', 'Empty the cart', { keywords: 'cart' }),
      [],
    ],
    [
      'runs no action on the open object, also one whose name the text begins',
      command('x', 'Cart drain', { command: { id: 'x', requireReselection: true } }),
      [],
    ],
  ])('of an Enter that was kept, %s', async (_name, candidate, ran) => {
    const f = makePalette();
    f.palette.registerProvider({
      id: 'host:commands',
      plugin: 'host',
      section: 'commands',
      match: () => [candidate],
    });
    f.palette.registerProvider(index(f, 5, () => []));
    f.palette.open();
    f.palette.setQuery('cart');
    f.palette.key({ key: 'Enter' });
    await f.clock.advance(TIMING.localDebounce + 5);
    expect(f.ran.map(({ id }) => id)).toEqual(ran);
  });

  it.each([
    [
      'the typing goes on',
      (f: Fixture) => {
        f.palette.setQuery('carts');
      },
    ],
    [
      'the palette is closed and opened again',
      (f: Fixture) => {
        f.palette.close();
        f.palette.open({ query: 'cart' });
      },
    ],
    [
      'the shell goes somewhere else',
      (f: Fixture) => {
        f.palette.refresh({ route: undefined });
      },
    ],
  ])('forgets an Enter that was kept when %s', async (_name, then) => {
    const f = makePalette();
    f.palette.registerProvider({
      id: 'host:commands',
      plugin: 'host',
      section: 'commands',
      match: () => [command('tools', 'Cart tools'), command('cartsmith', 'Cartsmith')],
    });
    f.palette.registerProvider(index(f, 5, () => []));
    f.palette.open();
    f.palette.setQuery('cart');
    f.palette.key({ key: 'Enter' });
    then(f);
    await f.clock.advance(500);
    expect(f.ran).toEqual([]);
  });

  /** A palette that shows the answer for `car`, then has `cart` typed: only the greyed rows of `car` are drawn. */
  const greyed = async (sources: ReadonlyArray<(f: Fixture) => Provider> = [resources]) => {
    const f = makePalette();
    for (const source of sources) {
      f.palette.registerProvider(source(f));
    }

    f.palette.open({ query: 'car' });
    await f.clock.advance(450);
    f.palette.setQuery('cart');
    return f;
  };
  const opened = (f: Fixture): unknown[] =>
    f.tabs.ids().map((id) => f.tabs.state().tabs[id]?.location.route.params?.name);

  it.each([
    ['Enter', false],
    ['Mod+Enter', true],
  ])(
    'keeps %s pressed on greyed rows only, and opens the first row of the answer',
    async (_name, ctrlKey) => {
      const f = await greyed();
      expect(rows(f).map((row) => row.stale)).toEqual([true, true]);
      expect(f.palette.key({ key: 'Enter', ctrlKey })).toEqual({ handled: true });
      expect(opened(f)).toEqual([]);

      await f.clock.advance(450);
      expect(opened(f)).toEqual(['cart-api']);
      expect(state(f).open).toBe(false);
    },
  );

  it.each([
    ['Enter', false, false],
    ['Mod+Enter', true, false],
    ['Enter pressed before the index answered', false, true],
  ])(
    'runs no command with a kept %s that waited for a searched answer, and runs it with the next one',
    async (_name, ctrlKey, indexed) => {
      const searched = (f: Fixture): Provider =>
        resources(f, {
          rowsOf: (query) =>
            query === 'car' ? [resource('car', 'car')] : [command('del', 'Cart: delete all')],
        });
      const f = await greyed(indexed ? [(one) => index(one, 5, () => []), searched] : [searched]);
      f.palette.key({ key: 'Enter', ctrlKey });
      await f.clock.advance(1000);
      expect(f.ran).toEqual([]);
      expect(state(f).open).toBe(true);

      f.palette.key({ key: 'Enter' });
      expect(f.ran.map(({ id }) => id)).toEqual(['del']);
    },
  );

  it('keeps an Enter pressed before the index answered, when that leaves greyed rows only', async () => {
    const f = await greyed([(one) => index(one, 5, () => []), resources]);
    expect(state(f).frameCurrent).toBe(false);
    f.palette.key({ key: 'Enter' });
    await f.clock.advance(450);
    expect(opened(f)).toEqual(['cart-api']);
  });

  it.each([
    [
      'the typing goes on',
      (f: Fixture) => {
        f.palette.setQuery('carts');
      },
    ],
    [
      'Tab takes the keyboard out of the field',
      (f: Fixture) => {
        f.palette.key({ key: 'Tab' });
      },
    ],
    [
      'an arrow is pressed',
      (f: Fixture) => {
        f.palette.key({ key: 'ArrowDown' });
      },
    ],
    [
      'the palette is closed and opened again',
      (f: Fixture) => {
        f.palette.close();
        f.palette.open({ query: 'cart' });
      },
    ],
  ])('forgets an Enter kept for greyed rows when %s', async (_name, then) => {
    const f = await greyed();
    f.palette.key({ key: 'Enter' });
    then(f);
    await f.clock.advance(1000);
    expect(opened(f)).toEqual([]);
    expect(state(f).open).toBe(true);
  });

  it('forgets an Enter kept for greyed rows when the answer has nothing', async () => {
    const f = await greyed([
      (one) =>
        resources(one, { rowsOf: (query) => (query === 'car' ? [resource('car', 'car')] : []) }),
    ]);
    f.palette.key({ key: 'Enter' });
    await f.clock.advance(1000);
    // The next answer is for other words, and the press is not for it.
    f.palette.setQuery('car');
    await f.clock.advance(1000);
    expect(opened(f)).toEqual([]);
  });

  it.each([5, 400])(
    "draws none of a source's old rows once its results are no longer to be shown, while it is asked again (%i ms)",
    async (ms) => {
      const f = makePalette();
      let access = 'before';
      f.palette.registerProvider(index(f, ms, () => [resource(access, access)]));
      f.palette.open({ query: 'e' });
      await f.clock.advance(1000);
      expect(titles(f)).toEqual(['before']);

      access = 'after';
      f.palette.refreshSource('host:resources', true);
      expect(titles(f)).toEqual([]);
      await f.clock.advance(TIMING.localWait);
      expect(titles(f)).not.toContain('before');
      await f.clock.advance(1000);
      expect(titles(f)).toEqual(['after']);
    },
  );

  it("waits no longer than a moment for the index: then memory is shown, and the index's rows come below it", async () => {
    const f = makePalette();
    f.palette.registerProvider({
      id: 'host:commands',
      plugin: 'host',
      section: 'commands',
      match: () => [command('tools', 'Cart tools')],
    });
    f.palette.registerProvider(index(f, 400, () => [resource('cart', 'cart')]));
    f.palette.open();
    f.palette.setQuery('cart');
    await f.clock.advance(TIMING.localWait - 1);
    expect(state(f).frameCurrent).toBe(false);
    await f.clock.advance(1);
    expect(state(f).frameCurrent).toBe(true);
    expect(titles(f)).toEqual(['Cart tools']);
    expect(state(f)).toMatchObject({ searching: true, waiting: '' });

    await f.clock.advance(400);
    expect(titles(f)).toEqual(['Cart tools', 'cart']);
    expect(activeTitle(f)).toBe('Cart tools');
  });
});

describe('the order of what is in memory, and what is asked', () => {
  it('opens the leading resource on Enter rather than a weaker row behind an unavailable exact match', async () => {
    const f = makePalette();
    f.palette.registerProvider({
      id: 'cloud:pages',
      plugin: 'cloud',
      section: 'goto',
      match: () => [
        page('offline', 'Cart', { unavailable: 'Connection offline' }),
        page('history', 'Old cart history'),
      ],
    });
    f.palette.registerProvider({
      ...resources(f, { plugin: 'host', id: 'host:resources', ms: 5 }),
      local: true,
    });
    f.palette.open();
    f.palette.setQuery('cart');

    await f.clock.advance(450);
    expect(titles(f)).toEqual(['cart-api', 'cart-worker', 'Old cart history', 'Cart']);
    expect(state(f)).toMatchObject({ active: rows(f)[0]?.id, activeIndex: 0, focused: false });
    expect(f.palette.key({ key: 'Enter' })).toMatchObject({
      handled: true,
      result: { status: 'opened', result: { status: 'done' } },
    });
    expect(f.tabs.state().tabs[f.tabs.current()]?.location.route).toMatchObject({
      plugin: 'stack',
      contribution: 'service',
      params: { name: 'cart-api' },
    });
  });

  it('does not use a later async row to outrank the best default choice', async () => {
    const f = makePalette();
    f.palette.registerProvider({
      id: 'host:commands',
      plugin: 'host',
      section: 'commands',
      match: () => [command('tools', 'Cart tools')],
    });
    f.palette.registerProvider(
      resources(f, {
        rowsOf: () => [resource('active', 'discardcart'), resource('archived', 'cart')],
      }),
    );
    f.palette.open();
    f.palette.setQuery('cart');

    await f.clock.advance(450);
    expect(titles(f)).toEqual(['Cart tools', 'discardcart', 'cart']);
    expect(state(f).activeIndex).toBe(0);
    expect(f.palette.key({ key: 'Enter' })).toMatchObject({
      handled: true,
      result: { status: 'ran', outcome: 'done' },
    });
    expect(f.ran.map(({ id }) => id)).toEqual(['tools']);
  });

  it('retains an explicit selection through a background refresh without reranking fixed results', async () => {
    const f = makePalette();
    const calls: Call[] = [];
    let matches = 0;
    f.palette.registerProvider({
      id: 'cloud:pages',
      plugin: 'cloud',
      section: 'goto',
      match: () => {
        matches += 1;
        return [page('charts', 'Charts')];
      },
    });
    f.palette.registerProvider({
      ...resources(f, {
        plugin: 'host',
        id: 'host:resources',
        calls,
        ms: 10,
        rowsOf: (query) =>
          calls.length === 1
            ? [resource('a', `${query}-api`)]
            : [resource('b', `${query}-worker`), resource('a', `${query}-api`)],
      }),
      local: true,
    });
    f.palette.open({ query: 'cart' });
    await f.clock.advance(300);
    expect(f.palette.focus(rows(f)[0]?.id ?? '')).toBe(true);
    const before = state(f);
    expect(f.palette.refreshSource('host:resources')).toBe(true);
    expect(state(f).rows).toEqual(before.rows);
    expect(state(f).hints).toEqual(before.hints);
    await f.clock.advance(300);
    expect(state(f)).toMatchObject({
      active: before.active,
      activeIndex: before.activeIndex,
      focused: true,
    });
    expect(titles(f)).toEqual(['cart-api', 'Charts', 'cart-worker']);
    expect(matches).toBe(1);
  });

  it.each([false, true])(
    'guards the default resource on a context refresh only if the query is unchanged (typed a new query: %s)',
    async (changed) => {
      const opened: string[] = [];
      const f = makePalette({
        openDeferred: async (ref) => {
          return () => {
            opened.push(ref);
            return { status: 'refused', reason: 'stale', message: '' };
          };
        },
      });
      let context = 'before';
      f.palette.registerProvider({
        id: 'host:observed',
        plugin: 'host',
        local: true,
        section: { id: 'observed', title: 'Resources' },
        search: async (query) =>
          after(f.clock, 300, [
            { id: context, kind: 'resource', title: `${query} ${context}`, openRef: context },
          ]),
      });
      f.palette.open({ query: 'cart' });
      await f.clock.advance(300);
      const prior = state(f);
      expect(prior.rows[prior.activeIndex]?.action).toEqual({ type: 'resolve', ref: 'before' });

      const query = changed ? 'chart' : 'cart';
      if (changed) {
        f.palette.setQuery(query);
        expect(state(f).rows).toBe(prior.rows);
      }

      context = 'after';
      expect(f.palette.refreshSource('host:observed', true)).toBe(true);
      await f.clock.advance(TIMING.localDebounce + 300);
      expect(titles(f)).toEqual([`${query} after`]);
      const { result } = f.palette.key({ key: 'Enter' });
      if (changed) {
        expect(result?.status).toBe('resolving');
        await (result?.status === 'resolving' ? result.done : undefined);
        expect(opened).toEqual(['after']);
      } else {
        expect(result?.status).toBe('refused');
        expect(opened).toEqual([]);
      }
    },
  );

  it('takes every keystroke while a provider has not answered: what is in memory is drawn for what is typed, and the answer comes after', async () => {
    const f = makePalette();
    staticWorld(f);
    const order: string[] = [];
    let release: (rows: readonly Candidate[]) => void = () => undefined;
    f.palette.registerProvider({
      id: 'stack:silent',
      plugin: 'stack',
      section: { id: 'silent', title: 'Silent' },
      search: async (query) =>
        new Promise<readonly Candidate[]>((resolve) => {
          order.push(`asked ${query}`);
          release = resolve;
        }),
    });
    f.palette.open();
    const silent = (): readonly string[] =>
      f.palette
        .getSnapshot()
        .rows.filter((row) => row.section === 'stack:silent')
        .map((row) => row.title.text);
    for (const typed of ['c', 'ca', 'car', 'cart']) {
      f.palette.setQuery(typed);
      const drawn = f.palette.getSnapshot();
      order.push(`drawn ${drawn.query}`);
      expect(drawn.rows.length).toBeGreaterThan(0);
      expect(silent()).toEqual([]);
      await f.clock.advance(TIMING.debounce);
    }

    release([resource('x', 'cart-late')]);
    await f.clock.advance(0);
    order.push('answered');
    expect(order).toEqual([
      'drawn c',
      'asked c',
      'drawn ca',
      'asked ca',
      'drawn car',
      'asked car',
      'drawn cart',
      'asked cart',
      'answered',
    ]);
    expect(silent()).toEqual(['cart-late']);
  });

  it('is asked once for fifty keystrokes 20 ms apart, and shows no row of any other query (no stale result is ever delivered)', async () => {
    const f = makePalette();
    staticWorld(f);
    const calls: Call[] = [];
    f.palette.registerProvider(resources(f, { calls }));
    f.palette.open();
    const seen: PaletteState[] = [];
    f.palette.subscribe(() => seen.push(f.palette.getSnapshot()));
    let typed = '';
    for (let key = 0; key < 50; key += 1) {
      typed += String.fromCharCode(97 + (key % 26));
      f.palette.setQuery(typed);
      await f.clock.advance(20);
    }

    expect(calls).toHaveLength(0);
    await f.clock.advance(150);
    expect(calls).toHaveLength(1);
    await f.clock.advance(300);
    expect(calls).toHaveLength(1);
    const final = f.palette.getSnapshot();
    expect(
      final.sections
        .find((section) => section.id === 'stack:resources')
        ?.rows.map((row) => row.title.text),
    ).toEqual([`${typed}-api`, `${typed}-worker`]);
    // Every frame that may be used answers the current input.
    for (const snapshot of seen.filter((entry) => entry.frameCurrent)) {
      for (const row of snapshot.rows.filter((r) => r.section === 'stack:resources')) {
        expect(row.title.text.startsWith(snapshot.frameQuery)).toBe(true);
      }
    }
  });

  it('asks again for each keystroke that follows a pause, aborts the one it supersedes, and shows only the last answer', async () => {
    const f = makePalette();
    const calls: Call[] = [];
    f.palette.registerProvider(resources(f, { calls }));
    f.palette.open();
    let typed = '';
    for (let key = 0; key < 6; key += 1) {
      typed += 'abcdef'[key] ?? '';
      f.palette.setQuery(typed);
      await f.clock.advance(200);
    }

    // Each key that followed a pause of 150 ms was asked for; the next key aborted it before it answered (it takes 300 ms). The last is still in flight.
    expect(calls.map((call) => call.query)).toEqual(['a', 'ab', 'abc', 'abcd', 'abcde', 'abcdef']);
    expect(calls.slice(0, 5).every((call) => call.signal.aborted)).toBe(true);
    expect(calls[5]?.signal.aborted).toBe(false);
    expect(titles(f)).toEqual([]);
    await f.clock.advance(300);
    expect(titles(f)).toEqual(['abcdef-api', 'abcdef-worker']);
  });

  it('shows no row of a request the query superseded, even when the provider ignores the signal and answers late', async () => {
    const f = makePalette();
    f.palette.registerProvider(resources(f, { honour: false }));
    f.palette.open();
    f.palette.setQuery('ca');
    await f.clock.advance(150);
    f.palette.setQuery('car');
    await f.clock.advance(350);
    // The answer for "ca" arrived at 450 and was thrown away; "car" is asked at 300 and answers at 600.
    expect(titles(f)).toEqual([]);
    await f.clock.advance(150);
    expect(titles(f)).toEqual(['car-api', 'car-worker']);
  });

  it('does not publish progress or an intermediate frame when a search takes several seconds', async () => {
    const f = makePalette();
    f.palette.registerProvider(resources(f, { ms: 3000 }));
    f.palette.open();
    f.palette.setQuery('cart');
    const draft = state(f);
    await f.clock.advance(2500);
    expect(state(f)).toBe(draft);
    await f.clock.advance(1000);
    expect(state(f)).toMatchObject({ frameCurrent: true, searching: false, frameQuery: 'cart' });
    expect(titles(f)).toEqual(['cart-api', 'cart-worker']);
  });

  it('asks at once when a chip is entered or the kind changes, with no debounce', async () => {
    const f = makePalette();
    const calls: Call[] = [];
    f.palette.registerProvider(resources(f, { calls }));
    f.palette.open({
      scope: seedChips({
        plugin: 'stack',
        pluginName: 'Stack',
        scope: { id: 'prod-eu', label: 'prod-eu' },
      }),
    });
    await f.clock.advance(0);
    expect(calls).toHaveLength(1);
    expect(calls[0]?.scope).toMatchObject({ plugin: 'stack', scope: { id: 'prod-eu' } });
  });

  it('asks no provider for an empty unscoped query, for the Tabs kind or for the Settings kind', async () => {
    const f = makePalette();
    const calls: Call[] = [];
    f.palette.registerProvider(resources(f, { calls }));
    f.palette.open();
    await f.clock.advance(500);
    f.palette.open();
    f.palette.setQuery('cart');
    await f.clock.advance(150);
    expect(calls).toHaveLength(1);
    f.palette.setKind('tabs');
    expect(calls[0]?.signal.aborted).toBe(true);
    await f.clock.advance(1000);
    expect(calls).toHaveLength(1);
    expect(state(f).sections).toEqual([]);
    f.palette.setKind('settings');
    await f.clock.advance(1000);
    expect(calls).toHaveLength(1);
  });

  it('settles immediately when the new query has only applicable synchronous sources', async () => {
    const f = makePalette();
    staticWorld(f);
    const calls: Call[] = [];
    f.palette.registerProvider(resources(f, { calls }));
    f.palette.open({ query: 'chart' });
    await f.clock.advance(0);
    expect(state(f)).toMatchObject({ frameCurrent: true, searching: true });
    f.palette.setKind('commands');
    expect(calls[0]?.signal.aborted).toBe(true);
    expect(state(f)).toMatchObject({
      kind: 'commands',
      frameQuery: 'chart',
      frameCurrent: true,
      searching: false,
    });
    expect(titles(f)).toEqual(['Install chart']);
  });

  it("shows a plugin's searched commands below the host's, in the kind that holds them", async () => {
    const f = makePalette();
    staticWorld(f);
    f.palette.registerProvider({
      id: 'stack:commands',
      plugin: 'stack',
      section: { id: 'commands', title: 'Actions', kind: 'commands' },
      search: async () => after(f.clock, 300, [command('chart', 'Chart')]),
    });
    f.palette.open({ kind: 'commands' });
    f.palette.setQuery('chart');
    expect(state(f)).toMatchObject({
      kind: 'commands',
      frameQuery: 'chart',
      frameCurrent: true,
      searching: true,
    });
    expect(titles(f)).toEqual(['Install chart']);
    await f.clock.advance(450);
    expect(titles(f)).toEqual(['Install chart', 'Chart']);
  });

  it("asks only the scoped plugin's providers, and not the others'", async () => {
    const f = makePalette();
    const stackCalls: Call[] = [];
    const cloudCalls: Call[] = [];
    f.palette.registerProvider(resources(f, { calls: stackCalls }));
    f.palette.registerProvider(
      resources(f, { calls: cloudCalls, id: 'cloud:names', plugin: 'cloud' }),
    );
    f.palette.open({
      scope: seedChips({
        plugin: 'stack',
        pluginName: 'Stack',
        scope: { id: 'prod-eu', label: 'prod-eu' },
      }),
      query: 'cart',
    });
    await f.clock.advance(500);
    expect(stackCalls).toHaveLength(1);
    expect(cloudCalls).toHaveLength(0);
  });
});

describe('a provider that returns five thousand rows, fails or never answers', () => {
  it('keeps the first twenty, says how many there were, and shows five in All and all twenty in Go to (S71)', async () => {
    const f = makePalette();
    const big = Array.from({ length: 5000 }, (_, index) =>
      resource(`r${String(index)}`, `cart-${String(index)}`),
    );
    f.palette.registerProvider(resources(f, { rowsOf: () => big, ms: 50 }));
    f.palette.open();
    f.palette.setQuery('cart');
    await f.clock.advance(250);
    const section = state(f).sections.find((candidate) => candidate.id === 'stack:resources');
    expect(section?.rows.filter((row) => row.kind !== 'more')).toHaveLength(5);
    expect(section?.more).toBe(15);
    expect(state(f).sources[0]).toMatchObject({
      id: 'stack:names',
      state: 'limited',
      rows: LIMITS.rowsPerProvider,
      limited: 5000,
    });
    expect(state(f).runs).toEqual([
      {
        id: 'stack:names',
        name: 'Stack · Resources',
        label: 'Resources: first 20 of 5000',
        tone: 'info',
        retry: false,
        message: '',
      },
    ]);
    f.palette.setKind('goto');
    expect(state(f)).toMatchObject({ frameCurrent: true, searching: true, rows: [] });
    await f.clock.advance(50);
    expect(rows(f).filter((row) => row.section === 'stack:resources')).toHaveLength(20);
  });

  it('says a provider that fails, with its own word and a Retry, and the others still answer', async () => {
    const f = makePalette();
    staticWorld(f);
    f.palette.registerProvider({
      id: 'stack:down',
      plugin: 'stack',
      pluginName: 'Stack',
      title: 'Resources',
      section: { id: 'resources', title: 'Resources' },
      search: async () =>
        Promise.reject(
          Object.assign(new Error('Stack is starting. Try again in a moment.'), {
            word: 'Starting',
          }),
        ),
    });
    f.palette.open();
    f.palette.setQuery('cart');
    await f.clock.advance(200);
    expect(titles(f)).toEqual(['Charts', 'Install chart']);
    expect(state(f).runs).toEqual([
      {
        id: 'stack:down',
        name: 'Stack · Resources',
        label: 'Resources: Starting',
        tone: 'error',
        retry: true,
        message: 'Stack is starting. Try again in a moment.',
      },
    ]);
    expect(state(f).sentence).toBe("2 results. 1 source didn't answer");
    expect(f.errors.map((error) => error.where)).toEqual(['search() of stack:down']);
  });

  it('times a provider out after five seconds and says so; Retry asks it again at once', async () => {
    const f = makePalette();
    let calls = 0;
    f.palette.registerProvider({
      id: 'stack:stuck',
      plugin: 'stack',
      pluginName: 'Stack',
      title: 'Resources',
      section: { id: 'resources', title: 'Resources' },
      search: async () => {
        calls += 1;
        return calls === 1
          ? new Promise<never>(() => undefined)
          : Promise.resolve(answer([resource('a', 'cart-api')]));
      },
    });
    f.palette.open();
    f.palette.setQuery('cart');
    await f.clock.advance(150 + 4999);
    expect(state(f).searching).toBe(true);
    await f.clock.advance(1);
    expect(state(f)).toMatchObject({
      searching: false,
      note: { type: 'no-results', query: 'cart' },
    });
    expect(state(f).runs[0]).toMatchObject({ label: 'Resources: Timed out', retry: true });
    expect(state(f).sources[0]).toMatchObject({ state: 'timeout', attempts: 0 });
    expect(f.palette.retry('stack:stuck')).toBe(true);
    expect(state(f)).toMatchObject({ searching: true });
    await f.clock.advance(0);
    expect(titles(f)).toEqual(['cart-api']);
    expect(state(f).sources[0]).toMatchObject({ state: 'ready', attempts: 1 });
    expect(state(f).runs).toEqual([]);
  });

  it('says partial results, and live updates that stopped, each with a Retry where retry helps (S72)', async () => {
    const f = makePalette();
    f.palette.registerProvider({
      id: 'stack:partial',
      plugin: 'stack',
      pluginName: 'Stack',
      title: 'Resources',
      section: { id: 'resources', title: 'Resources' },
      search: async () =>
        Promise.resolve(
          answer([resource('a', 'cart-api')], {
            partial: true,
            live: false,
            message: 'One connection did not answer.',
          }),
        ),
    });
    f.palette.open();
    f.palette.setQuery('cart');
    await f.clock.advance(200);
    expect(state(f).runs.map((run) => [run.id, run.label, run.tone, run.retry])).toEqual([
      ['stack:partial', 'Resources: Partial results', 'warning', true],
      ['@live', 'Live updates unavailable', 'warning', true],
    ]);
  });

  it('folds more than three runs into a count, and a list of the sources that replaces the results in place (S72)', async () => {
    const f = makePalette();
    for (const name of ['a', 'b', 'c', 'd', 'e']) {
      f.palette.registerProvider({
        id: `stack:${name}`,
        plugin: 'stack',
        pluginName: 'Stack',
        title: `Source ${name}`,
        section: { id: name, title: `Source ${name}` },
        search: async () => Promise.reject(new Error(`${name} is down`)),
      });
    }

    // Scoped to the plugin with an empty input: the sources are asked at once, and Backspace on the empty input is the way back.
    f.palette.open({
      scope: seedChips({
        plugin: 'stack',
        pluginName: 'Stack',
        scope: { id: 'prod-eu', label: 'prod-eu' },
      }),
    });
    await f.clock.advance(200);
    expect(state(f).runs).toHaveLength(5);
    expect(state(f).folded).toBe(2);
    expect(f.palette.showSources()).toBe(true);
    expect(state(f)).toMatchObject({ view: 'sources', note: undefined });
    expect(state(f).sections.map((section) => section.id)).toEqual(['sources']);
    const first = rows(f)[0];
    expect(first).toMatchObject({
      kind: 'source',
      title: { text: 'Stack · Source a' },
      word: 'Unavailable',
      action: { type: 'retry', source: 'stack:a' },
    });
    // The name says what the row shows (Unavailable), not the state the model keeps for it (Degraded): a screen reader hears the word a sighted user reads.
    expect(first?.name).toBe('Source: Stack · Source a, a is down, Unavailable');
    expect(state(f).hints).toEqual([
      { keys: 'Enter', label: 'Retry' },
      { keys: 'Escape', label: 'Back to results' },
    ]);
    // Escape, and Backspace on the empty input, go back to the results.
    expect(f.palette.key({ key: 'Escape' }).handled).toBe(true);
    expect(state(f).view).toBe('results');
    f.palette.showSources();
    expect(f.palette.key({ key: 'Backspace', target: 'input' }).handled).toBe(true);
    expect(state(f).view).toBe('results');
  });

  it('shows the current sources on explicit inspection, and goes back to the results of the search', async () => {
    const f = makePalette();
    f.palette.registerProvider(resources(f));
    f.palette.open({ query: 'cart' });
    await f.clock.advance(300);
    f.palette.setQuery('chart');
    expect(f.palette.showSources(state(f).frameRevision)).toBe(true);
    expect(state(f)).toMatchObject({
      view: 'sources',
      frameQuery: 'chart',
      frameCurrent: true,
      searching: true,
    });
    expect(rows(f)[0]).toMatchObject({ word: 'Searching…', action: { type: 'none' } });
    expect(f.palette.key({ key: 'Escape' })).toMatchObject({ handled: true });
    expect(state(f)).toMatchObject({
      view: 'results',
      frameQuery: 'chart',
      frameCurrent: true,
      total: 0,
    });
    await f.clock.advance(450);
    expect(titles(f)).toEqual(['chart-api', 'chart-worker']);
  });

  it('says the providers it did not ask when there are more than eight (S71)', async () => {
    const f = makePalette();
    const asked: string[] = [];
    for (let index = 0; index < 10; index += 1) {
      f.palette.registerProvider({
        id: `p${String(index)}:x`,
        plugin: `p${String(index)}`,
        title: `Source ${String(index)}`,
        section: { id: 'r', title: 'R' },
        search: async (query) => {
          asked.push(`p${String(index)}`);
          return Promise.resolve(
            answer([resource(`${query}${String(index)}`, `cart-${String(index)}`)]),
          );
        },
      });
    }

    f.palette.open();
    f.palette.setQuery('cart');
    await f.clock.advance(500);
    expect(asked).toHaveLength(8);
    expect(state(f).runs.at(-1)).toMatchObject({
      id: 'limit',
      label: 'Source limit: 2 not searched',
      tone: 'warning',
      retry: false,
    });
  });
});

describe('the sentence of the results', () => {
  it('is told to the live region once, when the results have settled and stayed still (S86)', async () => {
    const f = makePalette();
    staticWorld(f);
    f.palette.registerProvider(
      resources(f, {
        rowsOf: (query) =>
          query === 'cart' ? [resource('a', 'cart-api'), resource('b', 'cart-worker')] : [],
      }),
    );
    f.palette.open();
    f.palette.setQuery('cart');
    await f.clock.advance(300);
    expect(f.announced).toEqual([]);
    await f.clock.advance(150 + 300 + 100);
    expect(state(f).sentence).toBe('4 results');
    // Not before the results had been still for 450 ms: the answer came at 450, the sentence at 900.
    expect(f.announced).toEqual([]);
    await f.clock.advance(1000);
    expect(f.announced).toEqual(['4 results']);
    f.palette.setQuery('cartx');
    await f.clock.advance(2000);
    expect(f.announced.at(-1)).toBe('No results');
    f.palette.setQuery('cartx');
    await f.clock.advance(2000);
    expect(f.announced.filter((text) => text === 'No results')).toHaveLength(1);
  });

  it('does not announce a retained frame while the IME is composing', async () => {
    const f = makePalette();
    f.palette.registerProvider(resources(f));
    f.palette.open({ query: 'cart' });
    await f.clock.advance(300);
    const before = state(f);

    f.palette.compositionStart();
    f.palette.setQuery('cha');
    expect(state(f)).toMatchObject({ query: 'cha', frameQuery: 'cart', frameCurrent: false });
    expect(rows(f)).toBe(before.rows);
    expect(f.palette.key({ key: 'Enter' }).handled).toBe(false);
    await f.clock.advance(1000);
    expect(f.announced).toEqual([]);

    f.palette.compositionEnd('chart');
    await f.clock.advance(TIMING.debounce + 300 + TIMING.announce);
    expect(state(f)).toMatchObject({ query: 'chart', frameQuery: 'chart', frameCurrent: true });
    expect(f.announced).toEqual(['2 results']);
    expect(f.tabs.ids()).toEqual([]);
  });

  it('says one result, none, and the sources that did not answer', async () => {
    const f = makePalette();
    f.palette.registerProvider({
      id: 'cloud:pages',
      plugin: 'cloud',
      section: 'goto',
      match: () => [page('a', 'Alpha')],
    });
    f.palette.open();
    f.palette.setQuery('alp');
    expect(state(f).sentence).toBe('1 result');
    f.palette.setQuery('zzz');
    expect(state(f).sentence).toBe('No results');
  });
});

describe('a plugin that leaves while it is being searched (PO1)', () => {
  it('takes its request, its answers and its rows with it, and the late answer goes nowhere', async () => {
    const f = makePalette();
    staticWorld(f);
    const calls: Call[] = [];
    f.palette.registerProvider(resources(f, { calls, honour: false }));
    f.palette.open();
    f.palette.setQuery('cart');
    await f.clock.advance(150);
    expect(state(f).searching).toBe(true);
    let heard = 0;
    f.palette.subscribe(() => {
      heard += 1;
    });
    expect(f.palette.removePlugin('stack')).toBe(true);
    expect(heard).toBe(1);
    expect(calls[0]?.signal.aborted).toBe(true);
    expect(state(f)).toMatchObject({ searching: false });
    expect(titles(f)).toEqual(['Charts', 'Install chart']);
    await f.clock.advance(1000);
    expect(titles(f)).toEqual(['Charts', 'Install chart']);
    expect(heard).toBe(1);
  });

  it('drops the chips that narrowed the search to it', async () => {
    const f = makePalette();
    f.palette.registerProvider(resources(f));
    f.palette.open({
      scope: seedChips({
        plugin: 'stack',
        pluginName: 'Stack',
        scope: { id: 'prod-eu', label: 'prod-eu' },
      }),
      query: 'cart',
    });
    f.palette.removePlugin('stack');
    expect(state(f).chips).toEqual([]);
    expect(state(f).query).toBe('cart');
  });

  it('drops the complete frame and supersedes pending host searches on a privacy boundary', async () => {
    const f = makePalette();
    const calls: Call[] = [];
    let privateRows = true;
    f.palette.registerProvider({
      ...resources(f, {
        plugin: 'host',
        id: 'host:aggregate',
        honour: false,
        ms: 40,
        rowsOf: () => (privateRows ? [resource('private', 'Private object')] : []),
      }),
      local: true,
    });
    f.palette.registerProvider(resources(f, { id: 'other:names', calls, honour: false }));
    f.palette.open({ query: 'cart' });
    await f.clock.advance(300);
    expect(titles(f)).toContain('Private object');

    f.palette.setQuery('chart');
    await f.clock.advance(TIMING.debounce);
    expect(titles(f)).toContain('Private object');
    privateRows = false;
    f.palette.invalidate();
    expect(state(f)).toMatchObject({
      rows: [],
      sections: [],
      hints: [],
      active: '',
      frameCurrent: false,
      searching: true,
    });
    expect(calls[1]?.signal.aborted).toBe(true);
    await f.clock.advance(40);
    expect(titles(f)).toEqual([]);
    await f.clock.advance(260);
    expect(state(f)).toMatchObject({ frameQuery: 'chart', frameCurrent: true, searching: false });
    expect(titles(f)).toEqual(['chart-api', 'chart-worker']);
  });

  it('clears a shown recent as soon as history is cleared', async () => {
    const f = makePalette();
    f.palette.registerProvider(resources(f));
    f.palette.record({ route: { plugin: 'cloud', contribution: 'charts' }, title: 'Saved chart' });
    f.palette.open();
    expect(rows(f)[0]?.section).toBe('recent');

    expect(f.palette.clearRecents()).toBe(true);
    expect(state(f)).toMatchObject({ rows: [], recents: [] });
  });

  it('does not retain the old scope after removing its chip while a new source is pending', async () => {
    const f = makePalette();
    f.palette.registerProvider(resources(f));
    f.palette.open({
      query: 'cart',
      scope: seedChips({
        plugin: 'stack',
        pluginName: 'Stack',
        scope: { id: 'prod', label: 'Prod' },
      }),
    });
    await f.clock.advance(300);
    expect(titles(f)).toEqual(['cart-api', 'cart-worker']);
    expect(f.palette.clearChips()).toBe(true);
    expect(state(f)).toMatchObject({
      query: 'cart',
      rows: [],
      chips: [],
      frameCurrent: true,
      searching: true,
    });
    await f.clock.advance(300);
    expect(titles(f)).toEqual(['cart-api', 'cart-worker']);
  });

  it('answers for a provider that registers while the palette is open', async () => {
    const f = makePalette();
    f.palette.open();
    f.palette.setQuery('cart');
    f.palette.registerProvider(resources(f, { ms: 10 }));
    await f.clock.advance(500);
    expect(titles(f)).toEqual(['cart-api', 'cart-worker']);
  });

  it('closes cleanly: nothing is asked or answered after it', async () => {
    const f = makePalette();
    const calls: Call[] = [];
    f.palette.registerProvider(resources(f, { calls }));
    f.palette.open();
    f.palette.setQuery('cart');
    await f.clock.advance(150);
    f.palette.close();
    expect(calls[0]?.signal.aborted).toBe(true);
    expect(f.clock.pending()).toBe(0);
    await f.clock.advance(1000);
    expect(state(f).rows).toEqual([]);
    expect(f.announced).toEqual([]);
  });
});

describe('a tab of another connection, while the scope is searched', () => {
  /** Narrowed to south, with a tab of north that matches, and what south itself holds in memory. */
  const narrowed = (own: readonly Candidate[] = []): Fixture => {
    const f = makePalette({ isElsewhere: ({ route }) => route?.params?.connection === 'north' });
    f.tabs.openAll(['instances', 'volumes']);
    f.palette.registerProvider({
      id: 'host:tabs',
      plugin: 'host',
      section: 'tabs',
      title: 'Tabs',
      match: () => [
        {
          id: f.tabs.ids()[0],
          kind: 'tab',
          title: 'orders-api',
          context: 'north',
          tab: f.tabs.ids()[0],
          route: { plugin: 'stack', contribution: 'service', params: { connection: 'north' } },
        },
      ],
    });
    f.palette.registerProvider({
      id: 'stack:pages',
      plugin: 'stack',
      section: 'goto',
      title: 'Pages',
      match: () => own,
    });
    return f;
  };
  const open = (f: Fixture, query = 'orders'): void => {
    f.palette.open({
      scope: seedChips({
        plugin: 'stack',
        pluginName: 'Stack',
        scope: { id: 'south', label: 'south' },
      }),
    });
    f.palette.setQuery(query);
  };
  const foreign = (f: Fixture): string => `tabs|host:tabs|${f.tabs.ids()[0]}`;
  const ids = (f: Fixture): string[] => rows(f).map((row) => row.id);

  it('stands last under a heading of its own, is not chosen, and has a line in front of it that says the scope is searched', async () => {
    const f = narrowed();
    f.palette.registerProvider(resources(f, { ms: 600 }));
    open(f);
    await f.clock.advance(300);
    expect(state(f).sections.map(({ title }) => title)).toEqual([
      'Stack · Resources',
      'Other connections',
    ]);
    expect(rows(f)[0]).toMatchObject({ title: { text: 'Searching…' }, stale: true, inert: true });
    expect(ids(f)[1]).toBe(foreign(f));
    expect(state(f).active).toBe('');
    expect(state(f).total).toBe(1);

    await f.clock.advance(600);
    expect(titles(f)).toEqual(['orders-api', 'orders-worker', 'orders-api']);
    expect(state(f).active).toBe(ids(f)[0]);
    expect(ids(f)[2]).toBe(foreign(f));
    f.palette.key({ key: 'Enter' });
    expect(f.tabs.active()).not.toBe(f.tabs.ids()[0]);
    expect(state(f).open).toBe(false);
  });

  it('keeps an Enter for the answer of the scope, and drops it where the scope has none: the other tab is opened by an arrow and Enter', async () => {
    const f = narrowed();
    f.palette.registerProvider(resources(f, { ms: 600, rowsOf: () => [] }));
    open(f);
    await f.clock.advance(300);
    f.palette.key({ key: 'Enter' });
    await f.clock.advance(2000);
    expect(f.tabs.active()).toBe(f.tabs.ids()[1]);
    expect(state(f)).toMatchObject({ open: true, active: '' });
    expect(ids(f)).toEqual([foreign(f)]);
    f.palette.key({ key: 'Enter' });
    expect(f.tabs.active()).toBe(f.tabs.ids()[1]);
    f.palette.key({ key: 'ArrowDown' });
    f.palette.key({ key: 'Enter' });
    expect(f.tabs.active()).toBe(f.tabs.ids()[0]);
  });

  it('can be chosen by hand meanwhile, and stays the choice when the answer comes', async () => {
    const f = narrowed();
    f.palette.registerProvider(resources(f, { ms: 600 }));
    open(f);
    await f.clock.advance(300);
    f.palette.key({ key: 'ArrowDown' });
    expect(state(f).active).toBe(foreign(f));
    await f.clock.advance(600);
    expect(state(f)).toMatchObject({ active: foreign(f), focused: true });
  });

  const cannotRun = command('orders-pause', 'Pause orders', { unavailable: 'Not allowed' });
  const searches: ReadonlyArray<readonly [string, ((f: Fixture) => Provider) | undefined]> = [
    ['is not there', undefined],
    ['runs', (f) => resources(f, { ms: 60_000 })],
    ['found nothing', (f) => resources(f, { rowsOf: () => [] })],
    [
      'failed',
      (f) => ({
        ...resources(f),
        search: async () => {
          throw new Error('It is starting.');
        },
      }),
    ],
    ['timed out', (f) => resources(f, { ms: 60_000, honour: false })],
  ];
  it.each(
    searches.flatMap(([what, source]) => [
      { what, source, own: [] as readonly Candidate[], holds: 'nothing' },
      { what, source, own: [cannotRun], holds: 'only a row that cannot run' },
    ]),
  )(
    'is never what Enter opens where the search of the scope $what and the scope holds $holds; an arrow and Enter open it',
    async ({ what, source, own }) => {
      const f = narrowed(own);
      if (source !== undefined) {
        f.palette.registerProvider(source(f));
      }

      open(f);
      await f.clock.advance(what === 'timed out' ? 10_000 : 2000);
      expect(rows(f).at(-1)?.id).toBe(foreign(f));
      // While the scope is searched an Enter waits for it; then the keys say how to take what there is.
      const hints = what === 'runs' ? [] : [{ keys: 'ArrowDown', label: 'to choose' }];
      expect(state(f)).toMatchObject({ active: '', hints });
      const isKnown = own.length === 0 && (what === 'is not there' || what === 'found nothing');
      expect(state(f).nothing).toBe(isKnown ? 'Nothing in south' : '');
      expect(state(f).sections.at(-1)?.title).toBe('Other connections');
      f.palette.key({ key: 'Enter' });
      await f.clock.flush();
      expect(state(f).open).toBe(true);
      expect(f.tabs.active()).toBe(f.tabs.ids()[1]);

      f.palette.key({ key: 'ArrowUp' });
      expect(state(f).active).toBe(foreign(f));
      f.palette.key({ key: 'Enter' });
      expect(f.tabs.active()).toBe(f.tabs.ids()[0]);
    },
  );

  it('says that the scope has nothing, and what other connections have, and says it of no scope whose source did not answer', async () => {
    const f = narrowed();
    let fails = false;
    f.palette.registerProvider({
      ...resources(f),
      search: async () => {
        if (fails) {
          throw new Error('It is starting.');
        }

        return [];
      },
    });
    open(f);
    await f.clock.advance(3000);
    expect(f.announced).toEqual([
      'Nothing in south. 1 result in other connections. Down Arrow to choose',
    ]);
    fails = true;
    f.palette.setQuery('orders-a');
    await f.clock.advance(3000);
    expect(f.announced[1]).toBe(
      "1 result in other connections. 1 source didn't answer. Down Arrow to choose",
    );
  });

  it('takes no place from a row of the scope, however many of them match and however well', async () => {
    const many = (connection: string, count: number, name: string): Candidate[] =>
      Array.from({ length: count }, (_, at) => {
        const id = `${name}${String(at)}-${connection}`;
        const route = { plugin: 'stack', contribution: 'service', params: { id, connection } };
        return resource(id, id, { route });
      });
    const f = narrowed([...many('north', 20, 'orders'), ...many('south', 1, 'late orders')]);
    const found = [...many('north', 15, 'orders'), ...many('south', 1, 'older orders')];
    f.palette.registerProvider(resources(f, { rowsOf: () => found }));
    open(f);
    await f.clock.advance(1000);
    const isAway = rows(f).map((row) => row.elsewhere === true);
    const results = rows(f).filter((row) => row.kind !== 'more');
    expect(results.slice(0, 2).map((row) => row.title.text)).toEqual([
      'late orders0-south',
      'older orders0-south',
    ]);
    expect(isAway.indexOf(true)).toBeGreaterThan(isAway.lastIndexOf(false));
    expect(state(f).active).toBe(ids(f)[0]);
  });

  it('says only in All that the scope has nothing: a filter shows a part of what it has', () => {
    const f = narrowed([page('orders-list', 'All orders')]);
    open(f);
    expect(titles(f)).toEqual(['All orders', 'orders-api']);
    f.palette.setKind('tabs');
    expect(ids(f)).toEqual([foreign(f)]);
    expect(state(f)).toMatchObject({
      nothing: '',
      hints: [{ keys: 'ArrowDown', label: 'to choose' }],
      sentence: '1 result in other connections. Down Arrow to choose',
    });
  });

  it('is not chosen in the list of the tabs alone', () => {
    const f = narrowed();
    open(f);
    f.palette.setKind('tabs');
    expect(ids(f)).toEqual([foreign(f)]);
    expect(state(f).sections.map(({ title }) => title)).toEqual(['Other connections']);
    expect(state(f).active).toBe('');
  });

  it('stands under what the scope has in memory too, with no line for what is searched', async () => {
    const f = narrowed([page('orders-list', 'All orders')]);
    f.palette.registerProvider(resources(f, { ms: 600 }));
    open(f);
    await f.clock.advance(300);
    expect(titles(f)).toEqual(['All orders', 'orders-api']);
    expect(state(f).active).toBe(ids(f)[0]);
  });

  it('is not chosen when a source failed, nor while it is asked again, nor once it has answered', async () => {
    let fails = true;
    const f = narrowed();
    f.palette.registerProvider({
      ...resources(f),
      search: async (query) => {
        await after(f.clock, 300, undefined);
        if (fails) {
          throw new Error('It is starting.');
        }

        return [resource('a', `${query}-of-south`)];
      },
    });
    open(f);
    await f.clock.advance(1000);
    expect(state(f).active).toBe('');
    fails = false;
    f.palette.retry('stack:names');
    expect(state(f).active).toBe('');
    expect(rows(f)[0]).toMatchObject({ title: { text: 'Searching…' } });
    await f.clock.advance(1000);
    expect(titles(f)).toEqual(['orders-of-south', 'orders-api']);
    expect(state(f).active).toBe(ids(f)[0]);
  });

  it("stays as it is while the host's index looks again by itself, and gives way to what that finds", async () => {
    let found: readonly Candidate[] = [];
    const f = narrowed();
    f.palette.registerProvider({
      ...resources(f, { id: 'host:seen', plugin: 'host' }),
      local: true,
      search: async () => after(f.clock, 20, found),
    });
    open(f);
    await f.clock.advance(1000);
    expect(state(f).active).toBe('');
    found = [resource('a', 'orders-of-south')];
    f.palette.refreshSource('host:seen');
    expect(ids(f)).toEqual([foreign(f)]);
    expect(state(f).active).toBe('');
    expect(state(f).nothing).toBe('Nothing in south');
    await f.clock.advance(1000);
    expect(titles(f)).toEqual(['orders-of-south', 'orders-api']);
    expect(state(f).active).toBe(ids(f)[0]);
  });
});
