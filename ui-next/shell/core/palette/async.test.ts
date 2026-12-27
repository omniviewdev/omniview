import { describe, expect, it } from 'vitest';
import { seedChips } from './store';
import { after, answer, command, makePalette, page, resource, type Fixture } from './testing';
import { LIMITS, TIMING, type Candidate, type PaletteState, type Provider, type SearchScope } from './types';

// A typed query is immediate; its result frame is not. Only an entire current response can replace the prior response.

type Call = { readonly query: string; readonly scope: SearchScope; readonly signal: AbortSignal; readonly at: number };

const state = (f: Fixture): PaletteState => f.palette.getSnapshot();
const rows = (f: Fixture): PaletteState['rows'] => state(f).rows;
const titles = (f: Fixture): string[] => rows(f).map((row) => row.title.text);
const sections = (f: Fixture): string[] => state(f).sections.map((section) => section.id);

/** The objects of a connection, asked on demand: takes `ms` of the clock and answers `<query>-api` and `<query>-worker`, or what `rowsOf` says. */
function resources(f: Fixture, options: { readonly ms?: number; readonly calls?: Call[]; readonly honour?: boolean; readonly rowsOf?: (query: string) => readonly Candidate[]; readonly id?: string; readonly plugin?: string } = {}): Provider {
  const { ms = 300, calls = [], honour = true, id = 'stack:names', plugin = 'stack' } = options;
  const rowsOf = options.rowsOf ?? ((query: string) => [resource(`${query}-api`, `${query}-api`), resource(`${query}-worker`, `${query}-worker`)]);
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
  f.palette.registerProvider({ id: 'cloud:pages', plugin: 'cloud', pluginName: 'Cloud', section: 'goto', title: 'Pages', match: () => [page('charts', 'Charts', { context: 'Helm' })] });
  f.palette.registerProvider({ id: 'host:commands', plugin: 'host', pluginName: 'Omniview', section: 'commands', title: 'Commands', match: () => [command('install', 'Install chart')] });
};

