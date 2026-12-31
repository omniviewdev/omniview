import { VisualSourceProvider } from '@omniviewdev/kit';
import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Profiler } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fakeVisuals } from '../../../shell/testingVisuals';
import {
  Home,
  type HomeConnectionGroup,
  type HomeConnectionRow,
  type HomeEntry,
  type HomeFolder,
  type HomeProps,
  type HomeShelf,
} from './Home';
import { rowOfMenu } from './homeRows';
import type { Need } from './needs';
import { showApp } from './showApp';

// The Home page on its own: plain data in, what was chosen out. jsdom lays nothing out, so which columns stand and whether there is room beside the list is said by the width that a test gives the page. The rows are made by the host (`homeModel.ts`), and the menu, the Retry and the announcements are the
// host's (`homePage.tsx`, `homePage.test.tsx`); here they are invented, and so are the plugins.

const entry = (id: string, label: string, state?: string): HomeEntry => ({
  id,
  label,
  icon: 'box',
  tone: 'blue',
  state,
});
/** A connection of the plugin `acme` unless `over` says another. Its id is the plugin and the key: all Home needs of an id is that it is one string for one record. */
const connection = (
  key: string,
  name: string,
  over: Partial<HomeConnectionRow> = {},
): HomeConnectionRow => {
  const plugin = over.plugin ?? 'acme';
  return {
    id: `${plugin}/${key}`,
    plugin,
    key,
    app: plugin === 'beta' ? 'Beta' : 'Acme',
    name,
    identity: connectionIdentity({ plugin, key, name }),
    role: 'healthy',
    word: 'Connected',
    ...over,
  };
};

/** The rows are the plugin's: the group says which, and `named` whether its name stands over them. */
const group = (
  plugin: string,
  label: string,
  rows: readonly HomeConnectionRow[],
  named = false,
): HomeConnectionGroup => ({
  plugin,
  label,
  named,
  waiting: 0,
  unlisted: 0,
  rows: rows.map((row) => ({
    ...row,
    plugin,
    id: `${plugin}/${row.key}`,
    identity: connectionIdentity({ plugin, key: row.key, name: row.name }),
  })),
});
/** One connected connection for each name, its key the name. */
const named = (...names: readonly string[]): HomeConnectionRow[] =>
  names.map((name) => connection(name, name));

const need = (id: string): Need => ({
  id,
  text: `text ${id}`,
  detail: `why ${id}`,
  verb: `Solve ${id}`,
  act: { do: 'load', plugin: id },
});

const NONE: HomeShelf = { rows: [], waiting: 0, unlisted: 0 };
const shelf = (...rows: readonly HomeConnectionRow[]): HomeShelf => ({ ...NONE, rows });

/** The blocks are given by their names, beside the other props. */
type Over = Partial<Omit<HomeProps, 'model'>> & Partial<HomeProps['model']>;
const propsOf = ({
  favourites = NONE,
  folders = [],
  recent = [],
  groups = [],
  notes = [],
  sorted = [],
  offers = [],
  untold = new Set<string>(),
  by = folders.length > 0 ? 'folder' : groups.length > 1 ? 'app' : 'none',
  loose = shelf(
    ...groups.flatMap(({ rows }) =>
      rows.filter(({ id }) => !folders.some((folder) => folder.rows.some((row) => row.id === id))),
    ),
  ),
  ...over
}: Over = {}): HomeProps => ({
  entries: [entry('acme', 'Acme'), entry('beta', 'Beta')],
  model: { by, favourites, folders, loose, sorted, offers, untold, recent, groups, notes },
  connections: 'ready',
  onOpenPlugin: vi.fn(),
  onOpenConnection: vi.fn(),
  onRetry: vi.fn(),
  onLook: vi.fn(),
  ...over,
});

function mount(over: Over = {}) {
  const onOpenPlugin = vi.fn<HomeProps['onOpenPlugin']>();
  const onOpenConnection = vi.fn<HomeProps['onOpenConnection']>();
  const onRetry = vi.fn<HomeProps['onRetry']>();
  const onLook = vi.fn<HomeProps['onLook']>();
  const given = { onOpenPlugin, onOpenConnection, onRetry, onLook, ...over };
  const view = render(<Home {...propsOf(given)} />);
  return {
    onOpenPlugin,
    onOpenConnection,
    onRetry,
    onLook,
    user: userEvent.setup(),
    again: (next: Over) => {
      view.rerender(<Home {...propsOf({ ...given, ...next })} />);
    },
  };
}

const plugins = () => within(screen.getByRole('region', { name: 'Plugins you can open' }));
const connections = () => screen.getByRole('region', { name: 'Connections' });

/** The row of each connection in the region: of the table, or the button of a part. */
const rowsOf = (region: HTMLElement): HTMLElement[] =>
  [...region.querySelectorAll<HTMLElement>('[data-home-part="connection"]')].map(
    (drawn) => drawn.closest('tr') ?? drawn,
  );
const nameOf = (row: HTMLElement): string =>
  row.querySelector('[data-home-part="name"]')?.textContent ?? '';
const namesIn = (region: HTMLElement): string[] => rowsOf(region).map(nameOf);
const row = (name: string, region: HTMLElement = connections()): HTMLElement => {
  const found = rowsOf(region).find((each) => nameOf(each) === name);
  if (found === undefined) {
    throw new Error(`no row is called ${name}`);
  }

  return found;
};

/** The headings of the list, in their order, each with what it says. */
const headings = (): HTMLElement[] => [
  ...connections().querySelectorAll<HTMLElement>('tr[aria-expanded]'),
];
const heading = (name: string): HTMLElement =>
  within(connections()).getByText(name, { selector: 'tr[aria-expanded] *' }).closest('tr')!;
const tabindexes = (rows: readonly HTMLElement[]): Array<string | null> =>
  rows.map((one) => one.getAttribute('tabindex'));
const search = () => screen.getByRole('searchbox', { name: 'Search connections' });
const focus = (element: HTMLElement) => {
  act(() => {
    element.focus();
  });
};
const part = (name: string): HTMLElement =>
  document.querySelector<HTMLElement>(`[data-home-part="${name}"]`)!;
/** Lays the page out that wide. */
const wide = (width: number) => {
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(width);
};

