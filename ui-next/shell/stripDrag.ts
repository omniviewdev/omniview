import { platformOf } from './core/chords';
import { endSlide, motionOf, placeOf, shortOf } from './frame/useSlide';
import type { DragOut, TabPlace, TabReceiver } from './core/tabs';
import styles from './stripDrag.module.css';

// The pointer's way to move a tab in a strip (ch16 S45, S56 to S59), bound by `useTablist` for every strip of the shell that can move one. A strip is a scroller whose direct children are the tabs' faces; a tab is the `role="tab"`
// element in a face, and the faces with `data-pinned` are the pinned tabs, at the start. A press on a tab that travels 6 px is a drag. In its strip the tab itself rides along under the pointer, held where it was taken, and the others slide to make
// room; it looks as it did. Out of the strip it is a picture of the same size (`data-shell-part="tabGhost"`), held at the same point, in a popover that the top layer holds over the window. A drag costs next to nothing
// (docs/ui-next/optimisations.md MNR-K3, LIB-32): the DOM keeps its order (S59) and the order is committed once, on the release, through `onMove`, the callback the keyboard asks. A pointer move writes nothing: ONE animation-frame callback
// places the tab with ONE `style.translate`, writes to another only as it gives way or comes back, and scrolls the strip while the pointer is at its edge. The window, never <html>, carries `data-tab-dragging`, and the face dragged
// `data-dragging`. What is let go slides to its place, and so it does on Escape (before anything below it), the window's blur and a cancelled pointer, which move nothing.

const THRESHOLD = 6;
// S58: the row's room under a face, how far below the row the pointer has left the strip, and how far it must come back.
const ROW = 4;
const LEAVE = 18;
const RETURN = 9;
// How near an edge of the strip the pointer scrolls it, and the most it scrolls in a frame.
const EDGE = 32;
const STEP = 20;

/** Where the drop of a tab from elsewhere lands: the place it takes and where the marker stands on the screen. */
type DropSlot = TabPlace & { readonly x: number };

/**
 * Where a drop at `pointer` lands among `faces`, left to right on the screen: the gap before the first face whose middle the pointer has not passed (S56). `from` is the index of the tab dragged, and the first `zone`
 * faces are pinned. A strip that reads right to left is read as its mirror. The marker stands 2 px out from the face before the gap (the one after it, at the start); beside the separator of the pinned tabs the gap
 * is two, one on each side of it (S23), and the side the pointer is on chooses.
 */
export function dropSlot(
  pointer: number,
  faces: ReadonlyArray<{ readonly left: number; readonly right: number }>,
  from: number,
  zone: number,
  rtl: boolean,
): DropSlot {
  const sign = rtl ? -1 : 1;
  const spans = faces.map(({ left, right }) =>
    rtl ? { start: -right, end: -left } : { start: left, end: right },
  );
  const at = sign * pointer;
  const found = spans.findIndex(({ start, end }) => (start + end) / 2 >= at);
  const gap = found < 0 ? spans.length : found;
  const before = spans[gap - 1];
  const after = spans[gap];
  const pinned =
    gap === zone && before !== undefined && after !== undefined
      ? at < (before.end + after.start) / 2
      : undefined;
  const edge =
    after !== undefined && (before === undefined || pinned === false)
      ? after.start - 2
      : (before?.end ?? 0) + 2;
  return { to: gap > from ? gap - 1 : gap, x: sign * edge, pinned };
}

/** Where something stands along its row, from the edge that the row begins at: a row that reads right to left is read as its mirror. */
export type Span = { readonly start: number; readonly end: number };

export const spanOf = (
  { left, right }: { readonly left: number; readonly right: number },
  rtl: boolean,
): Span => (rtl ? { start: -right, end: -left } : { start: left, end: right });

/**
 * The place that one of a row has while it rides at `start`: past every other whose middle its leading edge has passed, among those from `first` to `last`. The first `zone` are pinned. Beside the border of the pinned ones the same place is two, one on each
 * side of it, and the side its own middle is on chooses.
 */
