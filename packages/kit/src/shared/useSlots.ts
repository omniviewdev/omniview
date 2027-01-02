import { useState, type MouseEvent, type PointerEvent } from 'react';
import { clearSlot, refreshSlot, showSlot, slotAt, type SlotText } from './slotTip';
import styles from './slotTip.module.css';

/**
 * A strip of slots: the tip of the slot under the pointer, and with `select` a click and the keys that take a slot. It is then a slider: the
 * arrows, Home and End move the place (the newest at first), Enter or Space takes it, and an arrow at an end is left to the table.
 */
export function useSlots(
  name: string,
  slots: number,
  pitch: number | undefined,
  text: SlotText,
  select: ((slot: number) => void) | undefined,
) {
  const [place, setPlace] = useState<number>();
  const at = Math.min(slots - 1, place ?? slots - 1);
  const hit = styles.hit ?? '';
  // Made again by every render, so that it runs after each: a tip that is shown is brought up to date.
  const taking = select === undefined || slots === 0 ? undefined : select;
  // The place the keys hold, on the strip itself: it is newer than the last render.
  const held = (host: HTMLElement) =>
    Math.min(slots - 1, Number(host.getAttribute('aria-valuenow')));
  const ref = (host: HTMLSpanElement | null) => {
    if (host === null) {
      return undefined;
    }

    refreshSlot(host, slots, text, pitch, hit);
    if (taking === undefined) {
      return undefined;
    }

    // A listener of the element itself: the table's own, on the region, must not see a key that moved the place.
    const onKey = (event: KeyboardEvent) => {
      const current = held(host);
      const next = { ArrowLeft: current - 1, ArrowRight: current + 1, Home: 0, End: slots - 1 }[
        event.key
      ];
      if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) {
        return;
      }

      if (event.key === 'Enter' || event.key === ' ') {
        taking(current);
      } else if (next === undefined || next === current || next < 0 || next >= slots) {
        return;
      } else {
        // The next key reads this before React has rendered.
        host.setAttribute('aria-valuenow', String(next));
        setPlace(next);
        showSlot(host, next, slots, text, pitch, hit);
      }

      event.preventDefault();
      event.stopPropagation();
    };

    // While the strip has the focus, its place is shown with its words.
    const onFocus = () => {
      showSlot(host, held(host), slots, text, pitch, hit);
    };

    const onBlur = () => {
      clearSlot(host);
    };

    host.addEventListener('keydown', onKey);
    host.addEventListener('focus', onFocus);
    host.addEventListener('blur', onBlur);
    return () => {
      host.removeEventListener('keydown', onKey);
      host.removeEventListener('focus', onFocus);
      host.removeEventListener('blur', onBlur);
    };
  };

  const common = {
    ref,
    'aria-label': name,
    onPointerMove: (event: PointerEvent<HTMLSpanElement>) => {
      const host = event.currentTarget;
      showSlot(host, slotAt(host, event.clientX, slots, pitch), slots, text, pitch, hit);
    },
    onPointerLeave: (event: PointerEvent<HTMLSpanElement>) => {
      const host = event.currentTarget;
      if (taking !== undefined && host.ownerDocument.activeElement === host) {
        showSlot(host, held(host), slots, text, pitch, hit);
      } else {
        clearSlot(host);
      }
    },
  };
  return taking === undefined
    ? {
        ...common,
        role: 'img',
        tabIndex: undefined,
        'aria-valuemin': undefined,
        'aria-valuemax': undefined,
        'aria-valuenow': undefined,
        'aria-valuetext': undefined,
        onClick: undefined,
      }
    : {
        ...common,
        role: 'slider',
        tabIndex: 0,
        'aria-valuemin': 0,
        'aria-valuemax': Math.max(0, slots - 1),
        'aria-valuenow': Math.max(0, at),
        'aria-valuetext': text(at) ?? 'Nothing',
        onClick: (event: MouseEvent<HTMLSpanElement>) => {
          const slot = slotAt(event.currentTarget, event.clientX, slots, pitch);
          if (slot >= 0 && slot < slots) {
            // Not also the row's click.
            event.preventDefault();
            taking(slot);
          }
        },
      };
}