describe('settled result frames', () => {
  it('publishes input immediately, but waits for the async answer before showing even the matching static rows', async () => {
    const f = makePalette();
    staticWorld(f);
    const calls: Call[] = [];
    f.palette.registerProvider(resources(f, { calls }));
    f.palette.open();
    const prior = state(f);
    f.palette.setQuery('cart');
    expect(state(f)).toMatchObject({ query: 'cart', frameQuery: '', frameCurrent: false, searching: true });
    expect(rows(f)).toBe(prior.rows);
    expect(state(f).note).toBe(prior.note);
    expect(calls).toHaveLength(0);

    await f.clock.advance(150);
    expect(calls[0]).toMatchObject({ query: 'cart', at: 150 });
    expect(rows(f)).toBe(prior.rows);
    await f.clock.advance(300);
    expect(state(f)).toMatchObject({ frameQuery: 'cart', frameCurrent: true, searching: false, focused: false });
    expect(sections(f)).toEqual(['stack:resources', 'goto', 'commands']);
    expect(titles(f)).toEqual(['cart-api', 'cart-worker', 'Charts', 'Install chart']);
    expect(rows(f)[state(f).activeIndex]?.title.text).toBe('cart-api');
  });

  it('swaps rows, selection, source runs and hints in one publication after the slowest source settles', async () => {
    const f = makePalette();
    let matches = 0;
    f.palette.registerProvider({
      id: 'host:commands', plugin: 'host', section: 'commands',
      match: () => {
        matches += 1;
        return [command('install', 'Install chart')];
      },
    });
    f.palette.registerProvider({
      ...resources(f),
      search: async (query) => after(f.clock, 20, answer([resource(query, query, { into: { kind: 'resource', id: query, label: query } })],
        query === 'cart' ? { partial: true, coverage: 'Limited coverage' } : {})),
    });
    f.palette.registerProvider(resources(f, { id: 'other:names', ms: 300 }));
    f.palette.open({ query: 'cart' });
    await f.clock.advance(300);
    const selected = rows(f).find((row) => row.kind === 'command');
    expect(f.palette.focus(selected?.id ?? '')).toBe(true);
    const prior = state(f);
    expect(prior.hints).toEqual([{ keys: 'Enter', label: 'Run' }]);
    expect(prior.runs[0]?.label).toContain('Limited coverage');

    const publications: PaletteState[] = [];
    f.palette.subscribe(() => publications.push(state(f)));
    f.palette.setQuery('chart');
    const retained = state(f);
    expect(retained).toMatchObject({
      query: 'chart', frameQuery: 'cart', frameRevision: prior.frameRevision, frameCurrent: false,
      active: prior.active, activeIndex: prior.activeIndex, focused: true, searching: true,
    });
    expect(retained.rows).toBe(prior.rows);
    expect(retained.sections).toBe(prior.sections);
    expect(retained.runs).toBe(prior.runs);
    expect(retained.hints).toBe(prior.hints);
    expect(f.palette.focus(prior.rows[0]?.id ?? '', prior.frameRevision)).toBe(false);
    expect(f.palette.move(1)).toBe(false);
    expect(f.palette.enter(prior.rows.find((row) => row.into !== undefined)?.id, prior.frameRevision)).toBe(false);
    expect(f.palette.activate(prior.active, 'background', prior.frameRevision)).toMatchObject({ status: 'refused' });
    expect(f.palette.key({ key: 'Enter', frameRevision: prior.frameRevision })).toMatchObject({ handled: true, result: { status: 'refused' } });

    await f.clock.advance(TIMING.debounce + 20);
    expect(state(f)).toBe(retained);
    expect(publications).toEqual([retained]);
    // The sources in memory were asked once for what is typed: whether the frame on screen still answers it.
    expect(matches).toBe(2);
    await f.clock.advance(280);
    const settled = state(f);
    expect(publications).toEqual([retained, settled]);
    expect(settled).toMatchObject({ frameQuery: 'chart', frameCurrent: true, searching: false, focused: false, runs: [] });
    expect(settled.frameRevision).toBeGreaterThan(prior.frameRevision);
    expect(titles(f)).toEqual(['chart', 'chart-api', 'chart-worker', 'Install chart']);
    expect(settled.hints[0]).toEqual({ keys: 'Enter', label: 'Open' });
    expect(matches).toBe(2);
    expect(f.ran).toEqual([]);
    expect(f.tabs.ids()).toEqual([]);

    // The command kept its ID. A delayed click or key from the previous rendering must still fail.
    expect(f.palette.activate(prior.active, undefined, prior.frameRevision)).toMatchObject({ status: 'refused' });
    expect(f.palette.key({ key: 'Enter', frameRevision: prior.frameRevision }).result).toMatchObject({ status: 'refused' });
    expect(f.ran).toEqual([]);
    // Holding the original Enter over settlement still cannot act without a new press.
    expect(f.palette.key({ key: 'Enter', repeat: true, frameRevision: settled.frameRevision })).toEqual({ handled: true });
    expect(f.tabs.ids()).toEqual([]);
    expect(f.palette.focus(prior.active, settled.frameRevision)).toBe(true);
    expect(f.palette.key({ key: 'Enter', frameRevision: settled.frameRevision }).result).toMatchObject({ status: 'ran' });
    expect(f.ran.map(({ id }) => id)).toEqual(['install']);
  });

  /** Home, a second command that says home, and objects that take 300 ms: what a person sees after `hom`, and then types one letter more. */
  async function homePending(): Promise<Fixture> {
    const f = makePalette();
    f.palette.registerProvider({ id: 'host:commands', plugin: 'host', section: 'commands', match: () => [command('home', 'Home'), command('homes', 'Show homes'), command('homily', 'Homily')] });
    f.palette.registerProvider(resources(f, { rowsOf: (query) => [resource(query, query)] }));
    f.palette.open({ query: 'hom' });
    await f.clock.advance(300);
    f.palette.focus(rows(f).at(-1)!.id);
    f.palette.setQuery('home');
    return f;
  }

  it('goes on with the first row when it answers the longer word too: it is active while the sources are asked, and Enter runs it', async () => {
    const f = makePalette();
    f.palette.registerProvider({ id: 'host:commands', plugin: 'host', section: 'commands', match: () => [command('home', 'Home')] });
    f.palette.registerProvider(resources(f, { rowsOf: () => [] }));
    f.palette.open({ query: 'hom' });
    await f.clock.advance(300);
    f.palette.setQuery('home');

    const home = rows(f)[0];
    expect(state(f)).toMatchObject({ frameQuery: 'hom', frameCurrent: false, searching: true, active: home.id, activeIndex: 0, focused: false });
    expect(f.palette.key({ key: 'Enter', frameRevision: state(f).frameRevision }).result).toMatchObject({ status: 'ran' });
    expect(f.ran.map(({ id }) => id)).toEqual(['home']);
  });

  it('runs nothing on Enter while the first row stands for an earlier query, then or later', async () => {
    const f = await homePending();

    // The object that `hom` found leads, and nobody knows yet whether it answers `home`.
    expect(rows(f)[0].kind).toBe('resource');
    expect(f.palette.key({ key: 'Enter' }).result).toMatchObject({ status: 'refused' });
    await f.clock.advance(450);
    expect(state(f)).toMatchObject({ frameQuery: 'home', frameCurrent: true, activeIndex: 0, focused: false });
    expect(f.ran).toEqual([]);
    expect(f.tabs.ids()).toEqual([]);
  });

  it.each([
    ['the same source', (f: Fixture) => {
      f.palette.registerProvider({ id: 'host:commands', plugin: 'host', section: 'commands', match: (query) => [command('legacy', 'Disconnect prod-eu-legacy', { order: 1 }), ...(query === 'disc' ? [] : [command('prod', 'Disconnect prod', { order: 2 })])] });
    }],
    ['another source', (f: Fixture) => {
      f.palette.registerProvider({ id: 'host:commands', plugin: 'host', section: 'commands', match: () => [command('legacy', 'Disconnect prod-eu-legacy')] });
      f.palette.registerProvider({ id: 'cloud:pages', plugin: 'cloud', section: 'goto', match: (query) => (query === 'disc' ? [] : [page('prod', 'Disconnect prod')]) });
    }],
  ])('blocks the first row, though it still answers, where %s in memory gives a better one for the longer query', async (_name, register) => {
    const f = makePalette();
    register(f);
    f.palette.registerProvider(resources(f, { rowsOf: () => [] }));
    f.palette.open({ query: 'disc' });
    await f.clock.advance(300);
    expect(titles(f)).toEqual(['Disconnect prod-eu-legacy']);
    f.palette.setQuery('disconnect prod');

    expect(f.palette.key({ key: 'Enter' }).result).toMatchObject({ status: 'refused' });
    expect(f.ran).toEqual([]);
    await f.clock.advance(450);
    expect(titles(f)[0]).toBe('Disconnect prod');
  });

  it.each([
    ['opens it', true, ['Home'], []],
    ['says why not', false, [], ['This observed resource is no longer available.']],
  ])('looks up a resource in memory from a retained frame, and %s though the sources are still asked', async (_name, there, opened, said) => {
    const f: Fixture = makePalette({ openDeferred: async () => (there ? () => f.tabs.store.open({ route: { plugin: 'cloud', contribution: 'instances' } }, { how: 'smart', source: 'search' }) : undefined) });
    f.palette.registerProvider({ id: 'host:seen', plugin: 'host', section: 'goto', match: () => [{ id: 'home', kind: 'resource', title: 'Home', openRef: 'ref-home' }] });
    f.palette.registerProvider(resources(f, { rowsOf: () => [] }));
    f.palette.open({ query: 'hom' });
    await f.clock.advance(300);
    f.palette.setQuery('home');

    expect(f.palette.key({ key: 'Enter' }).result).toMatchObject({ status: 'resolving' });
    await f.clock.flush();

    expect(state(f).open).toBe(!there);
    expect(f.tabs.ids()).toHaveLength(opened.length);
    expect(f.announced).toEqual(said);
    expect(state(f).running).toBe('');
  });

  it('runs the command whose name was typed to its end, or none, whatever part of it the results on screen are of', async () => {
    const names = ['Disconnect prod', 'Disconnect prod-eu-legacy', 'Toggle panel', 'Toggle maximized panel', 'Close tab', 'Close window', 'Home', 'Reload window'];
    const wrong: string[] = [];
    let ran = 0;
    for (const name of names) {
      for (let length = 1; length < name.length; length += 1) {
        const f = makePalette();
        f.palette.registerProvider({ id: 'host:commands', plugin: 'host', section: 'commands', match: () => names.map((each) => command(each, each)) });
        f.palette.registerProvider(resources(f, { rowsOf: () => [] }));
        f.palette.open({ query: name.slice(0, length) });
        await f.clock.advance(300);
        f.palette.setQuery(name);
        f.palette.key({ key: 'Enter' });
        ran += f.ran.length;
        wrong.push(...f.ran.filter(({ id }) => id !== name).map(({ id }) => `${name.slice(0, length)}|${name}: ${id}`));
      }
    }

    expect(wrong).toEqual([]);
    expect(ran).toBeGreaterThan(50);
  });

  it.each([
    ['of a rendering before it', { frame: -1 }],
    ['while the IME is composing', { composing: true }],
    ['on a command that has to be chosen again', { guarded: true }],
  ])('runs nothing on Enter in a retained frame %s', async (_name, { frame = 0, composing = false, guarded = false }: { readonly frame?: number; readonly composing?: boolean; readonly guarded?: boolean }) => {
    const f = makePalette();
    f.palette.registerProvider({ id: 'host:commands', plugin: 'host', section: 'commands', match: () => [command('home', 'Home', { command: { id: 'home', requireReselection: guarded } })] });
    f.palette.registerProvider(resources(f, { rowsOf: () => [] }));
    f.palette.open({ query: 'hom' });
    await f.clock.advance(300);
    if (composing) {
      f.palette.compositionStart();
    }

    f.palette.setQuery('home');
    expect(state(f)).toMatchObject({ frameCurrent: false, activeIndex: 0 });
    f.palette.key({ key: 'Enter', frameRevision: state(f).frameRevision + frame });
    if (frame === 0) {
      expect(state(f).still.size).toBe(0);
    }

    expect(f.ran).toEqual([]);
  });

  it('is at the first row again after typing, moves among the rows that still answer, and stays on the item when a late answer comes above it', async () => {
    const f = makePalette();
    f.palette.registerProvider({ id: 'host:commands', plugin: 'host', section: 'commands', match: () => [command('home', 'Home'), command('homily', 'Homily'), command('homes', 'Show homes')] });
    f.palette.registerProvider(resources(f, { rowsOf: (query) => (query === 'home' ? [resource('home', 'home')] : []) }));
    f.palette.open({ query: 'hom' });
    await f.clock.advance(300);
    expect(titles(f)).toEqual(['Home', 'Homily', 'Show homes']);
    f.palette.move(1);
    f.palette.setQuery('home');
    expect(state(f)).toMatchObject({ activeIndex: 0, focused: false });

    // Homily does not answer `home`.
    expect(f.palette.focus(rows(f)[1].id)).toBe(false);
    expect(f.palette.move(1)).toBe(true);
    expect(rows(f)[state(f).activeIndex].title.text).toBe('Show homes');
    f.palette.move(1);
    expect(state(f).activeIndex).toBe(0);
    f.palette.move(-1);
    expect(rows(f)[state(f).activeIndex].title.text).toBe('Show homes');
    await f.clock.advance(450);

    expect(titles(f)).toEqual(['home', 'Home', 'Show homes']);
    expect(state(f)).toMatchObject({ frameCurrent: true, activeIndex: 2, focused: true });
    expect(f.palette.key({ key: 'Enter' }).result).toMatchObject({ status: 'ran' });
    expect(f.ran.map(({ id }) => id)).toEqual(['homes']);
  });

  it('opens the leading resource on Enter rather than a weaker row behind an unavailable exact match', async () => {
    const f = makePalette();
    f.palette.registerProvider({
      id: 'cloud:pages', plugin: 'cloud', section: 'goto',
      match: () => [page('offline', 'Cart', { unavailable: 'Connection offline' }), page('history', 'Old cart history')],
    });
    f.palette.registerProvider(resources(f));
    f.palette.open();
    f.palette.setQuery('cart');
    expect(titles(f)).toEqual([]);

    await f.clock.advance(450);
    expect(titles(f)).toEqual(['cart-api', 'cart-worker', 'Old cart history', 'Cart']);
    expect(state(f)).toMatchObject({ active: rows(f)[0]?.id, activeIndex: 0, focused: false });
    expect(f.palette.key({ key: 'Enter' })).toMatchObject({ handled: true, result: { status: 'opened', result: { status: 'done' } } });
    expect(f.tabs.state().tabs[f.tabs.current()]?.location.route).toMatchObject({
      plugin: 'stack', contribution: 'service', params: { name: 'cart-api' },
    });
  });

  it('does not use a later async row to outrank the best default choice', async () => {
    const f = makePalette();
    f.palette.registerProvider({
      id: 'host:commands', plugin: 'host', section: 'commands',
      match: () => [command('tools', 'Cart tools')],
    });
    f.palette.registerProvider(resources(f, { rowsOf: () => [resource('active', 'discardcart'), resource('archived', 'cart')] }));
    f.palette.open();
    f.palette.setQuery('cart');

    await f.clock.advance(450);
    expect(titles(f)).toEqual(['Cart tools', 'discardcart', 'cart']);
    expect(state(f).activeIndex).toBe(0);
    expect(f.palette.key({ key: 'Enter' })).toMatchObject({ handled: true, result: { status: 'ran', outcome: 'done' } });
    expect(f.ran.map(({ id }) => id)).toEqual(['tools']);
  });

  it('retains an explicit selection through a background refresh without reranking fixed results', async () => {
    const f = makePalette();
    const calls: Call[] = [];
    let matches = 0;
    f.palette.registerProvider({ id: 'cloud:pages', plugin: 'cloud', section: 'goto', match: () => {
      matches += 1;
      return [page('charts', 'Charts')];
    } });
    f.palette.registerProvider({ ...resources(f, {
      plugin: 'host', id: 'host:resources', calls,
      rowsOf: (query) => calls.length === 1 ? [resource('a', `${query}-api`)] : [resource('b', `${query}-worker`), resource('a', `${query}-api`)],
    }), local: true });
    f.palette.open({ query: 'cart' });
    await f.clock.advance(300);
    expect(f.palette.focus(rows(f)[0]?.id ?? '')).toBe(true);
    const before = state(f);
    expect(f.palette.refreshSource('host:resources')).toBe(true);
    expect(state(f).rows).toBe(before.rows);
    expect(state(f).hints).toBe(before.hints);
    await f.clock.advance(300);
    expect(state(f)).toMatchObject({ active: before.active, activeIndex: before.activeIndex, focused: true });
    expect(titles(f)).toEqual(['cart-api', 'Charts', 'cart-worker']);
    expect(matches).toBe(1);
  });

  it.each([false, true])('guards the default resource on a context refresh only if the query is unchanged (typed a new query: %s)', async (changed) => {
    const opened: string[] = [];
    const f = makePalette({ openDeferred: async (ref) => {
      return () => {
        opened.push(ref);
        return { status: 'noop' };
      };
    } });
    let context = 'before';
    f.palette.registerProvider({
      id: 'host:observed', plugin: 'host', local: true, section: { id: 'observed', title: 'Resources' },
      search: async (query) => after(f.clock, 300, [{ id: context, kind: 'resource', title: `${query} ${context}`, openRef: context }]),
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
    expect(final.sections.find((section) => section.id === 'stack:resources')?.rows.map((row) => row.title.text)).toEqual([`${typed}-api`, `${typed}-worker`]);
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
    f.palette.open({ scope: seedChips({ plugin: 'stack', pluginName: 'Stack', scope: { id: 'prod-eu', label: 'prod-eu' } }) });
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
    expect(state(f)).toMatchObject({ frameCurrent: false, searching: true });
    f.palette.setKind('commands');
    expect(calls[0]?.signal.aborted).toBe(true);
    expect(state(f)).toMatchObject({ kind: 'commands', frameQuery: 'chart', frameCurrent: true, searching: false });
    expect(titles(f)).toEqual(['Install chart']);
  });

  it('waits for asynchronous command results when the provider belongs to that kind', async () => {
    const f = makePalette();
    staticWorld(f);
    f.palette.registerProvider({
      id: 'stack:commands', plugin: 'stack',
      section: { id: 'commands', title: 'Actions', kind: 'commands' },
      search: async () => after(f.clock, 300, [command('chart', 'Chart')]),
    });
    f.palette.open({ kind: 'commands' });
    const initial = rows(f);
    f.palette.setQuery('chart');
    expect(state(f)).toMatchObject({ query: 'chart', frameCurrent: false });
    expect(rows(f)).toBe(initial);
    await f.clock.advance(450);
    expect(state(f)).toMatchObject({ kind: 'commands', frameQuery: 'chart', frameCurrent: true });
    expect(titles(f)).toEqual(['Chart', 'Install chart']);
  });

  it('asks only the scoped plugin\'s providers, and not the others\'', async () => {
    const f = makePalette();
    const stackCalls: Call[] = [];
    const cloudCalls: Call[] = [];
    f.palette.registerProvider(resources(f, { calls: stackCalls }));
    f.palette.registerProvider(resources(f, { calls: cloudCalls, id: 'cloud:names', plugin: 'cloud' }));
    f.palette.open({ scope: seedChips({ plugin: 'stack', pluginName: 'Stack', scope: { id: 'prod-eu', label: 'prod-eu' } }), query: 'cart' });
    await f.clock.advance(500);
    expect(stackCalls).toHaveLength(1);
    expect(cloudCalls).toHaveLength(0);
  });
});

describe('a provider that returns five thousand rows, fails or never answers', () => {
  it('keeps the first twenty, says how many there were, and shows five in All and all twenty in Go to (S71)', async () => {
    const f = makePalette();
    const big = Array.from({ length: 5000 }, (_, index) => resource(`r${String(index)}`, `cart-${String(index)}`));
    f.palette.registerProvider(resources(f, { rowsOf: () => big, ms: 50 }));
    f.palette.open();
    f.palette.setQuery('cart');
    await f.clock.advance(250);
    const section = state(f).sections.find((candidate) => candidate.id === 'stack:resources');
    expect(section?.rows.filter((row) => row.kind !== 'more')).toHaveLength(5);
    expect(section?.more).toBe(15);
    expect(state(f).sources[0]).toMatchObject({ id: 'stack:names', state: 'limited', rows: LIMITS.rowsPerProvider, limited: 5000 });
    expect(state(f).runs).toEqual([{ id: 'stack:names', name: 'Stack · Resources', label: 'Resources: first 20 of 5000', tone: 'info', retry: false, message: '' }]);
    f.palette.setKind('goto');
    expect(state(f)).toMatchObject({ frameCurrent: false, searching: true, rows: [] });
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
      search: async () => Promise.reject(Object.assign(new Error('Stack is starting. Try again in a moment.'), { word: 'Starting' })),
    });
    f.palette.open();
    f.palette.setQuery('cart');
    await f.clock.advance(200);
    expect(titles(f)).toEqual(['Charts', 'Install chart']);
    expect(state(f).runs).toEqual([{ id: 'stack:down', name: 'Stack · Resources', label: 'Resources: Starting', tone: 'error', retry: true, message: 'Stack is starting. Try again in a moment.' }]);
    expect(state(f).sentence).toBe('2 results. 1 source didn\'t answer');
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
        return calls === 1 ? new Promise<never>(() => undefined) : Promise.resolve(answer([resource('a', 'cart-api')]));
      },
    });
    f.palette.open();
    f.palette.setQuery('cart');
    await f.clock.advance(150 + 4999);
    expect(state(f).searching).toBe(true);
    await f.clock.advance(1);
    expect(state(f)).toMatchObject({ searching: false, note: { type: 'no-results', query: 'cart' } });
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
      search: async () => Promise.resolve(answer([resource('a', 'cart-api')], { partial: true, live: false, message: 'One connection did not answer.' })),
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
    f.palette.open({ scope: seedChips({ plugin: 'stack', pluginName: 'Stack', scope: { id: 'prod-eu', label: 'prod-eu' } }) });
    await f.clock.advance(200);
    expect(state(f).runs).toHaveLength(5);
    expect(state(f).folded).toBe(2);
    expect(f.palette.showSources()).toBe(true);
    expect(state(f)).toMatchObject({ view: 'sources', note: undefined });
    expect(state(f).sections.map((section) => section.id)).toEqual(['sources']);
    const first = rows(f)[0];
    expect(first).toMatchObject({ kind: 'source', title: { text: 'Stack · Source a' }, word: 'Unavailable', action: { type: 'retry', source: 'stack:a' } });
    // The name says what the row shows (Unavailable), not the state the model keeps for it (Degraded): a screen reader hears the word a sighted user reads.
    expect(first?.name).toBe('Source: Stack · Source a, a is down, Unavailable');
    expect(state(f).hints).toEqual([{ keys: 'Enter', label: 'Retry' }, { keys: 'Escape', label: 'Back to results' }]);
    // Escape, and Backspace on the empty input, go back to the results.
    expect(f.palette.key({ key: 'Escape' }).handled).toBe(true);
    expect(state(f).view).toBe('results');
    f.palette.showSources();
    expect(f.palette.key({ key: 'Backspace', target: 'input' }).handled).toBe(true);
    expect(state(f).view).toBe('results');
  });

  it('shows the current sources on explicit inspection without replacing the retained results frame', async () => {
    const f = makePalette();
    f.palette.registerProvider(resources(f));
    f.palette.open({ query: 'cart' });
    await f.clock.advance(300);
    const prior = state(f);
    f.palette.setQuery('chart');
    expect(f.palette.showSources(prior.frameRevision)).toBe(true);
    expect(state(f)).toMatchObject({ view: 'sources', frameQuery: 'chart', frameCurrent: true, searching: true });
    expect(rows(f)[0]).toMatchObject({ word: 'Searching…', action: { type: 'none' } });
    expect(f.palette.key({ key: 'Escape' })).toMatchObject({ handled: true });
    expect(state(f)).toMatchObject({ view: 'results', frameQuery: 'cart', frameCurrent: false });
    expect(state(f).rows).toBe(prior.rows);
    expect(state(f).hints).toBe(prior.hints);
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
          return Promise.resolve(answer([resource(`${query}${String(index)}`, `cart-${String(index)}`)]));
        },
      });
    }

    f.palette.open();
    f.palette.setQuery('cart');
    await f.clock.advance(500);
    expect(asked).toHaveLength(8);
    expect(state(f).runs.at(-1)).toMatchObject({ id: 'limit', label: 'Source limit: 2 not searched', tone: 'warning', retry: false });
  });
});