export function landing(
  spans: readonly Span[],
  from: number,
  start: number,
  {
    zone = 0,
    first = 0,
    last = spans.length - 1,
  }: { zone?: number; first?: number; last?: number } = {},
): TabPlace {
  const middle = (one: Span): number => (one.start + one.end) / 2;
  const end = start + spans[from].end - spans[from].start;
  let to = from;
  while (to < last && end > middle(spans[to + 1])) {
    to += 1;
  }

  while (to <= from && to > first && start < middle(spans[to - 1])) {
    to -= 1;
  }

  const gap = to > from ? to + 1 : to;
  const beside =
    zone > 0 && zone < spans.length && (gap === zone || (to === from && from === zone - 1));
  return {
    to,
    pinned: beside ? (start + end) / 2 < (spans[zone - 1].end + spans[zone].start) / 2 : undefined,
  };
}

/** How far each of a row moves, along it, while the one at `from` is on its way to `to`: those between give it the room it leaves. */
export function yielding(spans: readonly Span[], from: number, to: number): readonly number[] {
  const beside = from + 1 < spans.length ? from : from - 1;
  const room = spans.length < 2 ? 0 : spans[beside + 1].start - spans[beside].end;
  const by = spans[from].end - spans[from].start + room;
  return spans.map((_, at) => (at > from && at <= to ? -by : at < from && at >= to ? by : 0));
}

/** How far the strip scrolls in a frame for a pointer at `x`: nothing until it is 32 px from an edge of the strip, then more and more, to 20 px at the edge and beyond it. */
function edgeSpeed(x: number, box: DOMRect): number {
  const toward = (depth: number) => Math.min(STEP, Math.ceil((depth / EDGE) * STEP));
  const start = box.left + EDGE - x;
  const end = x - (box.right - EDGE);
  return start > 0 ? -toward(start) : end > 0 ? toward(end) : 0;
}

/** What a press takes hold of: the element that is dragged, and the window that it is in. */
type Grab = { readonly id: string; readonly face: HTMLElement; readonly home: HTMLElement };

/** A pointer is down on something that can be dragged; `stop` takes off the window the listeners the press added. */
type Press = Grab & {
  readonly pointerId: number;
  readonly x0: number;
  readonly y0: number;
  readonly stop: AbortController;
  x: number;
  y: number;
};

type Point = { readonly x: number; readonly y: number };

/** The layer of a drag: one popover in the window, which the top layer holds over the window without a z-index, with the marker of the place where what comes from another row lands. */
type Stage = { readonly layer: HTMLElement; readonly marker: HTMLElement };

function stage(home: HTMLElement): Stage {
  const layer = document.createElement('div');
  const marker = document.createElement('div');
  layer.className = styles.layer;
  marker.className = styles.marker;
  marker.dataset.shellPart = 'tabMarker';
  marker.hidden = true;
  layer.dataset.shellPart = 'tabDrag';
  layer.setAttribute('popover', 'manual');
  layer.setAttribute('inert', '');
  layer.append(marker);
  home.append(layer);
  layer.showPopover?.();
  return { layer, marker };
}

/** Where a drop at `x` of a tab from another window lands among the faces of the strip, and the marker put there (`translate`, in the window's pixels). */
function slotAt(
  scroller: HTMLElement,
  box: DOMRect,
  marker: HTMLElement,
  x: number,
  rtl: boolean,
): DropSlot {
  const within = (at: number) => Math.min(Math.max(at, box.left), box.right);
  const faces = [...scroller.children];
  const slot = dropSlot(
    within(x),
    faces.map(placeOf),
    faces.length,
    faces.filter((one) => one.hasAttribute('data-pinned')).length,
    rtl,
  );
  marker.hidden = false;
  marker.style.translate = `${String(within(slot.x))}px ${String(box.top)}px`;
  return slot;
}

/** The page a tab released outside the strip goes to, outlined where it is and named, and hidden until the pointer is out of the strip (S58). */
function outline(page: HTMLElement): HTMLElement {
  const { left, top, width, height } = page.getBoundingClientRect();
  const zone = document.createElement('div');
  zone.className = styles.zone;
  zone.hidden = true;
  Object.assign(zone.style, {
    translate: `${String(left)}px ${String(top)}px`,
    inlineSize: `${String(width)}px`,
    blockSize: `${String(height)}px`,
  });
  return zone;
}

/**
 * The strip as the place a tab dragged in from another window lands (S58): given the point of this window the tab is over, it marks the gap a drop there would give it, with the marker a drag in the strip has, and says the place it takes. A point that is
 * not in the strip's row (4 px above or below the faces), or none, takes the marker away and says nothing.
 */
