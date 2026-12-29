import { act, fireEvent, render, screen, within } from '@testing-library/react';
import type { ComponentProps } from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { releases as real } from 'virtual:releases';
import { UpdatesContext } from '../updates/context';
import type { Release } from './core/types';
import { Prose, type Opener } from './parts';
import { change, RELEASES } from './fixtures';
import { keepSeenIn, readSeen, writeSeen } from './seen';
import WhatsNewPage, { WhatsNew } from './WhatsNewPage';

vi.mock('../openExternal', () => ({ openExternal: vi.fn(async () => undefined) }));

const nothing = () => undefined;
const show = (running: string | undefined, releases = RELEASES, opener: Opener = () => nothing) =>
  render(<WhatsNew opener={opener} releases={releases} running={running} />);
const card = (name: string) => {
  const heading = screen.getByRole('heading', { name, level: 3 });
  return within(heading.closest<HTMLElement>('[data-ov-part="section-card"]')!);
};

beforeEach(() => {
  // No host: the record holds in the window.
  keepSeenIn({ read: async () => undefined, write: async () => undefined });
  keepSeenIn(undefined);
  // The test DOM has no modal dialogs.
  HTMLDialogElement.prototype.showModal = function showModal() {
    this.open = true;
  };
  HTMLDialogElement.prototype.close = function close() {
    this.open = false;
  };
});

