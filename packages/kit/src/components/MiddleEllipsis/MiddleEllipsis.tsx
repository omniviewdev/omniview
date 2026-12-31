import { use, useEffect, useLayoutEffect, useRef } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import styles from './MiddleEllipsis.module.css';
import { NameStem, StemDecisions } from './stemCuts';

/** A name of this many characters or more is drawn in two halves; a shorter one is cut at its end, if at all (the mock's rule), unless its caller asks for an end that stays. */
const SPLIT_FROM = 13;
const MIN_TAIL = 6;
const MAX_TAIL = 12;
/** What stays whole of a path, at most: its last segments from a slash (the last segment alone when it is longer than this). */
const MAX_PATH_TAIL = 24;

/**
 * How many characters of a path stay whole: its last segment, and the one before it while the two together are not longer than `MAX_PATH_TAIL`, from the slash that opens each. Undefined when the path has no slash to cut at. The
 * trailing slash of a directory is not a boundary.
 */
function pathTail(characters: readonly string[]): number | undefined {
  let keep: number | undefined;
  for (let index = characters.length - (characters.at(-1) === '/' ? 2 : 1); index > 0; index -= 1) {
    if (characters[index] !== '/') {
      continue;
    }

    const length = characters.length - index;
    if (keep !== undefined && length > MAX_PATH_TAIL) {
      break;
    }

    keep = length;
  }

  return keep;
}

/** The longest end that is kept to begin it at a word: a longer one is cut in turn in a narrow cell, with nothing to show that it is. */
const MAX_WORD_TAIL = 16;

/**
 * Of a sentence (what has a space, which a name has not) the kept end begins at a word, so that a number or a word is not cut through ("403 Forbidden", not "03 Forbidden"): from the last space before the cut, while what stays is
 * not longer than `MAX_WORD_TAIL`; where the word the cut falls in is longer, from the next word. Undefined when neither leaves a fitting end.
 */
function wordTail(characters: readonly string[], wanted: number): number | undefined {
  const cut = characters.length - wanted;
  const before = characters.lastIndexOf(' ', cut - 1);
  if (before >= 0 && characters.length - before - 1 <= MAX_WORD_TAIL) {
    return characters.length - before - 1;
  }

  const after = characters.indexOf(' ', cut);
  const kept = characters.length - after - 1;
  return after >= 0 && kept >= MIN_TAIL ? kept : undefined;
}

/** On the root of a name in two halves while it is cut: the halves are drawn, and the name lies over them for a selection to take whole. */
const CUT = 'data-ov-cut';

// One observer while there is a name to measure, and none when the last is gone.
let watcher: ResizeObserver | undefined;
// How many names ask for each observed element: a name's own box, and for a stem its group and its column's head.
const observed = new Map<Element, number>();

/** Observes `element` until the answer is called. */
function observe(element: Element): () => void {
  watcher ??= new ResizeObserver(measure);
  const asked = observed.get(element) ?? 0;
  observed.set(element, asked + 1);
  if (asked === 0) {
    watcher.observe(element);
  }

  return () => {
    const left = (observed.get(element) ?? 1) - 1;
    if (left > 0) {
      observed.set(element, left);
      return;
    }

    observed.delete(element);
    watcher?.unobserve(element);
    if (observed.size === 0) {
      watcher?.disconnect();
      watcher = undefined;
    }
  };
}

/** What a stem's room hangs on beside the name: its table or timeline, and in a table the head of its column, which alone says when a column is resized. */
function roomsOf(name: Element): readonly Element[] {
  const group = name.closest('[data-ov-stem-group]');
  const cell = name.closest('td');
  const head = cell && group?.querySelector(`thead th:nth-child(${cell.cellIndex + 1})`);
  return [group, head].filter((element): element is Element => Boolean(element));
}

/** Is the name cut, along the axis its text runs in: its width, or its height where it stands upright (a Matrix column). The hidden copy of the whole name gives the root that size whichever way it is drawn. */
function overflows(target: Element): boolean {
  return getComputedStyle(target).writingMode.startsWith('vertical')
    ? target.scrollHeight > target.clientHeight
    : target.scrollWidth > target.clientWidth;
}

