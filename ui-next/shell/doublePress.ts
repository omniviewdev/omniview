/** Two presses are one double press for so long, in milliseconds, and so near to each other, in px. */
const TIME = 500;
const NEAR = 5;
/** What a person presses. Text and room inside one are the same thing, and a row of a table is one too. */
const CONTROL =
  'a[href], button, input, select, textarea, summary, label, tr, [tabindex], [role="button"], [role="link"], [role="tab"], [role="option"], [role="treeitem"], [role^="menuitem"]';
/** On a control that is pressed several times in one place, each time for the next of its kind, which moves there: a tab's cross. */
const REPEATS = 'data-press-repeats';

/** What opens over the rest: a control in one that the first press opened is another control, whatever its name. */
const OVER = 'dialog, [role="dialog"], [role="alertdialog"], [role="menu"], [popover]';

/** What a control is to a person: what it is called, what it is, and what it stands in. */
type Face = { readonly name: string; readonly kind: string; readonly over: Element | null };

type Press = {
  readonly at: number;
  readonly x: number;
  readonly y: number;
  /** What was pressed first, however many presses came after it. */
  readonly on: Element;
  readonly face: Face;
};

const controlOf = (target: EventTarget | null | undefined): Element | undefined =>
  target instanceof Element ? (target.closest(CONTROL) ?? target) : undefined;

const faceOf = (control: Element): Face => ({
  name: (control.getAttribute('aria-label') ?? control.textContent).trim(),
  kind: control.getAttribute('role') ?? control.localName,
  over: control.closest(OVER),
});

/** Whether a control that is another element is the one that was pressed, drawn anew: a person who presses it twice wants it twice. One that destroys is never taken for it. */
const isSame = (was: Face, now: Element): boolean => {
  const { name, kind, over } = faceOf(now);
  return (
    name !== '' &&
    name === was.name &&
    kind === was.kind &&
    over === was.over &&
    now.getAttribute('data-ov-tone') !== 'danger'
  );
};

/**
 * A name opens with one press, and many people press twice. What the first press drew, a page or a dialog, can have a control in the place that was pressed, and the second press was never meant for it: it is not heard. A press is the
 * second of a double press where it comes in the time and the place of the first, and what was pressed then is not there any more, nor drawn anew there. Everything else acts: a double press on what stays (a row, a word, a switch), a quick press beside it,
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
      !isSame(press.face, target) &&
      !(press.on.hasAttribute(REPEATS) && target.hasAttribute(REPEATS))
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
    if (event.button !== 0 || target === undefined) {
      first = undefined;
      return;
    }

    const { timeStamp: at, clientX: x, clientY: y } = event;
    isDropped =
      first !== undefined &&
      at - first.at < TIME &&
      Math.hypot(x - first.x, y - first.y) <= NEAR &&
      isReplaced(first, target);
    const { on, face } =
      isDropped && first !== undefined ? first : { on: target, face: faceOf(target) };
    first = { at, x, y, on, face };
    if (isDropped) {
      drop(event);
    }
  };

  const rest = (event: MouseEvent): void => {
    // A click that a key or a script makes has no press before it.
    if (isDropped && (event.type !== 'click' || event.detail > 0)) {
      drop(event);
    }
  };

  const REST = ['mousedown', 'pointerup', 'mouseup', 'click', 'dblclick'] as const;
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
