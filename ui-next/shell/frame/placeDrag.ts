import {
  bindDrag,
  drawnAt,
  dropSlot,
  giveWay,
  landing,
  settle,
  spanOf,
  yielding,
  type Span,
} from '../stripDrag';
import { placeOf } from './useSlide';
import type { PlaceDrop } from './types';

/** A tray in which the place that is dragged can stand elsewhere: its chips, and where they stood when the drag began. */
type Row = {
  readonly tray: HTMLElement;
  readonly chips: readonly HTMLElement[];
  readonly spans: readonly Span[];
  readonly from: number;
};

type Dragged = {
  readonly own: Row | undefined;
  readonly rtl: boolean;
  drop: PlaceDrop | undefined;
  /** The place it has in its own tray, while it rides there. */
  to: number | undefined;
  /** The folded tray that a drop would go into. */
  into: HTMLElement | undefined;
};

/** How far over and under the row the pointer still is on a tray. */
const REACH = 12;
/** How long the chips stand where they were let go while the folder takes the change. */
const PATIENCE_MS = 1000;

const lightUp = (dragged: Dragged, tray: HTMLElement | undefined): void => {
  if (dragged.into !== tray) {
    dragged.into?.removeAttribute('data-drop');
    tray?.setAttribute('data-drop', '');
    dragged.into = tray;
  }
};

const chipsOf = (tray: HTMLElement): HTMLElement[] => [
  ...tray.querySelectorAll<HTMLElement>('[data-place-id]'),
];

/** What a drop at `to` says: beside which of the others the place stands. */
function besideOf(others: readonly HTMLElement[], to: number): PlaceDrop['beside'] {
  const before = others[to - 1];
  return before === undefined
    ? { place: others[0]?.dataset.placeId ?? '', side: 'before' }
    : { place: before.dataset.placeId ?? '', side: 'after' };
}

/** Once the row is drawn in its new order, or it is clear that it will not be. */
function whenDrawn(row: HTMLElement, then: () => void): void {
  const done = (): void => {
    observer.disconnect();
    clearTimeout(late);
    then();
  };
  const observer = new MutationObserver(done);
  const late = setTimeout(done, PATIENCE_MS);
  observer.observe(row, { childList: true, subtree: true });
}

/**
 * Makes the places of the row draggable, into and within the trays of the person's own folders (`data-tray`: the folder's key). In its own tray a place rides along the others, which make room; from there on it is a picture that goes with the pointer, and a line
 * says where in another folder it would stand. A folded tray takes it at its end. Anywhere else a release leaves all as it was: the order outside the folders is no one's to choose, and out of a folder a place goes by its menu.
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
    begin: ({ face }) => {
      const rtl = getComputedStyle(row).direction === 'rtl';
      const tray = face.closest<HTMLElement>('[data-tray]');
      const chips = tray === null ? [] : chipsOf(tray);
      return {
        rtl,
        own:
          tray === null
            ? undefined
            : {
                tray,
                chips,
                spans: chips.map((chip) => spanOf(placeOf(chip), rtl)),
                from: chips.indexOf(face),
              },
        drop: undefined,
        to: undefined,
        into: undefined,
      };
    },
    move: (dragged, at, { face }, hand) => {
      const { x, y } = at;
      const { own, rtl } = dragged;
      const { marker } = hand;
      const tray = [...row.querySelectorAll<HTMLElement>('[data-tray]')].find((one) => {
        const { left, right, top, bottom } = one.getBoundingClientRect();
        return x >= left && x <= right && y >= top - REACH && y <= bottom + REACH;
      });
      const folder = tray?.dataset.tray;
      const folded = tray?.dataset.folded !== undefined;
      dragged.drop = undefined;
      dragged.to = undefined;
      marker.hidden = true;
      lightUp(dragged, folded ? tray : undefined);
      if (own !== undefined && tray === own.tray && folder !== undefined) {
        const { chips, spans, from } = own;
        const width = hand.box.width;
        const edges = spans.map((span) => (rtl ? -span.end : span.start));
        const ends = spans.map((span) => (rtl ? -span.start : span.end));
        // Its folder's places, and where it was drawn when it was taken: the folder can have been on its way.
        const { left: taken } = hand.box;
        const left = Math.max(
          Math.min(...edges, taken),
          Math.min(Math.max(Math.max(...ends) - width, taken), x - hand.grip.x),
        );
        hand.ride(left - edges[from]);
        const { to } = landing(spans, from, spanOf({ left, right: left + width }, rtl).start);
        giveWay(chips, yielding(spans, from, to), rtl);
        dragged.to = to;
        if (to !== from) {
          dragged.drop = {
            folder,
            beside: besideOf(
              chips.filter((chip) => chip !== face),
              to,
            ),
          };
        }

        return false;
      }

      if (own !== undefined) {
        giveWay(own.chips, yielding(own.spans, own.from, own.from), rtl);
      }

      hand.float(at);
      if (tray === undefined || folder === undefined) {
        return false;
      }

      if (folded) {
        dragged.drop = { folder };
        return false;
      }

      const chips = chipsOf(tray);
      const slot = dropSlot(x, chips.map(placeOf), chips.length, 0, rtl);
      dragged.drop = { folder, beside: besideOf(chips, slot.to) };
      marker.hidden = false;
      marker.style.translate = `${String(slot.x)}px ${String(tray.getBoundingClientRect().top - 1)}px`;
      return false;
    },
    end: ({ own, drop, to, into }, { id }, at) => {
      into?.removeAttribute('data-drop');
      if (at === undefined || drop === undefined) {
        settle(own?.chips ?? []);
        return false;
      }

      // The folder takes the change in its own time: until then all stands as it was let go.
      const was = drawnAt(own?.chips ?? []);
      return (show) => {
        whenDrawn(row, () => {
          show();
          settle(own?.chips ?? [], undefined, to === undefined ? undefined : was);
        });
        onDrop(id, drop);
      };
    },
  });
}