let ruler: CanvasRenderingContext2D | null | undefined;
/** On a cut name: what is drawn of it, as one string. */
const FIT = 'data-ov-fit';

/**
 * As much of the head as fits before the tail, the ellipsis and the tail, as one string; where the tail alone has no room, the last letters of it that have. The halves keep the room of the whole name, so that a name whose box is as wide as its text grows again. An engine that cuts the head by itself leaves what its last letter did not fill as a hole before the tail. Undefined where the halves are not measured: a name that is not in two halves or stands upright, or an engine without a ruler.
 */
function fitOf(name: Element): string | undefined {
  const [head, tail] = [name.children[0], name.children[1]];
  const style = getComputedStyle(name);
  if (
    name.getAttribute('data-ov-shape') !== 'split' ||
    head === undefined ||
    tail === undefined ||
    style.writingMode.startsWith('vertical')
  ) {
    return undefined;
  }

  ruler ??= name.ownerDocument.createElement('canvas').getContext('2d');
  if (ruler === null) {
    return undefined;
  }

  ruler.font = `${style.fontWeight} ${style.fontSize} ${style.fontFamily}`;
  const end = tail.getAttribute('data-ov-text') ?? '';
  const room = name.clientWidth;
  const drawn = ruler;
  /** The most letters, of `count`, that `draw` can take in the room; none where not even one fits. */
  const most = (count: number, draw: (kept: number) => string): string => {
    let fits = 0;
    let over = count + 1;
    while (over - fits > 1) {
      const middle = (fits + over) >> 1;
      if (drawn.measureText(draw(middle)).width <= room) {
        fits = middle;
      } else {
        over = middle;
      }
    }

    return draw(fits);
  };

  // No room for the whole end: its last letters, which tell two names apart longest.
  if (drawn.measureText(`…${end}`).width > room) {
    const ending = Array.from(end);
    return most(ending.length, (kept) => `…${ending.slice(ending.length - kept).join('')}`);
  }

  const start = Array.from(head.getAttribute('data-ov-text') ?? '');
  return most(start.length, (kept) => `${start.slice(0, kept).join('')}…${end}`);
}

/** The room a name stands in: its table cell or its timeline label, else the box around it. A name in a part that sizes it to its text (`ResourceRef`, a chip) says nothing of the room. */
const roomOf = (name: Element): number =>
  (name.closest('td, th, [data-ov-part="label"]') ?? name.parentElement ?? name).clientWidth;

/** The column a name stands in: its cell's place in the row; all names outside a table (a timeline's labels) are one. */
const columnOf = (name: Element): number => name.closest('td')?.cellIndex ?? -1;

/** The room in which a group's column last gave its stems way, so that a long name that scrolls out of a windowed table does not bring them back. */
const gaveWay = new WeakMap<Element, Map<number, number>>();

/** Every name is measured by one observer, all of them read before any is written. Under one `data-ov-stem-group` (a table without its texts, a caller's own list)
 *  the stems of one column give way together, whatever each stem is: one name that does not fit takes the stem from all of them, until
 *  their room changes.
 *  It is done in the next frame: drawing the halves can change the size of another observed box, which WebKit reports as a resize loop when it happens while sizes are being delivered. */
