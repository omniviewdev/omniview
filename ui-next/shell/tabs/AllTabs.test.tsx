import { MenuHost } from '@omniviewdev/kit';
import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { areaWorld, boot, stackPage } from '../core/tabs/testing';
import { areaTabs } from '../frame/areaTabs';
import { StaticShell, staticTabs, type StaticPage } from '../testing';
import { TabsProvider } from './context';
import { TabStrip } from './TabStrip';

const PAGES: readonly StaticPage[] = [
  { title: 'orders-api · Worker', icon: 'box', path: ['Acme', 'orders-api'], scope: 'north' },
  { title: 'payments-api · Worker', icon: 'box', path: ['Acme', 'payments-api'], scope: 'south' },
  { title: 'Entries', icon: 'layers', path: ['Acme', 'Entries'], scope: 'north' },
];

// jsdom lays nothing out: whether the faces fit is what the scroller says of its own widths.
let widths = { scroll: 300, client: 300 };
// jsdom does not apply the browser's `:popover-open` display rule.
const shown = document.createElement('style');
shown.textContent = '[popover][data-test-popover-open] { display: block !important; }';
beforeEach(() => {
  document.head.append(shown);
  widths = { scroll: 300, client: 300 };
  vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockImplementation(() => widths.scroll);
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockImplementation(() => widths.client);
});
afterEach(() => {
  cleanup();
  shown.remove();
  vi.restoreAllMocks();
});

function mount(fits: boolean) {
  widths = { scroll: fits ? 300 : 900, client: 300 };
  const tabs = staticTabs(PAGES);
  render(<StaticShell registration={{ plugin: { name: 'Acme' } }} tabs={tabs} />);
  return tabs;
}

const button = () => screen.queryByRole('button', { name: 'All tabs' });
const popover = () => screen.getByLabelText('All tabs', { selector: '[role="dialog"]' });
const search = () => screen.getByLabelText('Search tabs', { selector: 'input' });
const inList = (label: string) => within(popover()).getByLabelText(label, { selector: 'button' });

async function openList() {
  const user = userEvent.setup();
  await user.click(await screen.findByRole('button', { name: 'All tabs' }));
  await screen.findByLabelText('Search tabs', { selector: 'input' });
  // The keyboard is in the search as soon as the list is there.
  await vi.waitFor(() => {
    expect(document.activeElement).toBe(
      screen.getByLabelText('Search tabs', { selector: 'input' }),
    );
  });
  const list = within(popover());
  const names = () =>
    list
      .queryAllByRole('listitem')
      .map((row) => within(row).getAllByRole('button')[0].getAttribute('aria-label'));
  return { user, names };
}

