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

const button = (name: string, repeats = false) => {
  const made = document.createElement('button');
  made.textContent = name;
  made.toggleAttribute('data-press-repeats', repeats);
  page.append(made);
  const heard = vi.fn();
  for (const type of ['pointerdown', 'click']) {
    made.addEventListener(type, () => {
      heard(type);
    });
  }

  return { made, heard };
};

const press = (on: Element, at: number, x = 100): void => {
  for (const type of ['pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click']) {
    const Kind = type.startsWith('pointer') ? PointerEvent : MouseEvent;
    const event = new Kind(type, { bubbles: true, cancelable: true, clientX: x, detail: 1 });
    Object.defineProperty(event, 'timeStamp', { value: at });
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
  const first = button('Close one', true);
  const next = button('Close two', true);
  press(first.made, 1000);
  first.made.remove();
  under = next.made;
  press(next.made, 1100);
  expect(next.heard).toHaveBeenCalledTimes(2);
});

it('hears each press on a control that is drawn anew in its place: the same one, with the same name', () => {
  const first = button('Split terminal');
  const next = button('Split terminal');
  press(first.made, 1000);
  under = next.made;
  press(next.made, 1100);
  expect(next.heard).toHaveBeenCalledTimes(2);
});

it('does not hear it on one of the same name that the first press opened over it, or that destroys', () => {
  const first = button('Delete');
  const asked = button('Delete');
  const dialog = document.createElement('dialog');
  dialog.append(asked.made);
  page.append(dialog);
  press(first.made, 1000);
  under = asked.made;
  press(asked.made, 1100);
  expect(asked.heard).not.toHaveBeenCalled();

  const armed = button('Remove');
  const sure = button('Remove');
  sure.made.dataset.ovTone = 'danger';
  press(armed.made, 3000);
  under = sure.made;
  press(sure.made, 3100);
  expect(sure.heard).not.toHaveBeenCalled();
});
