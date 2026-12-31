import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { guardDoublePress } from './doublePress';

const page = document.createElement('main');
let stop: () => void;
/** What is drawn in the place of the presses. */
let under: Element | null;

beforeEach(() => {
  document.body.append(page);
  document.elementFromPoint = () => under;
  stop = guardDoublePress(window);
});

afterEach(() => {
  stop();
  page.replaceChildren();
  Reflect.deleteProperty(document, 'elementFromPoint');
});

const button = (name: string, repeats?: string) => {
  const made = document.createElement('button');
  made.textContent = name;
  if (repeats !== undefined) {
    made.dataset.pressRepeats = repeats;
  }

  page.append(made);
  const heard = vi.fn();
  for (const type of ['pointerdown', 'click']) {
    made.addEventListener(type, () => {
      heard(type);
    });
  }

  return { made, heard };
};

const press = (on: Element, at: number, x = 100, to = x, button = 0): void => {
  const last = button === 0 ? 'click' : 'auxclick';
  for (const type of ['pointerdown', 'mousedown', 'pointerup', 'mouseup', last]) {
    const Kind = type.startsWith('pointer') ? PointerEvent : MouseEvent;
    const event = new Kind(type, {
      bubbles: true,
      cancelable: true,
      clientX: /up|click/.test(type) ? to : x,
      detail: 1,
    });
    Object.defineProperty(event, 'timeStamp', { value: at });
    Object.defineProperty(event, 'button', { value: button });
    on.dispatchEvent(event);
  }
};

it('does not hear the second press where the first one drew something else, nor a third, and hears a later one', () => {
  const open = button('Open');
  const gone = button('Delete');
  press(open.made, 1000);
  open.made.remove();
  under = gone.made;
  press(gone.made, 1200);
  press(gone.made, 1500);
  expect(gone.heard).not.toHaveBeenCalled();
  press(gone.made, 2100);
  expect(gone.heard.mock.calls).toEqual([['pointerdown'], ['click']]);
});

it('hears a second press on what stays, and one beside it, and what a key or a script presses', () => {
  const one = button('One');
  const two = button('Two');
  under = one.made;
  press(one.made, 1000);
  press(one.made, 1100);
  expect(one.heard).toHaveBeenCalledTimes(4);
  // The first is where it was: the pointer went over the line between the two.
  press(two.made, 1200, 103);
  expect(two.heard).toHaveBeenCalledTimes(2);
  under = one.made;
  press(one.made, 1300, 103);
  two.made.click();
  expect(two.heard).toHaveBeenCalledTimes(3);
});

it('hears each press on the crosses that follow one another into one place', () => {
  const first = button('Close one', 'tab');
  const next = button('Close two', 'tab');
  press(first.made, 1000);
  first.made.remove();
  under = next.made;
  press(next.made, 1100);
  expect(next.heard).toHaveBeenCalledTimes(2);
});

it('does not hear a second press on another one that only has the same name, or another mark', () => {
  const first = button('Next');
  const writes = button('Next');
  press(first.made, 1000);
  first.made.remove();
  under = writes.made;
  press(writes.made, 1100);
  expect(writes.heard).not.toHaveBeenCalled();

  const cross = button('Close', 'tab');
  const split = button('Split terminal', 'split');
  press(cross.made, 3000);
  under = split.made;
  press(split.made, 3100);
  expect(split.heard).not.toHaveBeenCalled();
  const again = button('Split terminal', 'split');
  press(split.made, 5000);
  under = again.made;
  press(again.made, 5100);
  expect(again.heard).toHaveBeenCalledTimes(2);
});

it('hears a press where a drag began a moment ago', () => {
  const dragged = button('Page 1');
  const now = button('Page 2');
  press(dragged.made, 1000, 100, 300);
  under = now.made;
  press(now.made, 1200);
  expect(now.heard).toHaveBeenCalledTimes(2);
});

it('guards the middle button too, which ends a session of the panel, and lets it close one tab after another', () => {
  const heard = vi.fn();
  const one = button('build');
  const next = button('server');
  next.made.addEventListener('auxclick', heard);
  press(one.made, 1000, 100, 100, 1);
  under = next.made;
  press(next.made, 1100, 100, 100, 1);
  expect(heard).not.toHaveBeenCalled();
  const page1 = button('Page 1', 'face');
  const page2 = button('Page 2', 'face');
  page2.made.addEventListener('auxclick', heard);
  press(page1.made, 3000, 100, 100, 1);
  under = page2.made;
  press(page2.made, 3100, 100, 100, 1);
  expect(heard).toHaveBeenCalledTimes(1);
  // The main button chooses: the tab that a scroll brought there was not meant.
  press(page1.made, 5000);
  press(page2.made, 5100);
  expect(page2.heard).not.toHaveBeenCalledWith('click');
});
