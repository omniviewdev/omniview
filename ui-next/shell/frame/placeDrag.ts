import { bindDrag, dropSlot } from '../stripDrag';
import type { PlaceDrop } from './types';

type Dragged = {
  drop: PlaceDrop | undefined;
  /** The folded tray that a drop would go into. */
  into: HTMLElement | undefined;
};

/** How far over and under the row the pointer still is on a tray. */
const REACH = 12;

const lightUp = (dragged: Dragged, tray: HTMLElement | undefined): void => {
  if (dragged.into !== tray) {
    dragged.into?.removeAttribute('data-drop');
    tray?.setAttribute('data-drop', '');
    dragged.into = tray;
  }
};

/**
 * Makes the places of the row draggable, into and within the trays of the person's own folders (`data-tray`: the folder's key). A folded tray takes the place at its end. Anywhere else a release leaves all as it was: the order outside the folders is no
 * one's to choose, and out of a folder a place goes by its menu.
 */
export function bindPlaceDrag(
  row: HTMLElement,
  onDrop: (place: string, to: PlaceDrop) => void,
): () => void {
  return bindDrag<Dragged>(row, {
    grab: (event) => {
      const face =
        event.target instanceof Element
          ? event.target.closest<HTMLElement>('[data-place-id]')
          : null;
      const home = row.closest<HTMLElement>('[data-shell-part="window"]');
      const id = face?.dataset.placeId;
      return face === null || id === undefined || home === null ? undefined : { id, face, home };
    },
    begin: () => ({ drop: undefined, into: undefined }),
    move: (dragged, { x, y }, { face }, { marker }) => {
      const tray = [...row.querySelectorAll<HTMLElement>('[data-tray]')].find((one) => {
        const { left, right, top, bottom } = one.getBoundingClientRect();
        return x >= left && x <= right && y >= top - REACH && y <= bottom + REACH;
      });
      const folder = tray?.dataset.tray;
      const folded = tray?.dataset.folded !== undefined;
      dragged.drop = undefined;
      marker.hidden = true;
      lightUp(dragged, folded ? tray : undefined);
      if (tray === undefined || folder === undefined) {
        return false;
      }

      if (folded) {
        dragged.drop = { folder };
        return false;
      }

      const chips = [...tray.querySelectorAll<HTMLElement>('[data-place-id]')];
      const from = chips.indexOf(face as HTMLElement);
      const slot = dropSlot(
        x,
        chips.map((chip) => chip.getBoundingClientRect()),
        from === -1 ? chips.length : from,
        0,
        getComputedStyle(row).direction === 'rtl',
      );
      if (slot.to === from) {
        return false;
      }

      const others = chips.filter((chip) => chip !== face);
      const before = others[slot.to - 1];
      dragged.drop = {
        folder,
        beside:
          before === undefined
            ? { place: others[0].dataset.placeId ?? '', side: 'before' }
            : { place: before.dataset.placeId ?? '', side: 'after' },
      };
      marker.hidden = false;
      marker.style.translate = `${String(slot.x)}px ${String(tray.getBoundingClientRect().top - 1)}px`;
      return false;
    },
    end: (dragged, { id }, at) => {
      lightUp(dragged, undefined);
      if (at !== undefined && dragged.drop !== undefined) {
        onDrop(id, dragged.drop);
      }
    },
  });
}