export function stripReceiver(scroller: HTMLElement): TabReceiver {
  let staged: Stage | undefined;
  return (at) => {
    const box = scroller.getBoundingClientRect();
    const home = scroller.closest<HTMLElement>('[data-shell-part="window"]');
    if (at === undefined || home === null || at.y < box.top - ROW || at.y > box.bottom + ROW) {
      staged?.layer.remove();
      staged = undefined;
      return undefined;
    }

    staged ??= stage(home);
    return slotAt(
      scroller,
      box,
      staged.marker,
      at.x,
      getComputedStyle(scroller).direction === 'rtl',
    );
  };
}

/** What is dragged, as it is moved: along its row as itself, or as a picture over the window. */
type Hand = Stage & {
  /** Where the pointer holds it: how far it is from its start and its top. */
  readonly grip: Point;
  /** Where it stood when it was taken, and its size. */
  readonly box: DOMRect;
  /** Puts it so far from its place in the row, in pixels to the right. */
  readonly ride: (by: number) => void;
  /** A picture of it goes with the pointer, held at the same point, and its room stays empty. */
  readonly float: (at: Point) => void;
};

/** What a drag of one kind does with the gesture of `bindDrag`. `D` is what it keeps while a drag runs. */
type DragKind<D> = {
  /** What a press takes hold of, or nothing. */
  readonly grab: (event: PointerEvent) => Grab | undefined;
  readonly begin: (grab: Grab, hand: Hand) => D;
  /** The pointer is at a point: moves what is dragged. True asks for the next frame too. */
  readonly move: (dragged: D, at: Point, grab: Grab, hand: Hand) => boolean;
  /** The one end of a drag: at the point of the release, or without one, which leaves all as it was. True: it has gone to another place, and does not come back to its own. A function is told how to show it there once it is drawn: until then its picture stays where it was let go. */
  readonly end: (
    dragged: D,
    grab: Grab,
    at: Point | undefined,
  ) => boolean | ((show: () => void) => void);
};

const shiftOf = (face: HTMLElement): number => Number.parseFloat(face.style.translate) || 0;

/** Makes the others of a row give way, or come back: writes to those alone whose place changes. */
export function giveWay(faces: readonly HTMLElement[], by: readonly number[], rtl: boolean): void {
  faces.forEach((face, at) => {
    const shift = rtl ? -by[at] : by[at];
    if (!face.hasAttribute('data-dragging') && shiftOf(face) !== shift) {
      face.setAttribute('data-yields', '');
      face.style.translate = shift === 0 ? '' : `${String(shift)}px`;
    }
  });
}

export const drawnAt = (faces: readonly HTMLElement[]): readonly number[] =>
  faces.map((face) => face.getBoundingClientRect().left);

/** Takes off a row what the drag put on it, has `commit` change its order, and lets each slide from where it was drawn (`was`) to where it stands now. */
export function settle(
  faces: readonly HTMLElement[],
  commit: () => void = () => undefined,
  was: readonly number[] = drawnAt(faces),
): void {
  for (const face of faces) {
    face.removeAttribute('data-yields');
    face.style.removeProperty('translate');
    if (face.getAttribute('style') === '') {
      face.removeAttribute('style');
    }
  }

  commit();
  faces.forEach((face, at) => {
    if (!face.isConnected || typeof face.animate !== 'function') {
      return;
    }

    // What the row itself set going for the new order starts from places that it does not know.
    for (const one of face.getAnimations()) {
      one.cancel();
    }

    const by = was[at] - face.getBoundingClientRect().left;
    const motion = motionOf(face);
    if (Math.abs(by) >= 0.5 && motion.duration > 0) {
      face.animate([{ transform: `translateX(${String(by)}px)` }, { transform: 'none' }], {
        ...motion,
        id: 'slide',
      });
    }
  });
}

/** A picture of an element, as big as it is and without the ids that are in it once. What draws it may come from what it stands in, so shells of those go around it, up to the window's own row, and take no room. */
function pictureOf(
  face: HTMLElement,
  { width, height }: DOMRect,
  home: HTMLElement,
): { readonly root: HTMLElement; readonly picture: HTMLElement } {
  const picture = face.cloneNode(true) as HTMLElement;
  picture.dataset.shellPart = 'tabGhost';
  // It floats, whatever its face stood on.
  picture.dataset.ovArea = 'floating';
  picture.querySelector('[data-slide-part="ground"]')?.remove();
  delete picture.dataset.active;
  delete picture.dataset.dragging;
  Object.assign(picture.style, {
    translate: '',
    flex: 'none',
    inlineSize: `${String(width)}px`,
    minInlineSize: '0',
    maxInlineSize: 'none',
    blockSize: `${String(height)}px`,
  });
  for (const element of [picture, ...picture.querySelectorAll('[id]')]) {
    element.removeAttribute('id');
  }

  let root = picture;
  for (
    let around = face.parentElement;
    around !== null && around !== home && !around.hasAttribute('data-shell-region');
    around = around.parentElement
  ) {
    const shell = document.createElement('div');
    shell.className = around.className;
    shell.toggleAttribute('data-joined', around.hasAttribute('data-joined'));
    shell.style.display = 'contents';
    shell.append(root);
    root = shell;
  }

  return { root, picture };
}

