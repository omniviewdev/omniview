/** Two presses are one double press for so long, in milliseconds, and so near to each other, in px. */
const TIME = 500;
const NEAR = 5;
/** What a person presses. Text and room inside one are the same thing, and a row of a table is one too. */
const CONTROL =
  'a[href], button, input, select, textarea, summary, label, tr, [tabindex], [role="button"], [role="link"], [role="tab"], [role="option"], [role="treeitem"], [role^="menuitem"]';
const REPEATS = 'data-press-repeats';
/**
 * What is pressed several times in one place although it is another element each time, and what is said on it. Only the author of a control knows this: two that have the same name can do another thing (a Next, and a Next that writes), so no other
 * is ever taken for the one before. What stays the same element (`+`, Back, a stepper, the next match) needs no mark.
 *
 * - `tab`: the cross of a tab, and of the next, which moves there. A tab comes back (Reopen). The cross of a session of the panel has no mark, nor has any other control that ends something: what runs in the neighbour would not come back.
 * - `face`: a tab itself, for the middle button alone, which closes it: the main button chooses, and the tab that came there was not meant.
 * - `split`: Split terminal, of the pane that the first press made.
 */
export const pressRepeats = (as: 'tab' | 'face' | 'split'): { readonly [REPEATS]: string } => ({
  [REPEATS]: as,
});

type Press = {
  readonly at: number;
  /** The main button, or the middle one, which closes. */
  readonly button: number;
  readonly x: number;
  readonly y: number;
  /** What was pressed first, however many presses came after it. */
  readonly on: Element;
};

const controlOf = (target: EventTarget | null | undefined): Element | undefined =>
  target instanceof Element ? (target.closest(CONTROL) ?? target) : undefined;

/**
 * A name opens with one press, and many people press twice. What the first press drew, a page or a dialog, can have a control in the place that was pressed, and the second press was never meant for it: it is not heard. A press is the
 * second of a double press where it comes in the time and the place of the first, and what was pressed then is not there any more. Everything else acts: a double press on what stays (a row, a word, a switch), a quick press beside it,
 * and every key. Returns the way to stop.
 */
export function guardDoublePress(win: Window): () => void {
  const doc = win.document;
  let first: Press | undefined;
  let isDropped = false;
  /** Whether something else stands now in the place of the press before. */
  const isReplaced = (press: Press, target: Element): boolean => {
    const now = controlOf(doc.elementFromPoint?.(press.x, press.y));
    return (
      now !== undefined &&
      now !== press.on &&
      !(
        press.on.hasAttribute(REPEATS) &&
        (press.button === 1 || press.on.getAttribute(REPEATS) !== 'face') &&
        press.on.getAttribute(REPEATS) === target.getAttribute(REPEATS)
      )
    );
  };

  const drop = (event: Event): void => {
    event.stopImmediatePropagation();
    // The press of a mouse moves the focus and selects, and its click follows a link. (A pointer event has nothing of its own to prevent.)
    if (event.type !== 'pointerdown' && event.type !== 'pointerup') {
      event.preventDefault();
    }
  };

  const down = (event: PointerEvent): void => {
    const target = controlOf(event.target);
    isDropped = false;
    const { button } = event;
    if (button > 1 || target === undefined) {
      first = undefined;
      return;
    }

    const { timeStamp: at, clientX: x, clientY: y } = event;
    isDropped =
      first?.button === button &&
      at - first.at < TIME &&
      Math.hypot(x - first.x, y - first.y) <= NEAR &&
      isReplaced(first, target);
    first = { at, x, y, button, on: isDropped && first !== undefined ? first.on : target };
    if (isDropped) {
      drop(event);
    }
  };

  const rest = (event: MouseEvent): void => {
    // One that went somewhere was a drag and no first press: the next one is its own, where it began too.
    if (
      event.type === 'pointerup' &&
      first !== undefined &&
      Math.hypot(event.clientX - first.x, event.clientY - first.y) > NEAR
    ) {
      first = undefined;
    }

    // A click that a key or a script makes has no press before it.
    if (isDropped && (event.type !== 'click' || event.detail > 0)) {
      drop(event);
    }
  };

  const REST = ['mousedown', 'pointerup', 'mouseup', 'click', 'auxclick', 'dblclick'] as const;
  win.addEventListener('pointerdown', down, true);
  for (const type of REST) {
    win.addEventListener(type, rest, true);
  }

  return () => {
    win.removeEventListener('pointerdown', down, true);
    for (const type of REST) {
      win.removeEventListener(type, rest, true);
    }
  };
}