function measure(entries: readonly ResizeObserverEntry[]): void {
  requestAnimationFrame(() => {
    // The columns to judge in each group; `undefined` for all of them.
    const groups = new Map<Element, Set<number> | undefined>();
    const writes: Array<readonly [Element, boolean, (string | undefined)?]> = [];
    for (const { target } of entries) {
      // Its column was decided from the data after this measurement was asked for.
      if (target.hasAttribute('data-ov-stem-decided')) {
        continue;
      }

      const stemmed = target.hasAttribute('data-ov-stem');
      const group =
        !stemmed && target.hasAttribute('data-ov-shape')
          ? null
          : target.closest('[data-ov-stem-group]');
      if (group === null) {
        const cut = overflows(target);
        writes.push([target, cut, cut ? fitOf(target) : undefined]);
      } else if (!stemmed) {
        // The group itself or one of its column heads changed size.
        groups.set(group, undefined);
      } else if (!groups.has(group)) {
        groups.set(group, new Set([columnOf(target)]));
      } else {
        groups.get(group)?.add(columnOf(target));
      }
    }

    for (const [group, asked] of groups) {
      const columns = new Map<number, Element[]>();
      for (const member of group.querySelectorAll('[data-ov-stem]:not([data-ov-stem-decided])')) {
        const column = columnOf(member);
        if (asked === undefined || asked.has(column)) {
          const members = columns.get(column);
          if (members === undefined) {
            columns.set(column, [member]);
          } else {
            members.push(member);
          }
        }
      }

      const held = gaveWay.get(group) ?? new Map<number, number>();
      gaveWay.set(group, held);
      for (const [column, members] of columns) {
        const over = members.find(overflows);
        if (over !== undefined) {
          held.set(column, roomOf(over));
        } else if (!members.some((member) => roomOf(member) === held.get(column))) {
          held.delete(column);
        }

        const cut = held.has(column);
        for (const member of members) {
          writes.push([member, cut]);
        }
      }
    }

    for (const [target, cut, fit] of writes) {
      target.toggleAttribute(CUT, cut);
      if (fit === undefined) {
        target.removeAttribute(FIT);
      } else {
        target.setAttribute(FIT, fit);
      }

      // A stem that gave way for its group leaves a box that is not clipped, so the whole name is its tip in so many words.
      if (target.hasAttribute('data-ov-stem-tip')) {
        if (cut) {
          target.setAttribute('data-ov-tip', target.getAttribute('data-ov-full') ?? '');
        } else {
          target.removeAttribute('data-ov-tip');
        }
      }
    }
  });
}

export type MiddleEllipsisProps = {
  /** The name. Whatever is cut on screen, it reads once and whole. */
  readonly children: string;
  /** How many trailing characters stay whole when the name is cut, however short it is: the part that tells siblings apart (`-7x5nx`). Without it a third of the name stays, from 6 to 12 characters. */
  readonly tail?: number | undefined;
  /** The name is a path: what stays whole is its last segments, from a slash, up to 24 characters, so a segment is never cut through its middle. `tail` wins when it is given. */
  readonly path?: boolean | undefined;
  /** A start the name shares with its siblings (`omniview-metrics-`): drawn quiet, and the first to give way, whole, to `…`, so that what differs stays. In a table column or a timeline all stems give way together: from the data, before anything is drawn, where the column has `text` (and `stem`). Ignored unless the name begins with it and goes on. */
  readonly stem?: string | undefined;
} & DataAttributes;

/**
 * A name that keeps its distinguishing end when it is cut (design 13 COL4, T5): the start gives way with an ellipsis and the tail stays
 * whole. A name that fits is its own text, which a person selects and copies as any other. While it is cut it is drawn in the two halves, CSS deciding where the cut falls, and the whole name lies over them unseen: a selection takes all of it,
 * so what is copied is never the cut words. Whether it is cut is measured by one `ResizeObserver` for all names, and no listener is added. The root is the clipping box and carries
 * the signal for the shared tip host: the marker `data-ov-clip`, and in two halves `data-ov-full`, the whole name; the host shows the
 * full name only while the root is cut (its scroll width exceeds its width). It is a block-level box: in a block container it fills the
 * width, in a flex row it takes the width of its name up to the space it is given; its type is the context's. Props are closed: no
 * `className`, no `style`, no `title`; `data-*` passes through.
 *
 * The name is announced and copied once, whole. The two halves are boxes of a flex row, which assistive technology reads as two words
 * (`alertmanager-5d5bcf5596 -qxv45`) and a selection copies with a line break between, so they hold no text: each is hidden from assistive
 * technology and draws its half from an attribute in the stylesheet, and the name is real text in one element of its own.
 * @category Text
 * @icon scaling
 */
export function MiddleEllipsis({ children, tail, path, stem, ...rest }: MiddleEllipsisProps) {
  return (
    <EllipsisName tail={tail} path={path} stem={stem} {...dataAttributes(rest)}>
      {children}
    </EllipsisName>
  );
}