/** The gesture of a drag, for whatever can be dragged in `root`: a press that travels 6 px, one frame for each move, and Escape, the window's blur or a cancelled pointer to end it without a drop. Returns the way to stop. */
export function bindDrag<D>(root: HTMLElement, kind: DragKind<D>): () => void {
  type Running = { readonly hand: Hand; readonly own: D; frame: number; picture?: HTMLElement };
  let press: Press | undefined;
  let drag: Running | undefined;

  // The one place a drag ends. The frame is drawn once more where the pointer is let go, so that the drop is where what is dragged stands.
  function end(release?: PointerEvent): void {
    const pressed = press;
    const dragged = drag;
    press = undefined;
    drag = undefined;
    pressed?.stop.abort();
    if (pressed === undefined || dragged === undefined) {
      return;
    }

    if (release !== undefined) {
      pressed.x = release.clientX;
      pressed.y = release.clientY;
      cancelAnimationFrame(dragged.frame);
      draw(pressed, dragged);
    }

    cancelAnimationFrame(dragged.frame);
    const { face, home } = pressed;
    const { layer } = dragged.hand;
    home.removeAttribute('data-tab-dragging');
    const gone = kind.end(
      dragged.own,
      pressed,
      release && { x: release.clientX, y: release.clientY },
    );
    face.removeAttribute('data-dragging');
    const { picture } = dragged;
    const duration = gone !== false || picture?.isConnected !== true ? 0 : shortOf(face);
    const show = (): void => {
      layer.remove();
      face.removeAttribute('data-away');
    };
    if (typeof gone === 'function') {
      gone(show);
      return;
    }

    if (picture === undefined || duration === 0 || typeof picture.animate !== 'function') {
      show();
      return;
    }

    // Home, from where it was let go.
    const { left, top } = placeOf(face);
    picture
      .animate([{}, { translate: `${String(left)}px ${String(top)}px` }], {
        ...motionOf(face),
        fill: 'forwards',
      })
      .finished.then(show, show);
  }

  function draw(pressed: Press, dragged: Running): void {
    dragged.frame = 0;
    if (kind.move(dragged.own, pressed, pressed, dragged.hand)) {
      schedule(pressed, dragged);
    }
  }

  function schedule(pressed: Press, dragged: Running): void {
    dragged.frame = requestAnimationFrame(() => {
      draw(pressed, dragged);
    });
  }

  // The pointer has travelled far enough. Nothing is drawn otherwise than before: what is dragged is where it was, and as it was.
  function begin(pressed: Press): Running {
    const { face, home } = pressed;
    const box = face.getBoundingClientRect();
    // The row can be on its way still: this one goes with the pointer from where it is drawn, and the others go on to their places.
    endSlide(face);
    // From here on it stands in its place in the row, wherever it was held in sight.
    home.setAttribute('data-tab-dragging', '');
    const staged = stage(home);
    const hand: Hand = {
      ...staged,
      box,
      // It may have slid from under the pointer since the press.
      grip: { x: Math.min(Math.max(pressed.x0 - box.left, 0), box.width), y: pressed.y0 - box.top },
      ride: (by) => {
        dragged.picture?.setAttribute('hidden', '');
        face.removeAttribute('data-away');
        face.style.translate = `${String(by)}px`;
      },
      float: ({ x, y }) => {
        if (dragged.picture === undefined) {
          const made = pictureOf(face, box, home);
          dragged.picture = made.picture;
          staged.layer.append(made.root);
        }

        face.style.translate = '';
        face.setAttribute('data-away', '');
        dragged.picture.removeAttribute('hidden');
        dragged.picture.style.translate = `${String(x - hand.grip.x)}px ${String(y - hand.grip.y)}px`;
      },
    };
    const own = kind.begin(pressed, hand);
    const dragged: Running = { hand, own, frame: 0 };
    face.setAttribute('data-dragging', '');
    try {
      root.setPointerCapture(pressed.pointerId);
    } catch {
      // There is no such pointer to capture where the events are made up: the drag still follows the events it gets.
    }

    return dragged;
  }

  const onPointer = (event: PointerEvent): void => {
    const pressed = press;
    if (pressed?.pointerId !== event.pointerId) {
      return;
    }

    if (event.type === 'pointerup') {
      end(event);
    } else if (event.type === 'pointercancel') {
      end();
    } else {
      pressed.x = event.clientX;
      pressed.y = event.clientY;
      if (
        drag === undefined &&
        Math.hypot(pressed.x - pressed.x0, pressed.y - pressed.y0) >= THRESHOLD
      ) {
        drag = begin(pressed);
        // At once: until it is drawn in hand it would stand in its place in the row for a frame, where its slide has just ended.
        draw(pressed, drag);
      } else if (drag?.frame === 0) {
        schedule(pressed, drag);
      }
    }
  };

  const onKey = (event: KeyboardEvent): void => {
    if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      end();
    }
  };

  const onPointerDown = (event: PointerEvent): void => {
    // The primary button of a mouse or a pen. A touch scrolls, and Control with a press is a Mac's secondary button, which opens a menu.
    if (
      event.button !== 0 ||
      !event.isPrimary ||
      event.pointerType === 'touch' ||
      (event.ctrlKey && platformOf(navigator) === 'mac')
    ) {
      return;
    }

    const grab = kind.grab(event);
    if (grab === undefined) {
      return;
    }

    end();
    const stop = new AbortController();
    press = {
      ...grab,
      pointerId: event.pointerId,
      x0: event.clientX,
      y0: event.clientY,
      x: event.clientX,
      y: event.clientY,
      stop,
    };
    const { signal } = stop;
    window.addEventListener('pointermove', onPointer, { signal });
    window.addEventListener('pointerup', onPointer, { signal });
    window.addEventListener('pointercancel', onPointer, { signal });
    window.addEventListener(
      'blur',
      () => {
        end();
      },
      { signal },
    );
    window.addEventListener('keydown', onKey, { signal, capture: true });
  };

  root.addEventListener('pointerdown', onPointerDown);
  return () => {
    end();
    root.removeEventListener('pointerdown', onPointerDown);
  };
}

