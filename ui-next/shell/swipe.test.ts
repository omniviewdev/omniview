import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { attachSwipe, SWIPE_DISTANCE, SWIPE_EVENT, type SwipeDirection } from './swipe';

// The page's half of the two-finger swipe: the app's window says what the fingers do (`backend/window/swipe_darwin.m`), as it does here. jsdom lays nothing out, so the element under the pointer and the widths are given.

let under: Element;
let stop: () => void;
const can = vi.fn((_direction: SwipeDirection) => true);
const go = vi.fn();
const show = vi.fn();
let place = {};

const say = (phase: string, dx = 0) => {
  window.dispatchEvent(new CustomEvent(SWIPE_EVENT, { detail: { phase, x: 0.5, y: 0.5, dx } }));
};
/** Fingers that go `dx` pixels and leave the trackpad. */
const swipe = (dx: number) => {
  say('begin', Math.sign(dx) * 6);
  say('move', dx / 2);
  say('move', dx);
  say('end', dx);
};
const FAR = SWIPE_DISTANCE + 10;

/** An element that holds 900 px in 300, scrolled to `at`. */
function sideways(at: number, direction: 'ltr' | 'rtl' = 'ltr'): HTMLElement {
  const box = document.createElement('div');
  box.style.overflowX = 'auto';
  box.style.direction = direction;
  Object.defineProperties(box, { scrollWidth: { value: 900 }, clientWidth: { value: 300 } });
  box.scrollLeft = at;
  const cell = document.createElement('span');
  box.append(cell);
  document.body.append(box);
  under = cell;
  return box;
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['performance'] });
  vi.advanceTimersByTime(1000);
  place = {};
  under = document.body;
  document.elementFromPoint = () => under;
  stop = attachSwipe(window, { place: () => place, can, go, show });
});

afterEach(() => {
  stop();
  document.body.replaceChildren();
  vi.useRealTimers();
  vi.clearAllMocks();
  can.mockReturnValue(true);
});

describe('a swipe of two fingers', () => {
  it('goes back once when they went right, and forward once when they went left', () => {
    swipe(FAR);
    expect(go.mock.calls).toEqual([['back']]);

    swipe(-FAR);
    expect(go.mock.calls).toEqual([['back'], ['forward']]);
  });

  it('draws the arrow as far as the fingers are, and takes it away at the end', () => {
    say('begin', 6);
    say('move', SWIPE_DISTANCE / 2);
    expect(show).toHaveBeenLastCalledWith({ direction: 'back', progress: 0.5 });
    say('move', FAR);
    expect(show).toHaveBeenLastCalledWith({ direction: 'back', progress: 1 });
    say('end', FAR);
    expect(show).toHaveBeenLastCalledWith(undefined);
  });

  it('goes nowhere when they let go early, came back, or the system took the gesture', () => {
    swipe(SWIPE_DISTANCE - 1);
    say('begin', 6);
    say('move', FAR);
    say('move', 10);
    say('end', 10);
    say('begin', 6);
    say('move', FAR);
    say('cancel', FAR);

    expect(go).not.toHaveBeenCalled();
    expect(show).toHaveBeenLastCalledWith(undefined);
  });

  it('does nothing and draws nothing with nowhere to go', () => {
    can.mockReturnValue(false);
    swipe(FAR);

    expect(go).not.toHaveBeenCalled();
    expect(show).not.toHaveBeenCalled();
  });

  it('goes nowhere when the tab on screen moved, or another took its place, meanwhile', () => {
    say('begin', 6);
    say('move', FAR);
    place = {};
    say('end', FAR);

    expect(go).not.toHaveBeenCalled();
  });

  it('ignores what comes with no beginning: the momentum of a gesture that is over', () => {
    say('move', FAR);
    say('end', FAR);

    expect(go).not.toHaveBeenCalled();
  });
});