/** `MiddleEllipsis` for a part of the Kit that says the whole name by other means: without `clipTip` the shared tip host has nothing of it. */
export function EllipsisName({
  children,
  tail,
  path,
  stem,
  clipTip = true,
  ...rest
}: MiddleEllipsisProps & { readonly clipTip?: boolean | undefined }) {
  const clip = clipTip ? '' : undefined;
  // Characters, not code units: a pair is never split.
  const column = use(NameStem);
  const cuts = use(StemDecisions);
  const shared = stem ?? column?.stem;
  const stemmed =
    shared !== undefined &&
    shared !== '' &&
    children.length > shared.length &&
    children.startsWith(shared)
      ? shared
      : undefined;
  // Decided for the whole column from its data: nothing of this name is measured.
  const decided = stemmed === undefined || column === undefined ? undefined : cuts.get(column.id);
  const characters = Array.from(stemmed === undefined ? children : children.slice(stemmed.length));
  const root = useRef<HTMLSpanElement>(null);
  // Before the paint, also over what the observer wrote while the column had no decision yet.
  useLayoutEffect(() => {
    if (decided !== undefined) {
      root.current?.toggleAttribute(CUT, decided);
    }
  }, [decided, children]);
  // Observed again for another name: an observer answers a new observation, and not a new text in a box of the same size.
  useEffect(() => {
    const element = root.current;
    if (element === null || decided !== undefined || typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    // What fitted of the name before says nothing of this one.
    element.removeAttribute(FIT);
    const released = [element, ...(stemmed === undefined ? [] : roomsOf(element))].map(observe);
    return () => {
      for (const release of released) {
        release();
      }
    };
  }, [children, stemmed, decided]);
  const given = tail !== undefined && Number.isInteger(tail) && tail > 0 ? tail : undefined;
  // An end that was asked for stays however short the name is, as long as there is a start that can give way.
  const splits =
    characters.length >= SPLIT_FROM || (given !== undefined && characters.length > given);
  if (stemmed === undefined && !splits) {
    return (
      // An element of its own, as each shape is: what was written on a cut name (`CUT`, `FIT`) goes with it.
      <span
        key="plain"
        {...dataAttributes(rest)}
        className={styles.root}
        data-ov-shape="plain"
        data-ov-clip={clip}
      >
        {children}
      </span>
    );
  }

  const wanted =
    given ??
    (path === true ? pathTail(characters) : undefined) ??
    Math.min(MAX_TAIL, Math.max(MIN_TAIL, Math.floor(characters.length / 3)));
  // A tail that was asked for stays, and a path is cut by its own rule, at a slash.
  const keep = Math.min(
    characters.length - 1,
    (given === undefined && path !== true ? wordTail(characters, wanted) : undefined) ?? wanted,
  );

  if (stemmed !== undefined) {
    return (
      <span
        key="stem"
        {...dataAttributes(rest)}
        ref={root}
        className={styles.root}
        data-ov-shape="stem"
        data-ov-clip={clip}
        data-ov-stem={stemmed}
        data-ov-stem-tip={
          decided === undefined && rest['data-ov-tip'] === undefined ? '' : undefined
        }
        data-ov-stem-decided={decided === undefined ? undefined : ''}
        data-ov-tip={rest['data-ov-tip'] ?? (decided === true ? children : undefined)}
        data-ov-full={children}
      >
        <span aria-hidden="true" className={styles.painted}>
          <span className={styles.stem} data-ov-text={stemmed} />
          <span className={styles.head} data-ov-text={characters.slice(0, -keep).join('')} />
          <span className={styles.tail} data-ov-text={characters.slice(-keep).join('')} />
        </span>
        <span className={styles.name} data-ov-whole="">
          {children}
        </span>
      </span>
    );
  }

  return (
    <span
      key="split"
      {...dataAttributes(rest)}
      ref={root}
      className={styles.root}
      data-ov-shape="split"
      data-ov-clip={clip}
      data-ov-full={children}
    >
      <span
        aria-hidden="true"
        className={styles.head}
        data-ov-text={characters.slice(0, -keep).join('')}
      />
      <span
        aria-hidden="true"
        className={styles.tail}
        data-ov-text={characters.slice(-keep).join('')}
      />
      <span className={styles.name} data-ov-whole="">
        {children}
      </span>
    </span>
  );
}