describe('the sentence of the results', () => {
  it('is told to the live region once, when the results have settled and stayed still (S86)', async () => {
    const f = makePalette();
    staticWorld(f);
    f.palette.registerProvider(resources(f, { rowsOf: (query) => (query === 'cart' ? [resource('a', 'cart-api'), resource('b', 'cart-worker')] : []) }));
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
    f.palette.registerProvider({ id: 'cloud:pages', plugin: 'cloud', section: 'goto', match: () => [page('a', 'Alpha')] });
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
    f.palette.open({ scope: seedChips({ plugin: 'stack', pluginName: 'Stack', scope: { id: 'prod-eu', label: 'prod-eu' } }), query: 'cart' });
    f.palette.removePlugin('stack');
    expect(state(f).chips).toEqual([]);
    expect(state(f).query).toBe('cart');
  });

  it('drops the complete frame and supersedes pending host searches on a privacy boundary', async () => {
    const f = makePalette();
    const calls: Call[] = [];
    let privateRows = true;
    f.palette.registerProvider({
      ...resources(f, { plugin: 'host', id: 'host:aggregate', honour: false, ms: 40,
        rowsOf: () => privateRows ? [resource('private', 'Private object')] : [] }),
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
    expect(state(f)).toMatchObject({ rows: [], sections: [], hints: [], active: '', frameCurrent: false, searching: true });
    expect(calls[1]?.signal.aborted).toBe(true);
    await f.clock.advance(40);
    expect(titles(f)).toEqual([]);
    await f.clock.advance(260);
    expect(state(f)).toMatchObject({ frameQuery: 'chart', frameCurrent: true, searching: false });
    expect(titles(f)).toEqual(['chart-api', 'chart-worker']);
  });

  it('clears a retained recent as soon as history is cleared', async () => {
    const f = makePalette();
    f.palette.registerProvider(resources(f));
    f.palette.record({ route: { plugin: 'cloud', contribution: 'charts' }, title: 'Saved chart' });
    f.palette.open();
    const prior = state(f);
    expect(prior.rows[0]?.section).toBe('recent');

    f.palette.setQuery('chart');
    expect(state(f).rows).toBe(prior.rows);
    expect(f.palette.clearRecents()).toBe(true);
    expect(state(f)).toMatchObject({ rows: [], recents: [], frameCurrent: false, searching: true });
    await f.clock.advance(450);
    expect(titles(f)).toEqual(['chart-api', 'chart-worker']);
  });

  it('does not retain the old scope after removing its chip while a new source is pending', async () => {
    const f = makePalette();
    f.palette.registerProvider(resources(f));
    f.palette.open({ query: 'cart', scope: seedChips({ plugin: 'stack', pluginName: 'Stack', scope: { id: 'prod', label: 'Prod' } }) });
    await f.clock.advance(300);
    expect(titles(f)).toEqual(['cart-api', 'cart-worker']);
    expect(f.palette.clearChips()).toBe(true);
    expect(state(f)).toMatchObject({ query: 'cart', rows: [], chips: [], frameCurrent: false, searching: true });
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
