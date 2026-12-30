import { cleanup, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { standInSeat } from './chrome/testing';
import { makeNotices, manualClock } from './core/notices/testing';
import { createCentre } from './notices/centreControl';
import { createNoticesAnnouncer, type NoticesBindings } from './notices/host';
import { staticPanel } from './panel/testing';
import type { ShellRegistration } from './registration';
import { Shell } from './Shell';
import { StatusBar } from './StatusBar';
import { TabsProvider } from './tabs/context';
import userEvent from '@testing-library/user-event';
import { StaticShell, staticTabs } from './testing';

// What the status bar draws, in the order it draws it: the panel's toggle, the active tab's path, the items the host seats, and the notification bell. These are the parts and their order, which the bar's geometry is made of; the rectangles are the probes'.

afterEach(cleanup);

const registration: ShellRegistration = { plugin: { name: 'Acme' } };
const WIDGETS = { title: 'Widgets', icon: 'box', path: ['Acme', 'north', 'Widgets'] } as const;

function notices(): NoticesBindings {
  const announcer = createNoticesAnnouncer();
  return {
    store: makeNotices({ announce: announcer.announce }, manualClock()).store,
    announcer,
    centre: createCentre(),
  };
}

type Extras = { readonly panel?: boolean; readonly notices?: boolean; readonly items?: boolean };

function mount({ panel = true, notices: withNotices = true, items = true }: Extras = {}) {
  render(
    <Shell
      registration={registration}
      tabs={staticTabs([WIDGETS])}
      renderPage={() => null}
      empty={null}
      panel={panel ? staticPanel() : undefined}
      notices={withNotices ? notices() : undefined}
      chrome={
        items
          ? {
              statusBar: standInSeat('host-item', 'Host item'),
              topBar: standInSeat('top-item', 'Top item'),
            }
          : undefined
      }
    />,
  );
  return screen.getByRole('contentinfo', { name: 'Status bar' });
}

/** What each child of the bar is, by its role or else its tag: the bar's parts in the order they are laid out. */
const partsOf = (bar: HTMLElement): readonly string[] =>
  [...bar.children].map((child) => child.getAttribute('role') ?? child.tagName.toLowerCase());

describe('the status bar', () => {
  it('keeps what tells a long name of the path from another place, and leaves one alone whole to its end', () => {
    const west = 'harbor-production-payments-west-primary';
    const east = 'harbor-production-payments-east-primary';
    const ends = (...names: string[]) => {
      const units = names.map((name) => ({
        id: name,
        places: [{ id: name, name, app: 'Acme', kept: false }],
      }));
      const said = { units, chosen: undefined };
      const { container, unmount } = render(
        <TabsProvider
          store={staticTabs([{ title: 'Widgets', icon: 'box', path: ['Acme', west, 'Widgets'] }])}
        >
          <StatusBar
            platform="mac"
            places={{
              getSnapshot: () => said,
              subscribe: () => () => undefined,
              of: () => 'home',
              here: () => 'home',
              choose: () => undefined,
              home: () => undefined,
              switcher: () => [],
              itemsOf: () => [],
            }}
          />
        </TabsProvider>,
      );
      expect(container.querySelector('nav')).toHaveTextContent(west);
      const kept = [...container.querySelectorAll('nav li:nth-child(2) [data-ov-text]')].map(
        (part) => part.getAttribute('data-ov-text'),
      );
      unmount();
      return kept;
    };
    expect(ends(west, east)).toContain('west-primary');
    expect(ends(west)).not.toContain('west-primary');
  });

  it('draws the panel toggle, the place of the session, the path, the items the host seats and the bell, in that order', () => {
    const bar = mount();

    expect(partsOf(bar)).toEqual(['div', 'nav', 'span', 'button']);
    const [side, path, item, bell] = [...bar.children];
    const [toolbar, session] = [...(side as HTMLElement).children];
    expect(
      within(toolbar as HTMLElement)
        .getAllByRole('button')
        .map((button) => button.getAttribute('data-shell-part')),
    ).toEqual(['panelToggle']);
    expect(session).toBeEmptyDOMElement();
    expect(path).toBe(screen.getByRole('navigation', { name: 'Current resource' }));
    expect(item).toBe(screen.getByTestId('host-item'));
    expect(bell).toBe(bar.querySelector('[data-notices-part="bell"]'));
  });

  it('draws the toggle for a window that has a panel, named Panel, pressed while the panel is open', () => {
    const bar = mount();

    const toggle = within(bar).getByRole('button', { name: 'Panel' });
    expect(toggle).toHaveAttribute('aria-pressed', 'false');
    expect(toggle).toHaveAttribute('data-shell-part', 'panelToggle');
    expect(bar.firstElementChild).toContainElement(toggle);
  });

  it('has the tools of a closed panel, each a way in, and one way out in the place of the first while it is open', async () => {
    const user = userEvent.setup();
    const tools = [
      { id: 'terminal', label: 'Terminal', icon: 'square-terminal', order: 10 },
      { id: 'logs', label: 'Logs', icon: 'scroll-text', order: 20 },
    ];
    const panel = staticPanel({ tools, sessions: [{ tool: 'logs', title: 'orders' }] });
    render(<StaticShell registration={{ plugin: { name: 'Acme' } }} panel={panel} />);
    const bar = screen.getByRole('contentinfo', { name: 'Status bar' });
    const words = () => within(bar).queryByRole('toolbar', { name: 'Panel' });
    expect(
      within(words() ?? bar)
        .getAllByRole('button')
        .map((one) => one.getAttribute('aria-label')),
    ).toEqual(['Terminal', 'Logs']);
    await user.click(within(bar).getByRole('button', { name: 'Logs' }));
    expect(panel.store.getSnapshot()).toMatchObject({ open: true, tool: 'logs' });
    expect(words()).toBeNull();
    await user.click(within(bar).getByRole('button', { name: 'Panel' }));
    expect(panel.store.getSnapshot().open).toBe(false);
    expect(words()).not.toBeNull();
  });

  it('draws the path as the model gives it: the last crumb is the page, the others are text here as they have no route', () => {
    const bar = mount();

    const crumbs = within(
      within(bar).getByRole('navigation', { name: 'Current resource' }),
    ).getAllByRole('listitem');
    expect(crumbs.map((crumb) => crumb.textContent)).toEqual(['Acme', 'north', 'Widgets']);
    expect(crumbs.map((crumb) => crumb.getAttribute('aria-current'))).toEqual([null, null, 'page']);
  });

  it('draws only the path where the window has no panel, no notices and the host seats nothing', () => {
    const bar = mount({ panel: false, notices: false, items: false });

    expect(partsOf(bar)).toEqual(['nav']);
  });

  it('draws no toggle without a panel and no bell without notices, and keeps what the host seats', () => {
    const bar = mount({ panel: false, notices: false });

    expect(partsOf(bar)).toEqual(['nav', 'span']);
    expect(within(bar).queryByRole('button', { name: 'Panel' })).toBeNull();
  });
});