/** Where a tab is dragged. `away` is the way out the strip was asked for when the pointer went out of it, for as long as it is out. */
type TabDrag = {
  readonly zone: HTMLElement | undefined;
  readonly rtl: boolean;
  readonly faces: readonly HTMLElement[];
  /** Where the faces stood when the drag began, in what the strip scrolls. */
  readonly spans: readonly Span[];
  readonly from: number;
  /** The room at the two ends of what is seen of the strip, where the row draws no tab. */
  readonly room: { readonly left: number; readonly right: number };
  readonly among: { readonly zone: number; readonly first: number; readonly last: number };
  out: boolean;
  away: DragOut | undefined;
  place: TabPlace;
};

/**
 * Makes the tabs of the strip draggable, and returns the way to stop. A drop asks `onMove` for the tab, the index it takes and, beside the separator of the pinned tabs, the side it is dropped on: `onMove` draws the new order before it returns. When the pointer first goes out of the strip `onDragOut` is asked
 * for the tab's way out, which is told where the pointer is while it is out and how the drag ends there: a release (a drop), or anything else, including the pointer coming back.
 */
export function bindStripDrag(
  scroller: HTMLElement,
  onMove: (id: string, to: number, pinned?: boolean) => void,
  onDragOut?: (id: string) => DragOut | undefined,
): () => void {
  return bindDrag<TabDrag>(scroller, {
    // On a tab and not on its close control.
    grab: (event) => {
      const tab =
        event.target instanceof Element ? event.target.closest<HTMLElement>('[role="tab"]') : null;
      const id = tab?.dataset.tabId;
      const face =
        tab === null ? undefined : [...scroller.children].find((child) => child.contains(tab));
      const home = scroller.closest<HTMLElement>('[data-shell-part="window"]');
      return id === undefined || !(face instanceof HTMLElement) || home === null
        ? undefined
        : { id, face, home };
    },
    // The page is the one the tab on screen controls, where the strip can take a tab out.
    begin: ({ face }, { layer }) => {
      const page =
        onDragOut === undefined
          ? null
          : document.getElementById(
              scroller
                .querySelector('[role="tab"][aria-controls]')
                ?.getAttribute('aria-controls') ?? '',
            );
      const zone = page === null ? undefined : outline(page);
      if (zone !== undefined) {
        layer.prepend(zone);
      }

      const { direction, paddingLeft, paddingRight } = getComputedStyle(scroller);
      const rtl = direction === 'rtl';
      const faces = [...scroller.children].filter((one) => one instanceof HTMLElement);
      const { scrollLeft } = scroller;
      const spans = faces.map((one) => {
        const { left, right } = placeOf(one);
        return spanOf({ left: left + scrollLeft, right: right + scrollLeft }, rtl);
      });
      const from = faces.indexOf(face);
      // A tab that stands in a group stays in it.
      const { group } = face.dataset;
      const same = faces.flatMap((one, at) => (one.dataset.group === group ? [at] : []));
      return {
        zone,
        rtl,
        faces,
        spans,
        from,
        room: {
          left: Number.parseFloat(paddingLeft) || 0,
          right: Number.parseFloat(paddingRight) || 0,
        },
        among: {
          zone: faces.filter((one) => one.hasAttribute('data-pinned')).length,
          first: group === undefined ? 0 : (same[0] ?? from),
          last: group === undefined ? faces.length - 1 : (same.at(-1) ?? from),
        },
        out: false,
        away: undefined,
        place: { to: from, pinned: undefined },
      };
    },
    move: (dragged, at, { id }, hand) => {
      const { x, y } = at;
      const { faces, spans, from, among, room, rtl } = dragged;
      const box = scroller.getBoundingClientRect();
      const below = y - (box.bottom + ROW);
      const wasOut = dragged.out;
      dragged.out =
        x < 0 ||
        y < 0 ||
        x > window.innerWidth ||
        y > window.innerHeight ||
        (wasOut ? below >= RETURN : below > LEAVE);
      if (dragged.out) {
        if (!wasOut) {
          dragged.away = onDragOut?.(id);
          dragged.zone?.toggleAttribute('hidden', dragged.away === undefined);
          giveWay(faces, yielding(spans, from, from), rtl);
        }

        hand.float(at);
        dragged.away?.move(x, y);
        return false;
      }

      if (wasOut) {
        dragged.zone?.setAttribute('hidden', '');
        dragged.away?.cancel();
        dragged.away = undefined;
      }

      // The strip scrolls before the tab is placed, so that it stays under the pointer; it goes on in the next frame for as long as it moves.
      const was = scroller.scrollLeft;
      const push = edgeSpeed(x, box);
      if (push !== 0) {
        scroller.scrollLeft += push;
      }

      // From the first place that it can take to the last, and never out of what is seen of the strip.
      const { scrollLeft } = scroller;
      const width = hand.box.width;
      const ends = [spans[among.first], spans[among.last]].map((span) =>
        rtl
          ? { left: -span.end - scrollLeft, right: -span.start - scrollLeft }
          : { left: span.start - scrollLeft, right: span.end - scrollLeft },
      );
      // And where it was drawn when it was taken: the row can have been on its way.
      const { left: taken } = hand.box;
      const least = Math.min(
        taken,
        Math.max(box.left + room.left, Math.min(ends[0].left, ends[1].left)),
      );
      const most = Math.max(
        taken,
        Math.min(box.right - room.right, Math.max(ends[0].right, ends[1].right)) - width,
      );
      const left = Math.max(least, Math.min(most, x - hand.grip.x));
      const { start: at0, end: at1 } = spans[from];
      hand.ride(left + scrollLeft - (rtl ? -at1 : at0));
      const { start } = spanOf({ left: left + scrollLeft, right: left + scrollLeft + width }, rtl);
      dragged.place = landing(spans, from, start, among);
      giveWay(faces, yielding(spans, from, dragged.place.to), rtl);
      return scrollLeft !== was;
    },
    end: ({ faces, from, among, out, away, place }, { id }, at) => {
      const moved =
        place.to !== from || (place.pinned !== undefined && place.pinned !== from < among.zone);
      settle(faces, () => {
        if (at !== undefined && !out && moved) {
          onMove(id, place.to, place.pinned);
        }
      });
      if (!out || at === undefined) {
        away?.cancel();
        return false;
      }

      away?.drop(at.x, at.y);
      return away !== undefined;
    },
  });
}
