// The tip of one slot of a strip drawn as a few paths. No slot is an element: the strip holds at most two invisible ones, made on the first
// pointer move, and puts the one that is free under the pointer. A new element under the pointer is a new trigger for the tooltip host; a
// changed one would only close its tip. Attributes only after the first move, and no React state: a pointer moving over a table of strips
// commits nothing.

/** Says what a slot holds; `undefined` is a slot with nothing to say. */
export type SlotText = (slot: number) => string | undefined;

const shownOf = (host: HTMLElement) =>
  host.querySelector<HTMLElement>(':scope > [data-ov-slot]:not([hidden])');

/** Puts the tip of `slot`, of `slots` across the strip, on the strip. The pitch is in px, or the strip's width shared by the slots. */
export function showSlot(
  host: HTMLElement,
  slot: number,
  slots: number,
  text: SlotText,
  pitch: number | undefined,
  className: string,
): void {
  const said = slot >= 0 && slot < slots ? text(slot) : undefined;
  const current = shownOf(host);
  if (
    current?.getAttribute('data-ov-slot') === String(slot) &&
    current.getAttribute('data-ov-tip') === said
  ) {
    return;
  }

  if (current !== null) {
    current.hidden = true;
  }

  if (said === undefined) {
    return;
  }

  let next = [...host.querySelectorAll<HTMLElement>(':scope > [data-ov-slot]')].find(
    (element) => element !== current,
  );
  if (next === undefined) {
    next = host.ownerDocument.createElement('span');
    next.className = className;
    host.append(next);
  }

  const wide = pitch ?? host.getBoundingClientRect().width / slots;
  // The words of the keys' place grow toward the middle of the strip.
  next.toggleAttribute('data-ov-end', slot >= slots / 2);
  next.setAttribute('data-ov-slot', String(slot));
  next.setAttribute('data-ov-tip', said);
  next.style.left = `${String(slot * wide)}px`;
  next.style.width = `${String(wide)}px`;
  next.hidden = false;
}

/** The slot under `clientX`. */
export function slotAt(
  host: HTMLElement,
  clientX: number,
  slots: number,
  pitch: number | undefined,
): number {
  const box = host.getBoundingClientRect();
  return Math.floor((clientX - box.left) / (pitch ?? box.width / slots));
}

/** After a render: the tip that is shown says what its slot holds now. */
export function refreshSlot(
  host: HTMLElement,
  slots: number,
  text: SlotText,
  pitch: number | undefined,
  className: string,
): void {
  const current = shownOf(host);
  if (current !== null) {
    showSlot(host, Number(current.getAttribute('data-ov-slot')), slots, text, pitch, className);
  }
}

/** No slot is under the pointer. */
export function clearSlot(host: HTMLElement): void {
  const current = shownOf(host);
  if (current !== null) {
    current.hidden = true;
  }
}
