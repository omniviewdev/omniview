import { MenuHost } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { boot, cloudPage } from '../core/tabs/testing';
import { Shell } from '../Shell';
import { installPopover } from '../notices/testing';
import { useReportSettled } from './settle';

// Back and Forward walk the history of the tab on screen. The model is the real one over the fixture world's invented plugins; a page says only which page it is.

// A page that draws at once, so the tab shows it in the commit that moves it: what these tests ask of the pages is where Back and Forward lead, not how long the shell holds the page that was there (`PageHost.test.tsx`).
function Page({ name }: { readonly name: string }) {
  useReportSettled(true);
  return <p>{`page ${name}`}</p>;
}

function mount() {
  const h = boot({ home: false });
  const [first, second] = h.openAll(['alpha', 'other']);
  h.store.goto(1);
  render(
    <MenuHost>
      <Shell
        registration={{ plugin: { name: 'Cloud' } }}
        tabs={h.store}
        renderPage={({ location }) => (
          <Page
            name={
              location.route.kind === 'extension-view'
                ? location.route.offer
                : location.route.contribution
            }
          />
        )}
        empty={null}
      />
    </MenuHost>,
  );
  return { h, first: first, second: second, user: userEvent.setup() };
}

const back = () => screen.getByRole('button', { name: 'Back' });
const forward = () => screen.getByRole('button', { name: 'Forward' });
const onScreen = () =>
  screen
    .getAllByText(/^page /)
    .find((element) => element.closest<HTMLElement>('[data-page-slot]')?.style.display !== 'none')
    ?.textContent;

beforeEach(installPopover);
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('the group', () => {
  it('is a group named Navigation holding Back and Forward, in that order', () => {
    mount();

    const group = screen.getByRole('group', { name: 'Navigation' });
    expect(
      within(group)
        .getAllByRole('button')
        .map((button) => button.getAttribute('aria-label')),
    ).toEqual(['Back', 'Forward']);
  });
});

describe('with no history', () => {
  it('says why each does nothing, through aria-disabled and a description, and stays focusable', async () => {
    const { user } = mount();

    expect(back()).toHaveAttribute('aria-disabled', 'true');
    expect(back()).toHaveAccessibleDescription('There is no earlier page in this tab');
    expect(forward()).toHaveAttribute('aria-disabled', 'true');
    expect(forward()).toHaveAccessibleDescription('There is no later page in this tab');
    expect(back()).not.toBeDisabled();

    await user.tab();
    expect(back()).toHaveFocus();
    await user.tab();
    expect(forward()).toHaveFocus();
  });

  it('does nothing when it is pressed', async () => {
    const { h, user } = mount();
    const before = h.state();

    await user.click(back());
    await user.click(forward());

    expect(h.state()).toBe(before);
  });
});

describe('with history', () => {
  it('walks the history of the tab on screen: Back to the page before, then Forward again', async () => {
    const { h, first, user } = mount();
    act(() => {
      h.store.navigate(first, cloudPage('beta'));
    });
    expect(onScreen()).toBe('page beta');
    expect(back()).not.toHaveAttribute('aria-disabled');
    expect(back()).not.toHaveAccessibleDescription();
    expect(forward()).toHaveAttribute('aria-disabled', 'true');

    await user.click(back());
    expect(onScreen()).toBe('page alpha');
    expect(back()).toHaveAttribute('aria-disabled', 'true');
    expect(forward()).not.toHaveAttribute('aria-disabled');

    await user.click(forward());
    expect(onScreen()).toBe('page beta');
    expect(h.state().tabs[first]?.history.index).toBe(1);
  });

  it("is the history of the tab on screen, never another's: a tab switch changes what they say", () => {
    const { h, first, second } = mount();
    act(() => {
      h.store.navigate(first, cloudPage('beta'));
    });
    expect(back()).not.toHaveAttribute('aria-disabled');

    act(() => {
      h.store.activate(second);
    });
    expect(back()).toHaveAttribute('aria-disabled', 'true');

    act(() => {
      h.store.activate(first);
    });
    expect(back()).not.toHaveAttribute('aria-disabled');
  });

  it("leaves the other tab's history where it was", async () => {
    const { h, first, second, user } = mount();
    act(() => {
      h.store.navigate(first, cloudPage('beta'));
      h.store.navigate(second, cloudPage('gamma'));
      h.store.activate(first);
    });

    await user.click(back());

    expect(h.state().tabs[first]?.history.index).toBe(0);
    expect(h.state().tabs[second]?.history.index).toBe(1);
  });

  it('has no earlier or later page while no tab is on screen', () => {
    const { h, first, second } = mount();
    act(() => {
      h.store.navigate(first, cloudPage('beta'));
      h.store.close(second);
      h.store.close(first);
    });

    expect(back()).toHaveAttribute('aria-disabled', 'true');
    expect(forward()).toHaveAttribute('aria-disabled', 'true');
  });
});