describe('over a table that can scroll sideways', () => {
  it.each([
    [300, FAR],
    [300, -FAR],
    [0, -FAR],
    [600, FAR],
  ])('is a scroll while it can go that way (at %i, fingers %i)', (at, dx) => {
    sideways(at);
    swipe(dx);

    expect(go).not.toHaveBeenCalled();
    expect(show).not.toHaveBeenCalled();
  });

  it('stays a scroll when the table reaches its end in the same gesture, and is a swipe in the next', () => {
    const table = sideways(20);
    say('begin', 6);
    table.scrollLeft = 0;
    table.dispatchEvent(new Event('scroll'));
    say('move', FAR);
    say('end', FAR);
    expect(go).not.toHaveBeenCalled();

    vi.advanceTimersByTime(1000);
    swipe(FAR);
    expect(go.mock.calls).toEqual([['back']]);
  });

  it('is a scroll when the table reached its end before the window heard of the gesture', () => {
    const table = sideways(4);
    table.scrollLeft = 0.5;
    table.dispatchEvent(new Event('scroll'));
    swipe(FAR);

    expect(go).not.toHaveBeenCalled();
  });

  it('is a swipe at the end of the table, away from what it holds', () => {
    sideways(0);
    swipe(FAR);
    sideways(600);
    swipe(-FAR);

    expect(go.mock.calls).toEqual([['back'], ['forward']]);
  });

  it('knows a table that runs right to left, which counts from the other end', () => {
    sideways(0, 'rtl');
    swipe(FAR);
    expect(go).not.toHaveBeenCalled();
    swipe(-FAR);
    expect(go.mock.calls).toEqual([['forward']]);
  });

  it('is not stopped by content that is cut and cannot scroll', () => {
    sideways(300).style.overflowX = 'hidden';
    swipe(FAR);

    expect(go).toHaveBeenCalledOnce();
  });

  it('is stopped by a part that moves its own content with the wheel', () => {
    under = document.body.appendChild(document.createElement('div'));
    under.addEventListener(
      'wheel',
      (event) => {
        event.preventDefault();
      },
      { once: true },
    );
    say('begin', 6);
    under.dispatchEvent(new WheelEvent('wheel', { deltaX: -30, cancelable: true, bubbles: true }));
    say('move', FAR);
    say('end', FAR);

    expect(go).not.toHaveBeenCalled();
  });
});

describe('behind something that is open', () => {
  it.each([
    '<div popover="manual" role="dialog"><input value="typed"></div>',
    '<div popover="manual"><ul role="listbox"></ul></div>',
    '<div popover="auto"></div>',
  ])('does nothing over a page with an open popover: %s', (html) => {
    document.body.innerHTML = html;
    swipe(FAR);

    expect(go).not.toHaveBeenCalled();
  });

  it.each([
    '<div popover="manual" role="tooltip"></div>',
    '<div popover="manual" role="dialog" data-ov-part="hover-card"></div>',
  ])('goes on under what only the pointer opened: %s', (html) => {
    document.body.innerHTML = html;
    swipe(FAR);

    expect(go).toHaveBeenCalledOnce();
  });

  it.each(['<dialog open></dialog>', '<div aria-modal="true"></div>', '<div role="menu"></div>'])(
    'does nothing: %s',
    (html) => {
      document.body.innerHTML = html;
      swipe(FAR);

      expect(go).not.toHaveBeenCalled();
    },
  );

  it('does nothing when it opened during the gesture', () => {
    say('begin', 6);
    say('move', FAR);
    document.body.innerHTML = '<dialog open></dialog>';
    say('end', FAR);

    expect(go).not.toHaveBeenCalled();
  });

  it('goes on over a page whose dialog is in a tab that is not on screen', () => {
    document.body.innerHTML = '<div hidden><div aria-modal="true"></div></div>';
    swipe(FAR);

    expect(go).toHaveBeenCalledOnce();
  });
});

describe('while a button of the mouse is down', () => {
  const pointer = (type: string, buttons: number) => {
    window.dispatchEvent(new MouseEvent(type, { buttons }));
  };

  it('does nothing: something is dragged', () => {
    pointer('pointerdown', 1);
    swipe(FAR);
    say('begin', 6);
    pointer('pointerup', 0);
    say('move', FAR);
    say('end', FAR);
    expect(go).not.toHaveBeenCalled();

    swipe(FAR);
    expect(go).toHaveBeenCalledOnce();
  });

  it('ends when one goes down in the middle', () => {
    say('begin', 6);
    pointer('pointerdown', 1);
    say('move', FAR);
    pointer('pointerup', 0);
    say('end', FAR);

    expect(go).not.toHaveBeenCalled();
  });

  it('is not held by a button that was let go outside the window', () => {
    pointer('pointerdown', 1);
    pointer('pointermove', 0);
    swipe(FAR);

    expect(go).toHaveBeenCalledOnce();
  });
});

it('hears nothing once it is let go of', () => {
  stop();
  swipe(FAR);

  expect(go).not.toHaveBeenCalled();
});