beforeEach(() => {
  // A table that is not laid out draws no row of a long list.
  vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(800);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const seven = ['harbour', 'meadow', 'summit', 'valley', 'north', 'south', 'west'] as const;
const eu = connection('eu', 'prod-eu', { environment: { word: 'Production', production: true } });
const folder = (
  key: string,
  name: string,
  rows: readonly HomeConnectionRow[],
  over: Partial<HomeFolder> = {},
): HomeFolder => ({ ...shelf(...rows), key, name, icon: 'folder', count: rows.length, ...over });

describe('the page', () => {
  it('is a region of its name, with its title for assistive technology alone', () => {
    const { again } = mount();
    const page = screen.getByRole('region', { name: 'Home' });

    expect(within(page).getAllByRole('heading', { level: 1, name: 'Home' })).toHaveLength(1);
  });

  it('is the way to the first plugin alone while there is nothing to list, and has its title', () => {
    const onAddPlugin = vi.fn();
    const { again } = mount({ entries: [], onAddPlugin });

    expect(screen.getByRole('button', { name: 'Browse plugins' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { level: 1, name: 'Home' })).toBeInTheDocument();
    expect(screen.queryByRole('searchbox')).toBeNull();

    again({ entries: [], onAddPlugin: undefined });
    expect(screen.getByRole('searchbox')).toBeInTheDocument();
  });

  it('has the list, and beside it what waits for the person, what was opened last, the plugins and what comes late, in this order', () => {
    mount({
      needs: [need('a')],
      recent: [connection('a', 'orchard')],
      groups: [group('acme', 'Acme', named(...seven))],
      late: [{ id: 'x', title: 'Late', body: <section aria-label="Late" /> }],
    });

    expect(
      screen.getAllByRole('region').map((region) => region.getAttribute('aria-label')),
    ).toEqual(['Home', 'Connections', 'Needs you', 'Recent', 'Plugins you can open', 'Late']);
  });

  it('has the parts beside the list where the list keeps 960 px, and else as buttons above it', async () => {
    wide(1272);
    const { again, user } = mount({ recent: [connection('a', 'orchard')] });
    expect(screen.getByRole('region', { name: 'Recent' })).toBeInTheDocument();
    cleanup();

    wide(1271);
    mount({
      recent: [connection('a', 'orchard')],
      late: [{ id: 'x', title: 'Late', count: 2, body: <p>late words</p> }],
    });
    expect(again).toBeDefined();
    expect(screen.queryByRole('region', { name: 'Recent' })).toBeNull();
    const buttons = within(screen.getByRole('group', { name: 'Find and group connections' }));
    expect(buttons.getAllByRole('button').map((button) => button.textContent)).toEqual([
      'Recent',
      'Plugins',
      'Late 2',
    ]);
    await user.click(buttons.getByRole('button', { name: 'Late' }));
    expect(screen.getByText('late words')).toBeInTheDocument();
  });

  it('has fewer buttons in less room, what needs the person last to lose its own, and the number never', async () => {
    const faces = (width: number) => {
      wide(width);
      const { user } = mount({ needs: [need('a')], recent: [connection('a', 'orchard')] });
      const lane = within(screen.getByRole('group', { name: 'Find and group connections' }));
      return { user, said: lane.getAllByRole('button').map((button) => button.textContent) };
    };

    expect(faces(1000).said).toEqual(['Needs you 1', 'Recent', 'Plugins']);
    cleanup();
    expect(faces(700).said).toEqual(['Needs you 1', 'More']);
    cleanup();
    const { user, said } = faces(560);
    expect(said).toEqual(['More 1']);
    await user.click(screen.getByRole('button', { name: /^More/ }));
    // jsdom shows no popover, so what is in it is found as hidden.
    for (const name of ['Needs you', 'Recent', 'Plugins you can open']) {
      expect(screen.getByRole('region', { name, hidden: true })).toBeInTheDocument();
    }
  });

  it('keeps the list and the focus where they are when something comes late, narrow and wide', () => {
    for (const width of [900, 1400]) {
      wide(width);
      const { again } = mount({ groups: [group('acme', 'Acme', named('solo', 'duo'))] });
      const [first, second] = rowsOf(connections());
      focus(second);
      const table = connections();
      again({ needs: [need('a')], late: [{ id: 'x', title: 'Late', body: <p>late words</p> }] });

      expect(connections()).toBe(table);
      expect(rowsOf(connections())).toEqual([first, second]);
      expect(second).toHaveFocus();
      cleanup();
    }
  });

  it('goes on beside a part that breaks, which can be tried again', async () => {
    vi.spyOn(console, 'error').mockReturnValue(undefined);
    let isBroken = true;
    function Part() {
      if (isBroken) {
        throw new Error('broken');
      }

      return <p>part words</p>;
    }

    const { user } = mount({
      groups: [group('acme', 'Acme', named('solo'))],
      late: [{ id: 'x', title: 'Late', body: <Part /> }],
    });
    expect(namesIn(connections())).toEqual(['solo']);
    isBroken = false;
    await user.click(
      within(screen.getByRole('region', { name: 'Late' })).getByRole('button', { name: 'Retry' }),
    );
    expect(screen.getByText('part words')).toBeInTheDocument();
  });

  it('has a menu of its own only where it offers something', () => {
    const { again } = mount();
    expect(screen.queryByRole('button', { name: 'Home actions' })).toBeNull();
    again({ pageMenu: 'page' });
    expect(screen.getByRole('button', { name: 'Home actions' })).toHaveAttribute(
      'data-ov-menu',
      'page',
    );
  });

  it('says what could not be read, and asks again when the host could say nothing', async () => {
    const onReadAgain = vi.fn();
    const { user } = mount({
      notes: ["Acme: 2 saved folders can't be read here."],
      unread: true,
      onReadAgain,
    });

    expect(screen.getByText("Acme: 2 saved folders can't be read here.")).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Read again' }));
    expect(onReadAgain).toHaveBeenCalledTimes(1);
  });
});

describe('what waits for the person', () => {
  const needs = () => screen.getByRole('region', { name: 'Needs you' });
  const lines = () => [...needs().querySelectorAll('li')].map((line) => line.textContent);
  const six = ['a', 'b', 'c', 'd', 'e', 'f'].map((id) => need(id));

  it('has a line for each with its one press, five at first and the others in place', async () => {
    const onNeed = vi.fn();
    const { user } = mount({ needs: six, onNeed });
    expect(within(needs()).getByRole('heading', { level: 2 })).toHaveTextContent('Needs you');
    expect(needs()).toHaveTextContent(/^Needs you6/);
    expect(lines()).toHaveLength(5);
    await user.click(within(needs()).getByRole('button', { name: '1 more' }));
    expect(lines()).toHaveLength(6);
    await user.click(within(needs()).getByRole('button', { name: 'Solve f' }));
    expect(onNeed).toHaveBeenCalledExactlyOnceWith(six[5]);
  });

  const point = (where: HTMLElement) => fireEvent.pointerOver(where);

  it('moves no line for one that comes late: it stands below, and while the pointer is there behind a number', () => {
    const { again } = mount({ needs: [six[1], six[2]] });
    point(needs());
    again({ needs: six.slice(0, 3) });
    expect(lines().map((line) => line?.slice(0, 6))).toEqual(['text b', 'text c']);
    expect(needs()).toHaveTextContent(/^Needs you3.*1 more/);
    point(connections());
    expect(lines().map((line) => line?.slice(0, 6))).toEqual(['text b', 'text c', 'text a']);
    expect(within(needs()).queryByRole('button', { name: /more$/ })).toBeNull();
  });

  it('keeps the place of one that goes while the pointer is over the parts, and says what became of it', () => {
    const own = connection('o', 'orchard');
    const act = { do: 'start', plugin: 'acme', key: 'k' } as const;
    const three: Need[] = [
      { ...six[0], act, of: [own.id] },
      { ...six[1], act, of: ['acme/removed'] },
      { ...six[2], act, away: [{ of: 'c', as: '' }] },
    ];
    const onDismiss = vi.fn();
    const endOf = ({ id }: Need) => (id === 'a' ? 'Done' : 'Gone');
    const { again } = mount({
      needs: three,
      recent: [own],
      groups: [group('acme', 'Acme', [own])],
      onDismiss,
      endOf,
    });
    point(rowsOf(screen.getByRole('region', { name: 'Recent' }))[0]);
    fireEvent.click(within(needs()).getByRole('button', { name: 'Dismiss text c' }));
    expect(onDismiss).toHaveBeenCalledExactlyOnceWith(three[2]);
    again({ needs: [] });
    expect(lines()).toEqual([
      expect.stringMatching(/Done$/),
      expect.stringMatching(/Gone$/),
      expect.stringMatching(/Dismissed$/),
    ]);
    expect(within(needs()).queryByRole('button')).toBeNull();
    point(connections());
    expect(screen.queryByRole('region', { name: 'Needs you' })).toBeNull();
  });

  it('says that a line was dismissed only for that time: one that came back and was solved is done', () => {
    const one: Need = { ...six[0], away: [{ of: 'a', as: '' }] };
    const { again } = mount({ needs: [one], onDismiss: vi.fn(), endOf: () => 'Done' });
    point(needs());
    fireEvent.click(within(needs()).getByRole('button', { name: 'Dismiss text a' }));
    again({ needs: [] });
    expect(lines()).toEqual([expect.stringMatching(/Dismissed$/)]);
    again({ needs: [one] });
    again({ needs: [] });
    expect(lines()).toEqual([expect.stringMatching(/Done$/)]);
  });

  it('says what became of a line as it is now, until that is that it is done', () => {
    let end = 'Disconnected';
    const { again } = mount({ needs: [six[0]], endOf: () => end });
    point(needs());
    again({ needs: [] });
    expect(lines()).toEqual([expect.stringMatching(/Disconnected$/)]);
    end = 'Done';
    again({ needs: [], endOf: () => end });
    end = 'Disconnected';
    again({ needs: [], endOf: () => end });
    expect(lines()).toEqual([expect.stringMatching(/Done$/)]);
  });

  it('puts no button under the pointer that is on another one, and none under one that is in what it opened', async () => {
    wide(700);
    const { again, user } = mount({ recent: [connection('r', 'orchard')] });
    const lane = within(screen.getByRole('group', { name: 'Find and group connections' }));
    const faces = () => lane.getAllByRole('button').map((button) => button.textContent);
    expect(faces()).toEqual(['More']);
    const more = lane.getByRole('button');
    point(more);
    again({ needs: [six[0]] });
    expect(faces()).toEqual(['More 1']);
    expect(lane.getByRole('button')).toBe(more);
    await user.click(more);
    point(screen.getByRole('region', { name: 'Recent', hidden: true }));
    expect(faces()).toEqual(['More 1']);
    point(connections());
    expect(faces()).toEqual(['Needs you 1', 'More']);
  });

  it('forgets the pointer when the page is hidden, so that nothing that is over hides what is new', () => {
    const sizes: Array<() => void> = [];
    vi.stubGlobal(
      'ResizeObserver',
      class {
        readonly observe = vi.fn();
        readonly unobserve = vi.fn();
        readonly disconnect = vi.fn();

        constructor(run: () => void) {
          sizes.push(run);
        }
      },
    );
    vi.stubGlobal('requestAnimationFrame', (run: () => void) => {
      run();
      return 1;
    });
    const { again } = mount({ needs: [six[0]] });
    point(needs());
    again({ needs: [] });
    expect(lines()).toHaveLength(1);
    wide(0);
    act(() => {
      for (const run of sizes) {
        run();
      }
    });
    again({ needs: [six[1]] });
    expect(lines().map((line) => line?.slice(0, 6))).toEqual(['text b']);
  });

  it('stands first, also where it comes last, unless the pointer is there', () => {
    const names = () =>
      [...part('side').querySelectorAll('section')].map((one) => one.getAttribute('aria-label'));
    const { again } = mount({ recent: [connection('r', 'orchard')] });
    point(part('side'));
    again({ needs: [six[0]] });
    expect(names()).toEqual(['Recent', 'Plugins you can open', 'Needs you']);
    point(connections());
    expect(names()).toEqual(['Needs you', 'Recent', 'Plugins you can open']);
  });

  it('gives the focus to the next line and not to its button, and after the last to the field', () => {
    const { again } = mount({ needs: six.slice(0, 3) });
    focus(within(needs()).getByRole('button', { name: 'Solve b' }));
    again({ needs: [six[0], six[2]] });
    expect(needs().querySelectorAll('li')[1]).toHaveFocus();
    again({ needs: [six[0]] });
    expect(needs().querySelector('li')).toHaveFocus();
    again({ needs: [] });
    expect(search()).toHaveFocus();
  });

  it('gives the focus past the lines that are over and stand while the pointer is there', () => {
    const { again } = mount({ needs: six.slice(0, 4) });
    point(needs());
    focus(within(needs()).getByRole('button', { name: 'Solve b' }));
    again({ needs: [six[0], six[3]] });
    expect(needs().querySelectorAll('li')).toHaveLength(4);
    expect(needs().querySelectorAll('li')[3]).toHaveFocus();
  });

  it('does nothing twice while a press is under way', async () => {
    const onNeed = vi.fn();
    const { user } = mount({ needs: [{ ...six[0], busy: true }], onNeed });
    await user.click(screen.getByRole('button', { name: 'Solve a' }));
    expect(onNeed).not.toHaveBeenCalled();
  });
});

describe('the headings', () => {
  const acme = group('acme', 'Acme', [
    connection('a1', 'staging'),
    connection('a2', 'production', { role: 'error', word: 'Not reachable', reason: 'No answer' }),
  ]);
  const beta = group('beta', 'Beta', [
    connection('b1', 'sandbox', { role: 'stopped', word: 'Disconnected' }),
  ]);

  it('are the folders in their order and then what is in none, a connection in each of its folders', () => {
    mount({
      groups: [acme, beta],
      folders: [
        folder('f', 'Europe', [acme.rows[0], beta.rows[0]], { icon: 'globe', colour: 'green' }),
        folder('g', 'Lab', [acme.rows[0]]),
      ],
    });

    expect(headings().map((one) => one.textContent)).toEqual([
      expect.stringMatching(/^Europe2.*1 connected$/),
      expect.stringMatching(/^Lab1.*1 connected$/),
      expect.stringMatching(/^No folder1.*1 failed$/),
    ]);
    expect(namesIn(connections())).toEqual(['staging', 'sandbox', 'staging', 'production']);
  });

  it('are the apps, whose names open them', async () => {
    const { onLook, onOpenPlugin, user } = mount({ groups: [acme, beta] });

    expect(headings()).toHaveLength(2);
    await user.click(within(heading('Beta')).getByRole('button', { name: 'Beta' }));
    expect(onOpenPlugin).toHaveBeenCalledExactlyOnceWith('beta', expect.anything());
    expect(onLook).not.toHaveBeenCalled();
  });

  it('are not there where nothing is grouped, and then the favorites are first', () => {
    mount({
      by: 'none',
      groups: [acme, group('beta', 'Beta', [connection('b', 'loved', { favourite: true })])],
    });

    expect(headings()).toHaveLength(0);
    expect(namesIn(connections())).toEqual(['loved', 'staging', 'production']);
    expect(within(row('loved')).getByRole('img', { name: 'Favorite' })).toBeInTheDocument();
  });

  it('fold by a press, and the host is told which', async () => {
    const europe = folder('f', 'Europe', [eu]);
    const { onLook, user, again } = mount({ groups: [acme], folders: [europe] });

    await user.click(heading('Europe'));
    expect(onLook).toHaveBeenLastCalledWith({ folds: [{ heading: 'folder:f', closed: true }] });
    again({ groups: [acme], folders: [{ ...europe, closed: true }] });
    expect(namesIn(connections())).toEqual(['staging', 'production']);
    await user.click(heading('Europe'));
    expect(onLook).toHaveBeenLastCalledWith({ folds: [{ heading: 'folder:f', closed: false }] });
  });

  it('stand in each other as the folders do, and one whose folder is not there stands at the top', () => {
    mount({
      folders: [
        folder('in', 'Inside', [eu], { parent: 'out' }),
        folder('out', 'Outside', []),
        folder('lost', 'Lost', [], { parent: 'nowhere' }),
      ],
    });

    expect(headings().map((one) => [one.getAttribute('aria-level'), one.textContent])).toEqual([
      ['1', expect.stringContaining('Outside')],
      ['2', expect.stringContaining('Inside')],
    ]);
    expect(connections()).toHaveTextContent('Lost');
  });

  it('say what is not known of a folder, who keeps it, and that a rule fills it', () => {
    const onNote = vi.fn();
    const noted = folder('a', 'By hand', [eu], { waiting: 2, unlisted: 1, count: 4, noted: true });
    mount({
      onNote,
      folders: [
        noted,
        folder('b', 'By rule', [eu], {
          count: undefined,
          ruled: true,
          keeper: { plugin: 'beta', name: 'Beta' },
          note: 'Connections that its rule adds are not known now.',
        }),
        folder('c', 'Empty', []),
      ],
    });

    expect(heading('By hand')).toHaveTextContent(
      /^By hand4.*1 connected · 2 not read yet · 1 not listed now$/,
    );
    expect(heading('By rule')).toHaveTextContent(
      /^By rule1 connected · in Beta · Connections that its rule adds are not known now\.Rule$/,
    );
    expect(connections()).toHaveTextContent('No connections');
    fireEvent.click(screen.getByRole('button', { name: 'Note of By hand' }));
    expect(onNote).toHaveBeenCalledExactlyOnceWith(noted);
  });

  it('warn of a failure only while the row that says it is not to be seen', () => {
    const { again } = mount({ groups: [acme, beta] });
    const warned = () => heading('Acme').querySelector('[data-ov-role="error"]')?.parentElement;
    expect(warned()).toBeUndefined();
    again({ groups: [{ ...acme, closed: true }, beta] });
    // At what failed, and not at what is well before it.
    expect(warned()?.previousSibling?.textContent).toBe('1 connected · ');
    expect(warned()?.nextSibling?.textContent).toBe('1 failed');
  });

  it('have the favorites first, also those that stand in a closed one', () => {
    const star = connection('a1', 'staging', { favourite: true });
    const starred = { ...acme, rows: [star, acme.rows[1]], closed: true };
    mount({ favourites: shelf(star), groups: [starred, beta] });
    expect(headings().map((one) => one.textContent)).toEqual([
      expect.stringContaining('Favorites'),
      expect.stringContaining('Acme'),
      expect.stringContaining('Beta'),
    ]);
  });

  it('say that a folder is empty only where that is known, and not over a folder in it that is not', () => {
    mount({
      folders: [
        { ...folder('p', 'Parent', []), count: 0 },
        { ...folder('c', 'Child', [eu]), parent: 'p' },
        { ...folder('r', 'Ruled', []), count: undefined, note: 'Its rule is not known now' },
        { ...folder('e', 'Empty', []), count: 0 },
      ],
    });
    const said = [...connections().querySelectorAll('tr[data-ov-heading]')].map(
      (one) => one.textContent,
    );
    expect(said.filter((text) => text.includes('No connections'))).toEqual([
      expect.stringContaining('Empty'),
    ]);
  });

  it('are what is said of the connections, and only what is offered can be chosen', () => {
    const sorted = [
      { ...shelf(eu), id: 'account:aws/1', by: 'account' as const, name: 'main', text: 'AWS 1' },
    ];
    const { again } = mount({ by: 'account', groups: [acme], sorted, offers: ['environment'] });
    expect(headings().map((one) => one.textContent)).toEqual([
      'main11 connection1 connected · AWS 1',
    ]);
    const choices = () =>
      within(screen.getByRole('combobox', { name: 'Group by' }))
        .getAllByRole('option')
        .map(({ textContent }) => textContent);
    expect(choices()).toEqual([
      'Group by folder',
      'Group by app',
      'Group by environment',
      'Group by account',
      'No groups',
    ]);
    again({ by: 'app', sorted });
    expect(choices()).not.toContain('Group by account');
  });

  it('are chosen in the lane', () => {
    const { onLook } = mount({ groups: [group('acme', 'Acme', named('a', 'b'))] });
    const by = screen.getByRole('combobox', { name: 'Group by' });
    fireEvent.change(by, { target: { value: 'app' } });
    expect(onLook).toHaveBeenCalledExactlyOnceWith({ by: 'app' });
  });
});

describe('what Enter in the field opens', () => {
  it('is marked, and what comes late stands below it and takes nothing from it', () => {
    const { again, onOpenConnection } = mount({
      groups: [group('acme', 'Acme', named('my-prod'))],
    });
    const field = screen.getByRole('searchbox');
    fireEvent.change(field, { target: { value: 'prod' } });
    again({
      folders: [folder('p', 'Production', [])],
      groups: [group('acme', 'Acme', named('my-prod', 'prod'))],
    });
    const rows = () => screen.getAllByRole('row').slice(1);
    expect(rows()[0]).toHaveTextContent('my-prod');
    expect(rows()).toHaveLength(3);
    expect(rows()[0]).toHaveAttribute('aria-current');
    fireEvent.keyDown(field, { key: 'Enter' });
    expect(onOpenConnection).toHaveBeenCalledExactlyOnceWith('acme', 'my-prod', undefined);
    fireEvent.change(field, { target: { value: 'pro' } });
    expect(rows()[0], 'another text is ranked anew').toHaveTextContent('Production');
    fireEvent.keyDown(field, { key: 'Enter' });
    expect(onOpenConnection).toHaveBeenLastCalledWith('acme', 'prod', undefined);
  });

  it('has the focus after the arrow down, before any heading, and Escape there gives the whole list back', async () => {
    const { user } = mount({
      folders: [folder('p', 'Production', [eu])],
      groups: [group('acme', 'Acme', named('production-eu', 'other'))],
    });
    const field = screen.getByRole('searchbox');
    await user.type(field, 'prod');
    await user.keyboard('{ArrowDown}');
    expect(row('production-eu')).toHaveFocus();
    await user.keyboard('{Escape}');
    expect(field).toHaveValue('');
    expect(field).toHaveFocus();
    expect(row('other')).toBeInTheDocument();
  });
});

describe('an app that is asked for while Home is on screen', () => {
  it('has the heading of its first connection opened, and nothing else of the look changed', () => {
    const beta = group('beta', 'Beta', named('b'));
    const { onLook, again } = mount({
      groups: [group('acme', 'Acme', named('a')), { ...beta, closed: true }],
    });
    act(() => {
      showApp('beta');
    });
    expect(onLook).toHaveBeenCalledExactlyOnceWith({
      folds: [{ heading: 'app:beta', closed: false }],
    });
    again({ groups: [group('acme', 'Acme', named('a')), beta] });
    expect(onLook).toHaveBeenCalledTimes(1);
    act(() => {
      showApp('acme');
    });
    expect(onLook).toHaveBeenCalledTimes(1);
  });
});

describe('a connection in the list', () => {
  it('says its environment, its app where there are several, its details, when it was opened and its state', () => {
    const full = connection('a', 'orders', {
      environment: { word: 'Production', production: true },
      detail: '1.31',
      opened: 'yesterday 18:04',
    });
    const { again } = mount({ groups: [group('acme', 'Acme', [full])] });
    const cells = () => [...row('orders').querySelectorAll('td')].map((one) => one.textContent);
    expect(cells()).toEqual(['orders', 'Production', '1.31', 'yesterday 18:04', 'Connected']);

    again({
      by: 'none',
      groups: [group('acme', 'Acme', [full]), group('beta', 'Beta', named('b'))],
    });
    expect(cells()).toEqual([
      'orders',
      'Production',
      'Acme',
      '1.31',
      'yesterday 18:04',
      'Connected',
    ]);
  });

  it('gives up when it was opened, its app and the word of its environment, in this order, for a name of 28 characters, and never its details or its state', () => {
    const groups = [group('acme', 'Acme', [eu]), group('beta', 'Beta', named('b'))];
    const columns = [1150, 1030, 910, 890].map((width) => {
      wide(width);
      mount({ by: 'none', groups });
      const names = screen.getAllByRole('columnheader').map((one) => one.textContent);
      cleanup();
      return names.join(' ');
    });
    expect(columns).toEqual([
      'Name Environment App Details Last opened State',
      'Name Environment App Details State',
      'Name Environment Details State',
      'Name Details State',
    ]);
  });

  it('gives its environments more room with larger text, and takes it from the columns that leave', async () => {
    const groups = [group('acme', 'Acme', [eu]), group('beta', 'Beta', named('b'))];
    wide(1150);
    mount({ by: 'none', groups });
    const width = () =>
      Number.parseFloat(
        document.querySelectorAll<HTMLElement>('col')[1].style.getPropertyValue('--_width'),
      );
    // "NOT KNOWN HERE", the longest word of ours, is 100 px, and its cell has 24 px beside it.
    expect(width()).toBeGreaterThanOrEqual(124);
    expect(screen.getByRole('columnheader', { name: 'Last opened' })).toBeInTheDocument();
    try {
      await act(async () => {
        document.documentElement.setAttribute('data-ov-text-size', '125');
      });
      expect(width()).toBeGreaterThanOrEqual(149);
      expect(screen.queryByRole('columnheader', { name: 'Last opened' })).toBeNull();
    } finally {
      document.documentElement.removeAttribute('data-ov-text-size');
    }
  });

  it('keeps the longest word of a state whole beside the menu, in larger text too', async () => {
    wide(650);
    mount({ groups: [group('acme', 'Acme', [eu])] });
    const width = () =>
      Number.parseFloat(
        document.querySelectorAll<HTMLElement>('col')[1].style.getPropertyValue('--_width'),
      );
    // "Certificate problem" with its mark is 152 px, and 168 px at 125 %; its cell has 20 px beside it.
    expect(width()).toBeGreaterThanOrEqual(172);
    try {
      await act(async () => {
        document.documentElement.setAttribute('data-ov-text-size', '125');
      });
      expect(width()).toBeGreaterThanOrEqual(188);
    } finally {
      document.documentElement.removeAttribute('data-ov-text-size');
    }
  });

  it('has no column for details that nobody could read in what is left, says them with the name when pointed at, and keeps the button', () => {
    const waiting = connection('w', 'orchard', {
      reason: 'The token expired.',
      word: 'Needs sign-in',
      role: 'attention',
      signIn: 'Sign in',
    });
    const onSignIn = vi.fn();
    wide(650);
    mount({
      groups: [group('acme', 'Acme', [{ ...eu, detail: '1.31 · eu-west-1' }, waiting])],
      onSignIn,
    });
    expect(
      screen
        .getAllByRole('columnheader')
        .map((one) => one.textContent)
        .join(' '),
    ).toBe('Name State');
    const tipOf = (name: string) =>
      row(name).querySelector('[data-home-part="name"]')?.getAttribute('data-ov-tip');
    expect(tipOf('prod-eu')).toBe('prod-eu\n1.31 · eu-west-1');
    expect(tipOf('orchard')).toBe('orchard\nThe token expired.');
    expect(row('orchard')).toHaveTextContent('Needs sign-in');
    fireEvent.click(within(row('orchard')).getByRole('button', { name: 'Sign in' }));
    expect(onSignIn).toHaveBeenCalledExactlyOnceWith('acme', 'w');
  });

  it('has the whole word of production and of what nobody knows at every width, and the letter of a harmless one alone', () => {
    const long = 'platform-payments-cluster-eu-central-0042';
    const rows = [
      connection('p', long, { environment: { word: 'Production', production: true } }),
      connection('u', 'unknown', { environment: { word: 'Not known here', doubt: 'unread' } }),
      connection('o', 'own', { environment: { word: 'Blue' } }),
      connection('r', 'read before', {
        environment: { word: 'Staging', production: false, doubt: 'unread' },
      }),
      connection('s', 'harmless', { environment: { word: 'Testing', production: false } }),
    ];
    for (const width of [1440, 1000, 850, 760, 640, 400]) {
      wide(width);
      mount({ groups: [group('acme', 'Acme', rows)] });
      expect(row(long), String(width)).toHaveTextContent('Production');
      expect(row('unknown'), String(width)).toHaveTextContent('Not known here');
      expect(row('own'), String(width)).toHaveTextContent('Blue');
      expect(within(row('read before')).getByText('Staging?')).toHaveAttribute(
        'data-ov-tip',
        'Staging?\nCannot be read now',
      );
      expect(
        within(row('harmless')).queryByRole('img', { name: 'Testing' }) !== null,
        String(width),
      ).toBe(width < 870);
      if (width < 870) {
        // On the letter itself: what is pointed at is the innermost.
        expect(within(row('harmless')).getByText('T')).toHaveAttribute('data-ov-tip', 'Testing');
      }
      cleanup();
    }
  });

  it('keeps the end of a long name, which tells it from the others', () => {
    const long = 'platform-payments-cluster-eu-central-0042';
    mount({ groups: [group('acme', 'Acme', named(long, 'short'))] });
    const [name, short] = [...connections().querySelectorAll('[data-home-part="name"]')];
    expect(name).toHaveTextContent(long);
    expect(name.querySelector('[data-shell-part="cutTail"]')).toHaveTextContent(/0042$/);
    expect(short.querySelector('[data-shell-part="cutTail"]')).toBeNull();
  });

  it('says why it failed in place of its details, and each state in words', () => {
    mount({
      groups: [
        group('acme', 'Acme', [
          connection('a', 'broken', {
            role: 'error',
            word: 'Not reachable',
            detail: 'eu-1',
            reason: 'No answer',
          }),
          connection('b', 'idle', { role: 'stopped', word: 'Disconnected' }),
        ]),
      ],
    });

    expect(row('broken')).toHaveTextContent('No answer');
    expect(row('broken')).not.toHaveTextContent('eu-1');
    expect(row('idle')).toHaveTextContent('Disconnected');
  });

  it('opens by a press on its name, by a double click and by Enter, with the keys that were held, and is chosen by a press', async () => {
    const { onOpenConnection, user } = mount({
      groups: [group('acme', 'Acme', named('staging', 'production'))],
    });

    await user.click(row('staging'));
    expect(row('staging')).toHaveAttribute('data-ov-chosen');
    expect(onOpenConnection).not.toHaveBeenCalled();
    await user.dblClick(row('staging'));
    expect(onOpenConnection).toHaveBeenCalledExactlyOnceWith('acme', 'staging', expect.anything());
    fireEvent.click(within(row('staging')).getByRole('button', { name: 'staging' }), {
      metaKey: true,
    });
    expect(onOpenConnection).toHaveBeenLastCalledWith(
      'acme',
      'staging',
      expect.objectContaining({ metaKey: true }),
    );
    focus(row('staging'));
    await user.keyboard('{ArrowDown}{Enter}');
    expect(onOpenConnection).toHaveBeenLastCalledWith('acme', 'production', expect.anything());
  });

  it('does not open while it starts, nor when it cannot be opened now', async () => {
    const { onOpenConnection, user } = mount({
      groups: [
        group('acme', 'Acme', [
          connection('a', 'starting', { role: 'progress', word: 'Connecting…', busy: true }),
          connection('b', 'gone', { role: 'info', word: 'Not listed now', closed: true }),
        ]),
      ],
    });

    for (const name of ['starting', 'gone']) {
      await user.click(row(name));
      focus(row(name));
      await user.keyboard('{Enter}');
    }

    expect(onOpenConnection).not.toHaveBeenCalled();
  });

  it('has the menu of the place that it stands in: of the folder it can be taken out of, or of itself', () => {
    const kept = { keeper: { plugin: 'beta', name: 'Beta' } };
    mount({
      menu: 'menu',
      recent: [eu],
      folders: [folder('f', 'Europe', [eu]), folder('k', 'Kept', [eu], kept)],
    });

    expect(
      rowsOf(document.body).map((one) => rowOfMenu(one.getAttribute('data-ov-menu-key') ?? '')),
    ).toEqual([{ folder: 'f', id: eu.id }, { id: eu.id }, { id: eu.id }]);
    expect(screen.getByRole('button', { name: 'prod-eu actions in Europe' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Europe actions' })).toBeInTheDocument();
  });

  it('gives the focus to the one beside it when it goes, and to the field when it was the last', () => {
    const { again } = mount({ groups: [group('acme', 'Acme', named('a', 'b', 'c'))] });
    focus(row('b'));
    again({ groups: [group('acme', 'Acme', named('a', 'c'))] });
    expect(row('c')).toHaveFocus();
    again({ groups: [] });
    expect(search()).toHaveFocus();
  });
});

describe('while the connections are not known', () => {
  const some = [group('acme', 'Acme', named('staging'))];

  it('has the lanes of the list and no number, and does not say that there are none', () => {
    mount({ connections: 'loading' });
    expect(rowsOf(document.body)).toHaveLength(0);
    expect(document.body).not.toHaveTextContent(/\d+ connection|No connections/);
  });

  it('says that they could not be read, and asks again, with rows and without', async () => {
    const { again, onRetry, user } = mount({ connections: 'failed' });
    expect(screen.getByRole('alert')).toHaveTextContent('Connections could not be read.');
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    again({ connections: 'failed', groups: some });
    expect(namesIn(connections())).toEqual(['staging']);
    expect(screen.getByText('Connections could not be read.')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(onRetry).toHaveBeenCalledTimes(2);
  });

  it('says whose are still read below the others', () => {
    mount({ groups: some, reading: 'Beta' });
    expect(namesIn(connections())).toEqual(['staging']);
    expect(screen.getByText('Reading connections of Beta…')).toBeInTheDocument();
  });

  it('counts them when they are read, and says that there are none', () => {
    const { again } = mount({ groups: some });
    expect(screen.getByText('1 connection')).toBeInTheDocument();
    expect(screen.getByText('1 connected')).toBeInTheDocument();
    again({ groups: [] });
    expect(connections()).not.toBeNull();
    expect(screen.getAllByText('No connections')).not.toHaveLength(0);
  });
});

describe('the field that finds a connection', () => {
  const groups = [
    group('acme', 'Acme', [
      connection('a', 'west-harbour'),
      connection('b', 'harbour'),
      connection('c', 'harbour-2'),
      connection('d', 'plain', { detail: 'harbour region' }),
      connection('e', 'other', { reason: 'harbour is down', word: 'harbour' }),
    ]),
    group('beta', 'Harbour master', named('zero')),
  ];

  it('has one flat list of the best first, by name and then by details, and nothing by a state or a reason', async () => {
    const { user } = mount({ groups });
    await user.type(search(), 'harbour');
    expect(namesIn(connections())).toEqual(['harbour', 'harbour-2', 'west-harbour', 'plain']);
    expect(screen.getByText('4 of 6 connections')).toBeInTheDocument();
  });

  it('finds a connection by every word that is said of it, and says by which where its row does not', async () => {
    const billing = connection('x', 'orchard', {
      environment: { word: 'live-1', production: true },
      tags: 'Billing\nOld',
      account: '111122223333',
      region: 'eu-west-1',
      source: 'arn-orchard',
      detail: '1.31',
    });
    const other = connection('y', 'meadow', {
      environment: { word: 'Staging', production: false },
      region: 'us-east-1',
    });
    const shown = group('acme', 'Acme', [billing, other]);
    const { user } = mount({
      groups: [shown],
      folders: [
        folder('out', 'Customers', []),
        folder('f', 'Payments', [shown.rows[0]], { parent: 'out' }),
      ],
    });
    for (const [query, why] of [
      ['payments', 'in Payments · 1.31'],
      ['customers', 'in Customers · 1.31'],
      ['bill live-1', 'tag Billing · 1.31'],
      ['1111 eu', 'account 111122223333 · region eu-west-1 · 1.31'],
      ['arn', 'source arn-orchard · 1.31'],
      ['orch payments', 'in Payments · 1.31'],
      ['1.31', '1.31'],
      ['orchard', '1.31'],
      ['live-1', '1.31'],
      ['production', 'counts as production · 1.31'],
    ]) {
      await user.clear(search());
      await user.type(search(), query);
      expect(namesIn(connections()), query).toEqual(['orchard']);
      expect(connections().querySelector('[data-home-part="details"]')?.textContent, query).toBe(
        why,
      );
    }

    await user.clear(search());
    await user.type(search(), 'orchard staging');
    expect(screen.getByText('Nothing matches "orchard staging"')).toBeInTheDocument();
  });

  it('finds a folder and an app by its name, closed, and opens it there without a word to the host', async () => {
    const { onLook, user } = mount({
      groups,
      folders: [folder('f', 'Harbours', [groups[1].rows[0]], { noted: true })],
    });
    await user.type(search(), 'harbours');
    expect(headings()).toHaveLength(1);
    // The connection stands below by itself, for it is in that folder.
    expect(namesIn(connections())).toEqual(['zero']);
    await user.click(heading('Harbours'));
    expect(namesIn(connections())).toEqual(['zero', 'zero']);
    expect(onLook).not.toHaveBeenCalled();
  });

  it('opens the best with Enter, and gives the list back with Escape', async () => {
    const { onOpenConnection, user } = mount({ groups });
    await user.type(search(), 'harb{Enter}');
    expect(onOpenConnection).toHaveBeenCalledExactlyOnceWith('acme', 'b', undefined);
    await user.keyboard('{Escape}');
    expect(search()).toHaveValue('');
    expect(namesIn(connections())).toHaveLength(6);
  });

  it('says of how many the environment cannot be read, so that nothing found does not mean that there is none', async () => {
    const unread = { word: 'Not known here', doubt: 'unread' } as const;
    const rows = [
      connection('a', 'orchard', { environment: unread }),
      connection('b', 'meadow', { environment: unread }),
    ];
    const { again, user } = mount({ groups: [group('acme', 'Acme', rows)] });
    await user.type(search(), 'production');
    expect(screen.getByText('Nothing matches "production"')).toBeInTheDocument();
    const words = "The environments of 2 connections can't be read now.";
    expect(screen.getByText(words)).toBeInTheDocument();
    again({ groups: [group('acme', 'Acme', [...rows, eu])] });
    expect(namesIn(connections())).toEqual(['prod-eu']);
    expect(screen.getByText(words)).toBeInTheDocument();
    await user.clear(search());
    await user.type(search(), 'orchard');
    expect(screen.queryByText(words)).toBeNull();
  });

  it('counts among them one whose word is missing, one that the host did not tell of, and those that nobody can name', async () => {
    const some = group('acme', 'Acme', [
      connection('a', 'orchard', { environment: { word: 'Not known here' } }),
      connection('b', 'meadow'),
      connection('c', 'field'),
    ]);
    const { user } = mount({
      groups: [{ ...some, waiting: 1, unlisted: 1 }],
      untold: new Set(['acme/b']),
    });
    await user.type(search(), 'testing');
    expect(screen.getByText('Nothing matches "testing"')).toBeInTheDocument();
    expect(
      screen.getByText("The environments of 4 connections can't be read now."),
    ).toBeInTheDocument();
  });

  it('finds an environment by its whole word where the row has room for a part of it, and says it', async () => {
    const environment = {
      word: 'customer-facing-cluster…',
      whole: 'customer-facing-cluster-production',
      production: true,
    };
    const { user } = mount({
      groups: [group('acme', 'Acme', [connection('a', 'orchard', { environment })])],
    });
    await user.type(search(), 'cluster-prod');
    expect(namesIn(connections())).toEqual(['orchard']);
    expect(connections().querySelector('[data-home-part="details"]')?.textContent).toContain(
      'environment customer-facing-cluster-production',
    );
  });

  it('asks for every word of a query, however many there are, and for letters whatever mark they have', async () => {
    const { user } = mount({ groups: [group('acme', 'Acme', named('a b c d e f g h Zürich'))] });
    await user.type(search(), 'a b c d e f g h zurich');
    expect(namesIn(connections())).toHaveLength(1);
    await user.clear(search());
    await user.type(search(), 'a b c d e f g h basel');
    expect(screen.getByText('Nothing matches "a b c d e f g h basel"')).toBeInTheDocument();
  });

  it('says that nothing matches, and narrows nothing for a query of white space', async () => {
    const { user } = mount({ groups });
    await user.type(search(), 'zzz');
    expect(screen.getByText('Nothing matches "zzz"').closest('[role="status"]')).not.toBeNull();
    await user.clear(search());
    await user.type(search(), '   ');
    expect(namesIn(connections())).toHaveLength(6);
  });

  it('takes what is typed on a row, a heading and in Recent, and a Backspace, and leaves Space, chords and the plugins alone', async () => {
    const { user } = mount({ groups, recent: [groups[0].rows[0]] });
    focus(row('harbour'));
    await user.keyboard('p');
    expect(search()).toHaveFocus();
    expect(search()).toHaveValue('p');
    focus(row('plain'));
    await user.keyboard('{Backspace}');
    expect(search()).toHaveFocus();
    await user.clear(search());
    focus(headings()[0]);
    await user.keyboard('l');
    expect(search()).toHaveValue('l');
    focus(rowsOf(screen.getByRole('region', { name: 'Recent' }))[0]);
    await user.keyboard('a');
    expect(search()).toHaveValue('la');

    const plugin = plugins().getAllByRole('button')[0];
    focus(plugin);
    await user.keyboard('x');
    expect(plugin).toHaveFocus();
    await user.clear(search());
    focus(row('harbour'));
    await user.keyboard('{Control>}k{/Control}{ArrowDown}');
    expect(search()).not.toHaveFocus();
  });
});

describe('the plugins you can open', () => {
  it('is a region under a level 2 heading, one button for each plugin, and a plugin that cannot open to its page says why straight after its name', () => {
    mount({
      entries: [
        entry('acme', 'Acme'),
        entry('beta', 'Beta'),
        entry('gone', 'Gone', 'Did not load'),
      ],
    });

    const region = screen.getByRole('region', { name: 'Plugins you can open' });
    expect(
      within(region).getByRole('heading', { level: 2, name: 'Plugins you can open' }),
    ).toBeInTheDocument();
    // The text of each button is what the seam's check and the host's tests read: the name, and the word straight after it with nothing between.
    expect(
      within(region)
        .getAllByRole('button')
        .map((button) => button.textContent),
    ).toEqual(['Acme', 'Beta', 'GoneDid not load']);
  });

  it('is not drawn when there is no plugin: no heading stands over nothing', () => {
    mount({ entries: [] });

    expect(screen.queryByRole('region', { name: 'Plugins you can open' })).toBeNull();
    expect(screen.queryByRole('heading', { name: 'Plugins you can open' })).toBeNull();
  });

  it("opens a plugin with its id and the event that chose it: the modifiers are the open model's to read", async () => {
    const { onOpenPlugin, user } = mount();

    await user.click(plugins().getByRole('button', { name: 'Beta' }));
    expect(onOpenPlugin).toHaveBeenCalledTimes(1);
    expect(onOpenPlugin).toHaveBeenLastCalledWith(
      'beta',
      expect.objectContaining({ type: 'click', metaKey: false, shiftKey: false }),
    );

    fireEvent.click(plugins().getByRole('button', { name: 'Acme' }), { metaKey: true });
    expect(onOpenPlugin).toHaveBeenLastCalledWith(
      'acme',
      expect.objectContaining({ type: 'click', metaKey: true, shiftKey: false }),
    );

    fireEvent.click(plugins().getByRole('button', { name: 'Acme' }), { shiftKey: true });
    expect(onOpenPlugin).toHaveBeenLastCalledWith(
      'acme',
      expect.objectContaining({ type: 'click', metaKey: false, shiftKey: true }),
    );
    expect(onOpenPlugin).toHaveBeenCalledTimes(3);
  });

  it('is one Tab stop: the arrows, Home and End move the focus, and Enter opens the plugin the focus is on', async () => {
    const { onOpenPlugin, user } = mount({
      entries: [entry('acme', 'Acme'), entry('beta', 'Beta'), entry('gamma', 'Gamma')],
    });
    const rows = plugins().getAllByRole('button');
    expect(tabindexes(rows)).toEqual(['0', '-1', '-1']);

    focus(rows[0]);
    await user.keyboard('{ArrowDown}');
    expect(rows[1]).toHaveFocus();
    expect(tabindexes(rows)).toEqual(['-1', '0', '-1']);
    await user.keyboard('{End}');
    expect(rows[2]).toHaveFocus();
    await user.keyboard('{Home}');
    expect(rows[0]).toHaveFocus();

    await user.keyboard('{ArrowDown}{Enter}');
    expect(onOpenPlugin).toHaveBeenCalledTimes(1);
    expect(onOpenPlugin).toHaveBeenCalledWith('beta', expect.objectContaining({ type: 'click' }));
  });
});

describe('what the page tells a person who cannot see it', () => {
  const region = (): HTMLElement => part('announcement');

  it('has one polite live region from the first, empty, with no role of its own', () => {
    mount({ groups: [group('acme', 'Acme', named('staging'))] });

    expect(region()).toHaveAttribute('aria-live', 'polite');
    expect(region()).toHaveAttribute('aria-atomic', 'true');
    expect(region()).not.toHaveAttribute('role');
    expect(region()).toHaveTextContent('');
  });

  it('says what it is told, and says a sentence told twice in a row twice: the node is replaced, not rewritten', () => {
    const { again } = mount({ groups: [group('acme', 'Acme', named('staging'))] });

    again({ announcement: { serial: 1, text: 'Copied staging' } });
    expect(region()).toHaveTextContent('Copied staging');
    const first = region().firstElementChild;

    again({ announcement: { serial: 2, text: 'Copied staging' } });
    expect(region()).toHaveTextContent('Copied staging');
    expect(region().firstElementChild).not.toBe(first);
  });
});

// What the page costs (HM2). Counts, never milliseconds: a render commit is what React reports to a `Profiler`, and a row is drawn when its render function reads its data, so a row whose data is watched says how often it was drawn. A page
// of 200 connections is one commit; a character typed in the field is at most two (the field's own and, if the host defers the narrowing, the list's); and a store that changes one connection draws that row and no other, because a row is
// memoised on its data, which is the same object while the connection is the same (`homeModel.ts`).
describe('what the page costs', () => {
  const many = (count: number): HomeConnectionRow[] =>
    Array.from({ length: count }, (_, at) =>
      connection(`k${String(at)}`, `connection ${String(at).padStart(3, '0')}`),
    );

  function profiled(props: HomeProps) {
    const onRender = vi.fn();
    const tree = (current: HomeProps) => (
      <Profiler id="home" onRender={onRender}>
        <Home {...current} />
      </Profiler>
    );
    const view = render(tree(props));
    return {
      onRender,
      again: (next: HomeProps) => {
        view.rerender(tree(next));
      },
    };
  }

  /** A copy of the row whose state word counts its reads, by the row's key: the row's render function is the one thing that reads it. */
  function watched(row: HomeConnectionRow, reads: Map<string, number>): HomeConnectionRow {
    const copy = { ...row };
    Object.defineProperty(copy, 'word', {
      enumerable: true,
      get: () => {
        reads.set(row.key, (reads.get(row.key) ?? 0) + 1);
        return row.word;
      },
    });
    return copy;
  }

  const plain = (rows: readonly HomeConnectionRow[]): HomeConnectionGroup => ({
    plugin: 'acme',
    label: 'Acme',
    named: false,
    rows,
    waiting: 0,
    unlisted: 0,
  });

  it('draws the rows that are to be seen of a long list, and not the others', () => {
    profiled(propsOf({ groups: [plain(many(300))] }));

    expect(rowsOf(document.body).length).toBeGreaterThan(5);
    expect(rowsOf(document.body).length).toBeLessThan(60);
  });

  it('draws the row of the connection that changed, and no other row', () => {
    const reads = new Map<string, number>();
    const rows = many(12).map((row) => watched(row, reads));
    const props = propsOf({ groups: [plain(rows)] });
    const { again } = profiled(props);
    expect(reads.size).toBe(12);
    reads.clear();

    // The store says one connection is not reachable now: that row is a new object, and the others are the ones the page has.
    const changed = watched({ ...rows[4], role: 'error', word: 'Not reachable' }, reads);
    again({
      ...props,
      model: { ...props.model, groups: [plain(rows.map((row, at) => (at === 4 ? changed : row)))] },
    });

    expect(rowsOf(document.body)[4]).toHaveTextContent(/connection 004.*Not reachable/);
    expect([...reads.keys()]).toEqual(['k4']);
  });

  it('draws no row again for a render that changes none: the same rows and the same handlers', () => {
    const reads = new Map<string, number>();
    const props = propsOf({ groups: [plain(many(12).map((row) => watched(row, reads)))] });
    const { again } = profiled(props);
    reads.clear();

    again({ ...props });

    expect(reads.size).toBe(0);
  });

  // The control of the two above: the counter does see a row being drawn. Hand every row over as a new object, as a store that rebuilt its whole list would, and every row is drawn again.
  it('draws every row again when every row is a new object: the counter counts renders', () => {
    const reads = new Map<string, number>();
    const props = propsOf({ groups: [plain(many(12).map((row) => watched(row, reads)))] });
    const { again } = profiled(props);
    reads.clear();

    again({
      ...props,
      model: { ...props.model, groups: [plain(many(12).map((row) => watched(row, reads)))] },
    });

    expect(reads.size).toBe(12);
  });

  // The glyph of a row follows the window's visual store (`conn:` key), and is the one thing in a row that listens. A change of one connection's visual draws its glyph: no row's render function runs, and no other glyph is touched.
  it('draws the glyph of the connection whose visual the store changed, and no row and no other glyph', () => {
    const reads = new Map<string, number>();
    const store = fakeVisuals();
    const props = propsOf({ groups: [plain(many(12).map((row) => watched(row, reads)))] });
    const onRender = vi.fn();
    render(
      <Profiler id="home" onRender={onRender}>
        <VisualSourceProvider source={store.source}>
          <Home {...props} />
        </VisualSourceProvider>
      </Profiler>,
    );
    expect(store.subscribed.mock.calls.map(([key]) => key)).toEqual(
      many(12).map((row) => `conn:acme/${row.key}`),
    );
    reads.clear();
    onRender.mockClear();

    store.set('conn:acme/k7', { src: '/_visuals/bbbb.png' });

    const pictures = rowsOf(document.body).map(
      (row) => row.querySelector('img')?.getAttribute('src') ?? null,
    );
    expect(pictures.filter((src) => src !== null)).toEqual(['/_visuals/bbbb.png']);
    expect(pictures[7]).toBe('/_visuals/bbbb.png');
    expect(reads.size).toBe(0);
    expect(onRender).toHaveBeenCalledTimes(1);
  });
});

describe('what the connections are drawn as', () => {
  const picture = (row: HTMLElement): string | null =>
    row.querySelector('img')?.getAttribute('src') ?? null;

  it("is the tile the host keeps for the connection, its letters, its glyph or its picture in its own colour, and never the plugin's glyph", () => {
    const store = fakeVisuals({
      'conn:acme/a': { letters: 'AL', tone: 'teal' },
      'conn:acme/b': { src: '/_visuals/aaaa.png', tone: 'blue' },
      'conn:acme/c': { icon: 'database', tone: 'orange' },
    });
    render(
      <VisualSourceProvider source={store.source}>
        <Home {...propsOf({ groups: [group('acme', 'Acme', named('a', 'b', 'c'))] })} />
      </VisualSourceProvider>,
    );
    const tiles = rowsOf(document.body).map((row) => row.querySelector('[data-ov-part="avatar"]'));
    expect(tiles.map((tile) => tile?.getAttribute('data-ov-tone'))).toEqual([
      'teal',
      'blue',
      'orange',
    ]);
    expect(tiles[0]?.querySelector('[data-ov-letters]')?.getAttribute('data-ov-letters')).toBe(
      'AL',
    );
    expect(rowsOf(document.body).map(picture)).toEqual([null, '/_visuals/aaaa.png', null]);
    expect(tiles[2]?.querySelector('[data-ov-glyph]')?.getAttribute('data-ov-glyph')).toBe(
      'database',
    );
  });

  it('is a tile of its own when the window has no store at all', () => {
    mount({ groups: [group('acme', 'Acme', named('a'))] });
    expect(
      rowsOf(document.body)[0]?.querySelector('[data-ov-letters]')?.getAttribute('data-ov-letters'),
    ).toBe('A');
  });
});

describe('a connection of Recent', () => {
  it('has its name on a line of its own, its state and its environment below, and no sign-in', () => {
    const one = connection('r', 'orchard', {
      environment: { word: 'Production', production: true },
      role: 'attention',
      word: 'Needs sign-in',
      signIn: 'Sign in',
    });
    mount({ recent: [one], onSignIn: vi.fn() });
    const drawn = rowsOf(screen.getByRole('region', { name: 'Recent' }))[0];
    expect(nameOf(drawn)).toBe('orchard');
    expect(drawn.querySelector('[data-home-part="name"]')?.nextElementSibling).toHaveTextContent(
      /^Needs sign-in Production Acme/,
    );
    expect(screen.queryByRole('button', { name: 'Sign in' })).toBeNull();
  });
});

describe('a connection whose login was refused', () => {
  it('has a button beside its row that signs in and opens nothing', async () => {
    const onSignIn = vi.fn();
    const { user, onOpenConnection } = mount({
      onSignIn,
      groups: [
        group('acme', 'Acme', [
          connection('north', 'north'),
          connection('south', 'south', {
            word: 'Needs sign-in',
            role: 'attention',
            signIn: 'Sign in',
          }),
        ]),
      ],
    });
    const button = screen.getByRole('button', { name: 'Sign in' });
    expect(button).toHaveAccessibleDescription('south');
    await user.click(button);
    expect(onSignIn).toHaveBeenCalledExactlyOnceWith('acme', 'south');
    expect(onOpenConnection).not.toHaveBeenCalled();
  });
});

describe('a connection whose start is under way', () => {
  it('has a button beside its row that cancels, once the start takes long', () => {
    vi.useFakeTimers();
    try {
      const onCancel = vi.fn();
      const { onOpenConnection } = mount({
        onCancel,
        groups: [
          group('acme', 'Acme', [
            connection('north', 'north', { word: 'Connecting…', role: 'progress', busy: true }),
          ]),
        ],
      });
      expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull();
      act(() => {
        vi.advanceTimersByTime(2_500);
      });
      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
      expect(onCancel).toHaveBeenCalledExactlyOnceWith('acme', 'north');
      expect(onOpenConnection).not.toHaveBeenCalled();
    } finally {
      vi.useRealTimers();
    }
  });
});

describe('two connections with one long name', () => {
  it('draw the end that tells them apart, and say the whole name when pointed at', () => {
    const whole = 'payments-production-europe-west-cluster (ab12cd34)';
    mount({
      groups: [group('acme', 'Acme', [connection('a', whole, { given: whole.slice(0, -11) })])],
    });
    const name = connections().querySelector('[data-home-part="name"]');
    expect(name).toHaveAttribute('data-ov-tip', whole);
    expect(name?.querySelector('[data-shell-part="cutTail"]')?.textContent).toMatch(/ab12cd34\)$/);
  });
});

describe('the tile of a connection that the window does not hold yet', () => {
  it('stands in the row as the one of a listed connection does, so that nothing moves when the list comes', () => {
    const listed = connection('a', 'orders');
    const unread = { ...listed, role: 'progress' as const, word: 'Reading', closed: true };
    const { again } = mount({ groups: [group('acme', 'Acme', [unread])] });
    const shape = () => {
      const [row] = rowsOf(connections());
      const tile = row?.querySelector('[data-ov-part="avatar"]');
      return [row?.className, row?.childElementCount, tile?.getAttribute('data-ov-size')];
    };
    const before = shape();

    again({ groups: [group('acme', 'Acme', [listed])] });

    expect(shape()).toEqual(before);
  });
});