/** Alpha, then beta, gamma and delta in the tab on screen: Delta shown, three pages behind it. */
function walked() {
  const world = mount();
  act(() => {
    for (const page of ['beta', 'gamma', 'delta']) {
      world.h.store.navigate(world.first, cloudPage(page));
    }
  });
  return { ...world, at: () => world.h.state().tabs[world.first]?.history.index };
}
const titles = () => screen.queryAllByRole('menuitem').map((row) => row.textContent);
/** Holds the primary button down on an arrow for `ms`. */
function hold(button: HTMLElement, ms: number) {
  fireEvent.pointerDown(button, { button: 0, clientX: 10, clientY: 10 });
  act(() => {
    vi.advanceTimersByTime(ms);
  });
}
/** Lets go over `target`: the click that follows goes to it when the press was on it too. */
function letGo(target: HTMLElement, pressed: HTMLElement) {
  fireEvent.pointerUp(target, { button: 0 });
  if (target === pressed) {
    fireEvent.click(target, { detail: 1 });
  }
}

describe('the list of an arrow', () => {
  it('opens after a hold of 400 ms with the pages before, nearest first, and the release goes nowhere', () => {
    const { at } = walked();
    vi.useFakeTimers();
    hold(back(), 399);
    expect(titles()).toEqual([]);

    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(titles()).toEqual(['Gamma', 'Beta', 'Alpha']);

    letGo(back(), back());
    expect(titles()).toHaveLength(3);
    expect(at()).toBe(3);
  });

  it('goes to the page the button is let go on, in one step', () => {
    const { at } = walked();
    vi.useFakeTimers();
    hold(back(), 400);
    letGo(screen.getByRole('menuitem', { name: 'Alpha' }), back());

    expect(at()).toBe(0);
    expect(titles()).toEqual([]);
    expect(forward()).not.toHaveAttribute('aria-disabled');
  });

  it('opens at once when the pointer is dragged down, and not when it leaves the arrow another way', () => {
    walked();
    vi.useFakeTimers();
    hold(back(), 0);
    fireEvent.pointerLeave(back());
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(titles()).toEqual([]);

    hold(back(), 0);
    fireEvent.pointerMove(back(), { clientX: 10, clientY: 22 });
    expect(titles()).toHaveLength(3);
  });

  it('opens with a right click, and lists what is ahead on Forward', async () => {
    const { h, first, user, at } = walked();
    act(() => {
      h.store.back(first);
      h.store.back(first);
    });

    await user.pointer({ keys: '[MouseRight]', target: forward() });
    expect(titles()).toEqual(['Gamma', 'Delta']);
    await user.click(screen.getByRole('menuitem', { name: 'Delta' }));
    expect(at()).toBe(3);
  });

  it('still goes one page back with a click, also after a list that was opened and left', () => {
    const { at } = walked();
    vi.useFakeTimers();
    hold(back(), 400);
    letGo(document.body, back());
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
    expect(titles()).toEqual([]);

    hold(back(), 50);
    letGo(back(), back());
    expect(at()).toBe(2);
  });

  it('lists nothing where there is nowhere to go', () => {
    mount();
    vi.useFakeTimers();
    hold(back(), 1000);

    expect(titles()).toEqual([]);
  });

  it('closes when the tab on screen changes under it', () => {
    const { h, second } = walked();
    vi.useFakeTimers();
    hold(back(), 400);
    act(() => {
      h.store.activate(second);
    });

    expect(titles()).toEqual([]);
  });
});