describe('the page', () => {
  it('shows a large release: what to do, the highlights, every change by area', () => {
    void writeSeen({ version: '0.37.0', from: '0.36.0', toDo: ['access'], done: [] });
    show('0.37.0');
    expect(screen.getByRole('heading', { name: 'Omniview 0.37.0' })).toBeVisible();
    expect(screen.getByRole('list', { name: 'Versions' })).toHaveTextContent('0.36.00.37.0');
    expect(card('To do').getByRole('checkbox')).not.toBeChecked();
    expect(screen.getByRole('heading', { name: '4 changes' })).toBeVisible();
    expect(screen.queryByText('The sdk')).toBeNull();
    const reel = within(screen.getByRole('region', { name: 'Highlights' }));
    expect(reel.getByRole('img', { name: 'A Deployment at an earlier time' })).toBeVisible();
    fireEvent.click(reel.getByRole('button', { name: 'Themes' }));
    expect(reel.getByRole('img', { name: 'One page in four themes' })).toBeVisible();
  });

  it('keeps the steps that were ticked', () => {
    void writeSeen({ version: '0.37.0', from: '0.36.0', toDo: ['access'], done: [] });
    const { unmount } = show('0.37.0');
    fireEvent.click(card('To do').getByRole('checkbox'));
    expect(readSeen()?.done).toEqual(['access']);
    unmount();
    show('0.37.0');
    expect(card('To do').getByRole('checkbox')).toBeChecked();
  });

  it('says what a pin points at, and shows the picture larger', () => {
    show('0.37.0');
    const pin = screen.getByRole('button', { name: 'Drag to an earlier time' });
    fireEvent.click(pin);
    expect(pin).toHaveAttribute('aria-expanded', 'true');
    fireEvent.click(
      within(screen.getByRole('region', { name: 'Highlights' })).getByRole('button', {
        name: 'Enlarge: A Deployment at an earlier time',
      }),
    );
    expect(screen.getByRole('dialog', { name: 'Topology' })).toBeVisible();
  });

  it('narrows the changes by kind, area and words', () => {
    show('0.37.0');
    const all = within(screen.getByRole('region', { name: 'All changes' }));
    const titles = () => all.getAllByRole('heading', { level: 4 }).map((node) => node.textContent);
    fireEvent.click(within(all.getByRole('navigation')).getByRole('button', { name: /Terminal/ }));
    expect(titles()).toEqual(['Search']);
    fireEvent.click(within(all.getByRole('navigation')).getByRole('button', { name: /Terminal/ }));
    fireEvent.change(all.getByRole('searchbox'), { target: { value: 'nothing like it' } });
    expect(all.getByText('No matches')).toBeVisible();
  });

  it('opens a page that a change names, and offers no button for one the window does not have', () => {
    const run = vi.fn();
    const { unmount } = show(
      '0.37.0',
      RELEASES,
      vi.fn(() => run),
    );
    const open = screen.getAllByRole('button', { name: 'Open' }).at(0);
    expect(open).toHaveAccessibleDescription('Data sources');
    fireEvent.click(open ?? document.body);
    expect(run).toHaveBeenCalledOnce();
    unmount();
    show(
      '0.37.0',
      RELEASES,
      vi.fn(() => undefined),
    );
    expect(screen.queryByRole('button', { name: 'Open' })).toBeNull();
  });

  it('merges skipped versions, and does not count a fix of what is new itself', () => {
    void writeSeen({ version: '0.37.1', from: '0.36.0', done: [] });
    show('0.37.1');
    expect(screen.getByRole('heading', { name: '5 changes' })).toBeVisible();
    expect(card('Fixes to new features').getByRole('button')).toHaveAttribute(
      'aria-expanded',
      'false',
    );
  });

  it('gives highlights the room of a picture only where one has a picture', () => {
    const { unmount } = show('0.37.0');
    expect(screen.getByRole('region', { name: 'Highlights' })).not.toHaveAttribute('data-plain');
    unmount();
    show(
      '0.37.0',
      RELEASES.map((release) => ({
        ...release,
        changes: release.changes.map(({ media, ...one }) =>
          media === undefined ? one : { ...one, keys: { mac: '⌘K', other: 'Ctrl+K' } },
        ),
      })),
    );
    expect(screen.getByRole('region', { name: 'Highlights' })).toHaveAttribute('data-plain');
  });

  it('shows one highlight beside its words, and changes without a picture whole', () => {
    show('0.37.1');
    expect(screen.getByRole('region', { name: 'Highlight' })).toHaveTextContent('Fix all');
    fireEvent.change(screen.getByRole('combobox', { name: 'Version' }), {
      target: { value: '0.37.0' },
    });
    expect(screen.getByRole('heading', { name: 'Omniview 0.37.0' })).toBeVisible();
  });

  it('draws a release without a picture as one list, and nothing visible as that', () => {
    const { unmount } = show('0.37.2');
    expect(screen.queryByRole('region')).toBeNull();
    expect(card('Changes').getByText('High')).toBeVisible();
    unmount();
    show('0.37.3');
    expect(screen.getByText('No visible changes')).toBeVisible();
    expect(
      card('Maintenance').getByText('Passes on the traces that plugins record.'),
    ).toBeVisible();
  });

  it('has nothing to do for a first install, or for a release that was picked', () => {
    void writeSeen({ version: '0.37.0', done: [] });
    const { unmount } = show('0.37.0');
    expect(screen.queryByRole('heading', { name: 'To do' })).toBeNull();
    unmount();
    void writeSeen({ version: '0.37.1', from: '0.37.0', done: [] });
    show('0.37.1');
    fireEvent.change(screen.getByRole('combobox', { name: 'Version' }), {
      target: { value: '0.37.0' },
    });
    expect(screen.queryByRole('heading', { name: 'To do' })).toBeNull();
  });

  it('keeps a step through a patch until it is done', () => {
    void writeSeen({ version: '0.37.3', from: '0.37.0', toDo: ['access'], done: [] });
    const { unmount } = show('0.37.3');
    fireEvent.click(card('To do').getByRole('checkbox', { name: 'The access' }));
    expect(card('To do').getByRole('checkbox')).toBeChecked();
    unmount();
    show('0.37.3');
    expect(screen.queryByRole('heading', { name: 'To do' })).toBeNull();
  });

  it('keeps a step through a larger update, a way back and a version nobody wrote of', () => {
    void writeSeen({
      version: '0.37.0',
      from: '0.36.0',
      newest: '0.37.0',
      toDo: ['access'],
      done: [],
    });
    const next: readonly Release[] = [
      ...RELEASES,
      { version: '0.39.0', areas: {}, changes: [change('later')] },
    ];
    for (const version of ['0.39.0', '0.39.1', '0.37.0']) {
      const { unmount } = show(version, next);
      expect(card('To do').getByRole('checkbox', { name: 'The access' })).not.toBeChecked();
      unmount();
    }
  });

  it('has a step of this update that a longer way would not have, and none that this version does not hold', () => {
    const boards: readonly Release[] = [
      ...RELEASES,
      { version: '0.38.0', areas: {}, changes: [change('boards', { kind: 'new' })] },
      {
        version: '0.39.0',
        areas: {},
        changes: [
          change('boards-gone', {
            kind: 'removed',
            breaking: true,
            removes: 'boards',
            action: 'Export them.',
          }),
        ],
      },
    ];
    void writeSeen({
      version: '0.39.0',
      from: '0.38.0',
      toDo: ['access', 'boards-gone'],
      done: [],
    });
    const { unmount } = show('0.39.0', boards);
    const names = () =>
      card('To do')
        .getAllByRole('checkbox')
        .map((box) => box.getAttribute('aria-label') ?? box.closest('label')?.textContent);
    expect(names()).toHaveLength(2);
    unmount();
    void writeSeen({
      version: '0.38.0',
      from: '0.39.0',
      toDo: ['access', 'boards-gone'],
      done: [],
    });
    show('0.38.0', boards);
    expect(card('To do').getByRole('checkbox', { name: 'The access' })).toBeVisible();
    expect(names()).toHaveLength(1);
  });

  it('goes to what an area holds where the page was scrolled past it, and moves nothing but its own pane', () => {
    render(
      <div data-testid="pane" style={{ overflowY: 'auto' }}>
        <WhatsNew opener={() => nothing} releases={RELEASES} running="0.37.0" />
      </div>,
    );
    const pane = screen.getByTestId('pane');
    const areas = screen.getByRole('navigation', { name: 'Areas' });
    const top = vi.spyOn(Element.prototype, 'getBoundingClientRect');
    const reached = vi.fn<(at?: unknown) => void>();
    pane.scrollBy = reached;
    // It would move the window's own page too, and with it the tabs.
    const whole = vi.fn<() => void>();
    Element.prototype.scrollIntoView = whole;
    const [first, second] = within(areas).getAllByRole('button');
    fireEvent.click(first);
    expect(reached).not.toHaveBeenCalled();
    top.mockImplementation(function rect(this: Element) {
      return new DOMRect(0, this === areas ? 52 : this === pane ? 40 : -900, 10, 10);
    });
    fireEvent.click(second);
    expect(reached).toHaveBeenCalledWith({ top: -940 });
    expect(whole).not.toHaveBeenCalled();
    top.mockRestore();
  });

  it('keeps the ticks of two windows', () => {
    const steps: readonly Release[] = [
      {
        version: '0.38.0',
        areas: {},
        changes: [change('a', { action: 'Do A.' }), change('b', { action: 'Do B.' })],
      },
    ];
    // Not told yet: all that the update asks for.
    void writeSeen({ version: '0.38.0', from: '0.37.0', untold: true, done: [] });
    const [one, other] = [show('0.38.0', steps), show('0.38.0', steps)];
    fireEvent.click(within(one.container).getByRole('checkbox', { name: 'The a' }));
    fireEvent.click(within(other.container).getByRole('checkbox', { name: 'The b' }));
    expect(readSeen()?.done).toEqual(['a', 'b']);
    expect(within(one.container).getByRole('checkbox', { name: 'The b' })).toBeChecked();
  });

  it('shows the update that is told now, also when it was open before', () => {
    void writeSeen({ version: '0.37.0', from: '0.36.0', newest: '0.37.0', done: [] });
    show('0.37.1');
    const versions = screen.getByRole('list', { name: 'Versions' });
    expect(versions).toHaveTextContent('0.37.00.37.1');
    act(() => {
      void writeSeen({ version: '0.37.1', from: '0.37.0', newest: '0.37.1', done: [] });
    });
    expect(screen.getByRole('list', { name: 'Versions' })).toHaveTextContent('0.37.00.37.1');
  });

  it('lists only fixes as fixes to new features', () => {
    const gone: readonly Release[] = [
      ...RELEASES.slice(0, 1),
      {
        version: '0.38.0',
        areas: {},
        changes: [change('x', { highlight: 1 }), change('try', { kind: 'new' })],
      },
      {
        version: '0.38.1',
        areas: {},
        changes: [change('no', { kind: 'removed', removes: 'try' })],
      },
    ];
    void writeSeen({ version: '0.38.1', from: '0.37.0', done: [] });
    show('0.38.1', gone);
    expect(screen.getByRole('region', { name: 'Highlight' })).toBeVisible();
    expect(screen.queryByRole('heading', { name: 'Fixes to new features' })).toBeNull();
  });

  it('says that it has no notes of a release, and where they are', () => {
    show('0.35.0');
    expect(screen.getByText('No release notes for 0.35.0')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Open on GitHub' })).toBeVisible();
  });
});

describe('the words of a change', () => {
  it.each([
    ['Press **Save** and `run`.', '<p>Press <strong>Save</strong> and <code>run</code>.</p>'],
    ['A lone ` stays, and ** too', '<p>A lone ` stays, and ** too</p>'],
    ['**', '<p>**</p>'],
    ['Again\n\nAgain', '<p>Again</p><p>Again</p>'],
    ['<img src=x>', '<p>&lt;img src=x&gt;</p>'],
  ])('%s', (text, html) => {
    const { container } = render(<Prose text={text} />);
    expect(container.firstElementChild?.innerHTML).toBe(html);
  });
});

describe('before the running version is known', () => {
  const page = (snapshot: { status?: { version: string }; error: string }) =>
    render(
      <UpdatesContext
        value={
          {
            updates: { subscribe: () => () => undefined, getSnapshot: () => snapshot },
          } as unknown as NonNullable<ComponentProps<typeof UpdatesContext>['value']>
        }
      >
        <WhatsNewPage opener={() => undefined} />
      </UpdatesContext>,
    );

  it('waits, and says no version that may be wrong', () => {
    const waiting = { error: '' };
    page(waiting);
    expect(screen.queryByRole('combobox')).toBeNull();
  });

  it('shows the newest release where it cannot be read, never what waits', () => {
    const failed = { error: 'down' };
    page(failed);
    expect(screen.getByRole('combobox', { name: 'Version' })).toHaveValue(
      real.findLast(({ version }) => version !== 'next')?.version,
    );
  });
});

it('draws every release of this repository', () => {
  for (const { version } of real) {
    const { unmount } = show(version === 'next' ? 'dev' : version, real);
    expect(screen.getByRole('combobox', { name: 'Version' })).toHaveValue(version);
    unmount();
  }
});