describe('the list of all tabs', () => {
  it('has a button only while some face is out of view', async () => {
    mount(false);
    expect(await screen.findByRole('button', { name: 'All tabs' })).toBeInTheDocument();
    cleanup();

    mount(true);
    expect(button()).toBeNull();
  });

  it('keeps the tab on screen whole in the commit its button takes room from the strip in', async () => {
    const box = (left: number, right: number) => DOMRect.fromRect({ x: left, width: right - left });
    // The strip is 32 px narrower once the button stands beside it, and its last tab is the one on screen.
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function rect(
      this: HTMLElement,
    ) {
      return this.dataset.shellPart === 'tab'
        ? box(764, 900)
        : box(0, document.querySelector('[data-all-tabs]') === null ? 900 : 868);
    });
    let left = 0;
    const scrolled = vi
      .spyOn(HTMLElement.prototype, 'scrollLeft', 'set')
      .mockImplementation((to) => {
        left = to;
      });
    mount(false);
    await screen.findByRole('button', { name: 'All tabs' });
    expect(scrolled).toHaveBeenCalled();
    expect(left).toBe(32);
  });

  it('lists every tab with the one on screen marked, and finds by name, kind and connection', async () => {
    mount(false);
    const { user, names } = await openList();
    expect(names()).toEqual([
      'orders-api · Worker, north',
      'payments-api · Worker, south',
      'Entries, north',
    ]);
    expect(inList('orders-api · Worker, north')).toHaveAttribute('aria-current', 'page');

    await user.type(search(), 'worker south');
    expect(names()).toEqual(['payments-api · Worker, south']);
    await user.clear(search());
    await user.type(search(), 'nothing');
    expect(names()).toEqual([]);
    expect(screen.getByText('No tab matches')).toBeInTheDocument();
  });

  it('goes to a tab and closes tabs from the keyboard', async () => {
    const tabs = mount(false);
    const ids = tabs.getSnapshot().order;
    const { user, names } = await openList();
    await user.click(search());
    await user.keyboard('{ArrowDown}{ArrowDown}{Delete}');
    expect(tabs.getSnapshot().order).toEqual([ids[0], ids[2]]);
    expect(names()).toEqual(['orders-api · Worker, north', 'Entries, north']);
    // The keyboard stays in the list, on the row that took the closed one's place.
    expect(document.activeElement).toHaveAttribute('aria-label', 'Entries, north');
    await user.keyboard('{Enter}');
    expect(tabs.getSnapshot().active).toBe(ids[2]);
    expect(screen.queryByLabelText('All tabs', { selector: '[role="dialog"]' })).toBeNull();
  });

  it('gives the keyboard to the tab that is left when it goes', async () => {
    const tabs = mount(false);
    const { user } = await openList();
    await user.click(search());
    await user.keyboard('{ArrowDown}{Delete}{Delete}');
    expect(tabs.getSnapshot().order).toHaveLength(1);
    expect(screen.getByRole('tab')).toHaveFocus();
  });

  it('closes a tab by its own control, and Enter in the search goes to the first match', async () => {
    const tabs = mount(false);
    const ids = tabs.getSnapshot().order;
    const { user } = await openList();
    await user.click(inList('Close orders-api · Worker'));
    expect(tabs.getSnapshot().order).toEqual([ids[1], ids[2]]);
    await user.type(search(), 'entries{Enter}');
    expect(tabs.getSnapshot().active).toBe(ids[2]);
  });

  it('follows a tab that another window of the model added or removed while it is open', async () => {
    const tabs = mount(false);
    const { names } = await openList();
    act(() => {
      tabs.close(tabs.getSnapshot().order[2]);
    });
    expect(names()).toHaveLength(2);
  });

  it('stays open while its own closes make every face fit, and its button goes once it is closed', async () => {
    mount(false);
    const { user, names } = await openList();
    widths = { scroll: 300, client: 300 };
    await user.click(within(popover()).getByLabelText('Close Entries', { selector: 'button' }));
    expect(names()).toHaveLength(2);
    await user.keyboard('{Escape}');
    expect(button()).toBeNull();
    // The keyboard goes to the tab on screen, not to the page.
    expect(document.activeElement).toBe(screen.getByRole('tab', { selected: true }));
  });

  it('counts its own room back in, so it goes once the faces would fit without it', async () => {
    vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockImplementation(function (
      this: HTMLElement,
    ) {
      return this.hasAttribute('data-all-tabs') ? 28 : 0;
    });
    const tabs = mount(false);
    await screen.findByRole('button', { name: 'All tabs' });
    // 20 px over what is left beside the button, which is 12 px under the room without it.
    widths = { scroll: 320, client: 300 };
    act(() => {
      tabs.close(tabs.getSnapshot().order[2]);
    });
    expect(button()).toBeNull();
  });

  it('gives Tab every row and cross, and isolates the direction of what a row says', async () => {
    mount(false);
    await openList();
    for (const name of ['orders-api · Worker, north', 'Close orders-api · Worker']) {
      expect(inList(name)).toHaveAttribute('tabindex', '0');
    }

    expect(within(popover()).getAllByText('north')[0].closest('[dir]')).toHaveAttribute(
      'dir',
      'auto',
    );
  });

  it('puts the tabs of each connection under its name, in the order of the strip, and drops a heading with no match', async () => {
    widths = { scroll: 900, client: 300 };
    const h = boot({ home: false, world: areaWorld() });
    const add = (name: string, connection: string) =>
      h.open(stackPage('service', { name, connection }), { how: 'new' });
    const eu = add('api', 'eu');
    add('api', 'us');
    const web = add('web', 'eu');
    render(<StaticShell registration={{ plugin: { name: 'Stack' } }} tabs={h.store} />);
    const { user, names } = await openList();
    const groups = () =>
      within(popover())
        .getAllByRole('list')
        .map((list) => [
          document.getElementById(list.getAttribute('aria-labelledby') ?? '')?.textContent,
          within(list).getAllByRole('listitem').length,
        ]);
    expect(groups()).toEqual([
      ['eu (north)', 2],
      ['us (north)', 1],
    ]);
    expect(within(popover()).getAllByText('eu (north)')).toHaveLength(1);
    expect(names().map((name) => name?.split(',')[0])).toEqual([
      'api · Service',
      'web · Service',
      'api · Service',
    ]);

    // The keyboard goes through the groups as through one list.
    await user.keyboard('{ArrowDown}{ArrowDown}{Delete}');
    expect(h.ids()).not.toContain(web);
    await user.type(search(), 'us');
    expect(groups()).toEqual([['us (north)', 1]]);
    await user.keyboard('{Enter}');
    expect(h.active()).not.toBe(eu);
  });

  it('holds every tab of the window beside the row of one place: that one first, then the others in the order of the places', async () => {
    const h = boot({ home: false, world: areaWorld() });
    const add = (name: string, connection: string) =>
      h.open(stackPage('service', { name, connection }), { how: 'new' });
    const eu = add('api', 'eu');
    add('mail', 'us');
    add('web', 'ap');
    const of = (id: string) => h.store.areaOf(id) ?? '';
    const row = areaTabs(h.store, of, () => of(h.active() ?? ''));
    const unit = (id: string) => ({
      id,
      places: [{ id: of(id), name: id, app: 'Stack', kept: false }],
    });
    const said = { units: [...h.ids()].reverse().map(unit) };
    const places = { getSnapshot: () => said, subscribe: () => () => undefined };
    const strip = () => (
      <MenuHost>
        <TabsProvider store={h.store}>
          <TabsProvider store={row}>
            <TabStrip prefix="t" panelId="p" onNewTab={undefined} places={places} />
          </TabsProvider>
        </TabsProvider>
      </MenuHost>
    );
    act(() => {
      h.store.activate(h.ids()[1]);
    });
    // Its only tab fits: those of the others are what is out of view.
    widths = { scroll: 100, client: 300 };
    render(strip());
    expect(screen.getAllByRole('tab')).toHaveLength(1);
    const { user, names } = await openList();
    const first = () => names().map((name) => name?.split(' ·')[0]);
    expect(first()).toEqual(['mail', 'web', 'api']);
    await user.type(search(), 'eu');
    expect(first()).toEqual(['api']);
    await user.keyboard('{Enter}');
    expect(h.active()).toBe(eu);
  });

  it('has its button while the only tab of the window is of another place', async () => {
    const h = boot({ home: false, world: areaWorld() });
    h.open(stackPage('service', { name: 'api', connection: 'eu' }), { how: 'new' });
    const row = areaTabs(
      h.store,
      (id) => h.store.areaOf(id) ?? '',
      () => 'elsewhere',
    );
    widths = { scroll: 0, client: 300 };
    render(
      <MenuHost>
        <TabsProvider store={h.store}>
          <TabsProvider store={row}>
            <TabStrip prefix="t" panelId="p" onNewTab={undefined} />
          </TabsProvider>
        </TabsProvider>
      </MenuHost>,
    );
    expect(screen.queryAllByRole('tab')).toHaveLength(0);
    const { names } = await openList();
    expect(names()).toHaveLength(1);
  });

  it('has the keyboard in the search each time it opens', async () => {
    mount(false);
    const { user } = await openList();
    await user.keyboard('{Escape}');
    await openList();
  });
});