describe('the side buttons of a mouse', () => {
  const side = (button: number, target: Element = document.body) => {
    fireEvent.pointerDown(target, { button });
    fireEvent.mouseDown(target, { button });
    fireEvent.pointerUp(target, { button });
    fireEvent.mouseUp(target, { button });
    fireEvent(target, new MouseEvent('auxclick', { button, bubbles: true, cancelable: true }));
  };

  it('go back and forward one page for each press', () => {
    const { at } = walked();
    side(3);
    expect(at()).toBe(2);
    side(3);
    expect(at()).toBe(1);
    side(4);
    expect(at()).toBe(2);
  });

  it('are no middle press: on a tab they close nothing, and what is under them hears no click', () => {
    const { h, at } = walked();
    const heard = vi.fn();
    document.body.addEventListener('auxclick', heard);
    side(3, screen.getAllByRole('tab')[1]);
    side(4, screen.getByText('page gamma'));
    document.body.removeEventListener('auxclick', heard);

    expect(h.state().order).toHaveLength(2);
    expect(heard).not.toHaveBeenCalled();
    expect(at()).toBe(3);
  });

  it('do nothing with nowhere to go, and nothing behind a dialog or a menu', () => {
    const { h, at } = walked();
    side(4);
    expect(at()).toBe(3);

    const dialog = document.createElement('dialog');
    dialog.setAttribute('open', '');
    document.body.append(dialog);
    side(3);
    dialog.remove();
    expect(at()).toBe(3);
    expect(h.state().order).toHaveLength(2);
  });

  it('leave a page that holds an edit where it is, also while its save runs: the page before it opens beside it', () => {
    const { h, first, at } = walked();
    act(() => {
      h.store.setUnsaved(first, true);
    });
    side(3);
    expect(at()).toBe(3);
    const beside = h.active();
    expect(beside).not.toBe(first);

    // The save ends while the other tab is on screen: nothing moves.
    act(() => {
      h.store.setUnsaved(first, false);
    });
    expect(h.active()).toBe(beside);
    expect(at()).toBe(3);
  });

  it('do nothing behind an open popover', () => {
    const { at } = walked();
    const popover = document.createElement('div');
    popover.setAttribute('popover', 'manual');
    document.body.append(popover);
    side(3);
    popover.remove();

    expect(at()).toBe(3);
  });
});

describe('a swipe over the shell', () => {
  const swipe = () => {
    for (const [phase, dx] of [
      ['begin', 6],
      ['move', 200],
      ['end', 200],
    ]) {
      act(() => {
        window.dispatchEvent(
          new CustomEvent('omniview:swipe', { detail: { phase, dx, x: 0.5, y: 0.5 } }),
        );
      });
    }
  };

  it('goes back, and waits for the page that is on its way: what is on screen is not the one it would leave', () => {
    document.elementFromPoint = () => document.body;
    const { at } = walked();
    const layer = document.createElement('div');
    layer.dataset.pageLayer = 'held';
    document.body.append(layer);
    swipe();
    expect(at()).toBe(3);

    layer.remove();
    swipe();
    expect(at()).toBe(2);
  });
});

it('says that an arrow with pages has a list', () => {
  walked();

  expect(back()).toHaveAttribute('aria-haspopup', 'menu');
  expect(forward()).not.toHaveAttribute('aria-haspopup');
});
