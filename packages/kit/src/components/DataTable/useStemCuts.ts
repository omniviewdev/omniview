import { useEffect, useLayoutEffect, useMemo, useRef, useState, type RefObject } from 'react';
import { nameEms } from '../MiddleEllipsis/nameWidth';
import { NO_CUTS, type StemCuts } from '../MiddleEllipsis/stemCuts';
import type { DataTableColumn } from './types';
import type { NestEntry } from './useNestRows';
import { advancesOf, faceOf, summedWidth, type Advances, type Face } from './faceWidths';
import type { SortedRow } from './useRowModel';

/** The levels a nested table indents (`Row.tsx`). */
const INDENTS = 6;

/** How a column's names are reckoned: by the sums of a face, or, without them, by the cautious estimate at a size. */
type Reckoning = {
  readonly size: number;
  readonly code: boolean;
  readonly advances: Advances | undefined;
};

/**
 * The widest rows of one level: of those that say what stands beside their name, the widest name with its own; of the others, the
 * widest name alone. A row's name is never added to what stands beside another's.
 */
type Level = { said: number; bare: number };

type Widest = {
  readonly id: string;
  /** The cell's place in its row. */
  readonly slot: number;
  /** By levels of indent: the widest row in px. Worked out once for a reckoning, in one pass over the rows. */
  readonly widths: (by: Reckoning) => readonly Level[];
  readonly declared: number;
};

/** What a column's room hangs on beside its width, read once from a drawn cell for a size of text. */
type Chrome = {
  readonly size: number;
  readonly code: boolean;
  /** The cell's padding, and in a nested table what stands before the content of a row of no indent. */
  readonly inset: number;
  /** The widest of what stands beside a name. */
  readonly mark: number;
  readonly step: number;
  /** The names' face, where all drawn names have one whose sums hold. */
  readonly face: Face | undefined;
};

type Width = { readonly name: string; readonly by: Reckoning; readonly width: number };

/** The width of a row's name, by the row: a patch of a long list works out the names that changed and no other. */
type Known = Map<string, WeakMap<WeakKey, Width>>;

const widthOf = (name: string, { size, code, advances }: Reckoning) =>
  (advances === undefined ? undefined : summedWidth(name, advances)) ?? nameEms(name, code) * size;

/** Each column that says its texts, and how its widest name is found. */
function widestOf<TRow>(
  columns: ReadonlyArray<DataTableColumn<TRow>>,
  rows: ReadonlyArray<SortedRow<TRow>>,
  nest: ReadonlyArray<NestEntry<TRow>> | undefined,
  identity: number,
  lead: number,
  names: Known,
): readonly Widest[] {
  const widest: Widest[] = [];
  columns.forEach((column, position) => {
    const { stem, text: read } = column;
    if (!stem || read === undefined) {
      return;
    }

    let known = names.get(column.id);
    if (known === undefined) {
      names.set(column.id, (known = new WeakMap()));
    }

    let last: readonly [Reckoning, readonly Level[]] | undefined;
    widest.push({
      id: column.id,
      slot: position + lead,
      declared: (column.lead ?? 0) + (column.trail ?? 0),
      widths: (by) => {
        if (last?.[0] === by) {
          return last[1];
        }

        const widths: Level[] = [];
        for (let index = 0; index < rows.length; index += 1) {
          const row = rows[index]!.original;
          const said = read(row);
          // Of several runs the first is the name; the others are lines of their own.
          const run = typeof said === 'string' ? undefined : said[0];
          const name = typeof said === 'string' ? said : (run?.text ?? '');
          const keyed = typeof row === 'object' && row !== null ? (row as WeakKey) : undefined;
          let found = keyed === undefined ? undefined : known.get(keyed);
          if (found?.name !== name || found.by !== by) {
            // A run in another face is not summed from the name's.
            const width =
              run?.font === undefined || run.font === 'text'
                ? widthOf(name, by)
                : nameEms(name, run.font === 'mono') * by.size;
            found = { name, by, width };
            if (keyed !== undefined) {
              known.set(keyed, found);
            }
          }

          const level = position === identity ? (nest?.[index]?.level ?? 1) : 1;
          const under = Math.min(level - 1, INDENTS);
          const held = (widths[under] ??= { said: 0, bare: 0 });
          if (run?.extra === undefined) {
            held.bare = Math.max(held.bare, found.width);
          } else {
            held.said = Math.max(held.said, found.width + run.extra);
          }
        }

        last = [by, widths];
        return widths;
      },
    });
  });
  return widest;
}

const pixels = (value: string) => Number.parseFloat(value) || 0;

/** The room what stands beside `name` takes, up to the box `within`. */
function beside(name: Element, within: Element): number {
  let taken = 0;
  for (let node = name; node !== within && node.parentElement !== null; node = node.parentElement) {
    const parent = node.parentElement;
    const style = getComputedStyle(parent);
    // What stands above or under the name takes none of its line.
    if (style.display.endsWith('flex') && style.flexDirection.startsWith('column')) {
      continue;
    }

    if (parent !== within) {
      taken += pixels(style.paddingLeft) + pixels(style.paddingRight);
    }

    const gap = pixels(style.columnGap);
    for (const sibling of parent.children) {
      if (sibling === node) {
        continue;
      }

      const own = getComputedStyle(sibling);
      if (own.position === 'absolute' || own.display === 'none') {
        continue;
      }

      const width = (sibling as HTMLElement).offsetWidth;
      if (width > 0) {
        taken += width + gap + pixels(own.marginLeft) + pixels(own.marginRight);
      }
    }
  }

  return taken;
}

/** Read from the drawn cells of a column; undefined while none is laid out with a name in it. */
function chromeOf(region: HTMLElement, slot: number): Chrome | undefined {
  const cells = region.querySelectorAll<HTMLElement>(
    `tbody tr[data-ov-index] > td:nth-child(${slot + 1})`,
  );
  let read: Chrome | undefined;
  let face: Face | undefined;
  let mark = 0;
  for (const cell of cells) {
    const name = cell.querySelector('[data-ov-stem]');
    if (name === null || cell.clientWidth === 0) {
      continue;
    }

    const content = cell.querySelector<HTMLElement>('[data-ov-part="content"]');
    mark = Math.max(mark, beside(name, content ?? cell));
    const style = getComputedStyle(name);
    const own = faceOf(style);
    // One name in another face, such as a bold one, and no width of a canvas holds for the column.
    face = read !== undefined && face?.font !== own?.font ? undefined : own;
    if (read === undefined) {
      const padded = getComputedStyle(cell);
      const padding = pixels(padded.paddingLeft) + pixels(padded.paddingRight);
      const step = indentStep(region);
      const level = Number(cell.parentElement?.getAttribute('aria-level') ?? 1);
      read = {
        size: pixels(style.fontSize),
        code: /mono/iu.test(style.fontFamily),
        inset:
          content === null
            ? padding
            : cell.clientWidth - content.clientWidth - Math.min(level - 1, INDENTS) * step,
        mark: 0,
        step,
        face: undefined,
      };
    }
  }

  return read === undefined ? undefined : { ...read, mark, face };
}

/** The width of one level of indent, from any indented row in view. */
function indentStep(region: HTMLElement): number {
  const indent = region.querySelector<HTMLElement>('tbody [data-ov-part="indent"]');
  const level = Number(indent?.closest('tr')?.getAttribute('aria-level') ?? 1);
  return indent !== null && level > 1 && indent.offsetWidth > 0
    ? indent.offsetWidth / Math.min(level - 1, INDENTS)
    : 20;
}

const same = (a: StemCuts, b: StemCuts) =>
  a.size === b.size && [...a].every(([id, cut]) => b.get(id) === cut);

/**
 * Whether each column's stems give way, decided before the rows are painted: the widest name among all rows, estimated by arithmetic
 * when the rows change, against the column's width. The DOM is read when the column or the size of the text changes (and on every
 * frame of a column's drag, for its width alone); a scroll and a patch of rows read nothing.
 *
 * `probe` is a box of one em of the cells' text, so that another size of text is noticed; `drawn` says there are cells to read.
 */
export function useStemCuts<TRow>(
  regionRef: RefObject<HTMLElement | null>,
  probe: RefObject<HTMLElement | null>,
  columns: ReadonlyArray<DataTableColumn<TRow>>,
  rows: ReadonlyArray<SortedRow<TRow>>,
  nest: ReadonlyArray<NestEntry<TRow>> | undefined,
  identity: number,
  lead: number,
  drawn: boolean,
): StemCuts {
  const [names] = useState<Known>(() => new Map());
  // One object for each way of reckoning, so that what was worked out for it is known to hold.
  const [reckonings] = useState(() => new Map<Advances | string, Reckoning>());
  const widest = useMemo(
    () => widestOf(columns, rows, nest, identity, lead, names),
    [columns, rows, nest, identity, lead, names],
  );
  const [cuts, setCuts] = useState(NO_CUTS);
  const held = useRef(NO_CUTS);
  const latest = useRef(widest);
  const chrome = useRef(new Map<string, Chrome>());
  const widths = useRef(new Map<string, number>());
  /** Where a column was judged before its face had arrived: there, and for those rows, the cautious answer stands. */
  const early = useRef(new Map<string, readonly [at: string, rows: Widest]>());
  const judge = useRef((_resized: boolean): StemCuts | undefined => undefined);

  // Declared first, so that the effects below judge by this render's columns.
  useLayoutEffect(() => {
    judge.current = (resized) => {
      const region = regionRef.current;
      if (region === null) {
        return undefined;
      }

      const next = new Map<string, boolean>();
      for (const column of latest.current) {
        const { id, slot, declared } = column;
        let width = resized ? undefined : widths.current.get(id);
        if (width === undefined) {
          width = region.querySelector(`thead th:nth-child(${slot + 1})`)?.clientWidth ?? 0;
          widths.current.set(id, width);
        }

        let read = chrome.current.get(id);
        if (read === undefined) {
          read = chromeOf(region, slot);
          if (read !== undefined) {
            chrome.current.set(id, read);
          }
        }

        if (width === 0 || read === undefined) {
          continue;
        }

        const room = width - read.inset;
        const drawn = Math.max(read.mark, declared);
        const { size, step, code, face } = read;
        let advances = face === undefined ? undefined : advancesOf(face);
        if (face !== undefined) {
          const at = `${width}/${size}`;
          const held = early.current.get(id);
          if (advances === undefined) {
            early.current.set(id, [at, column]);
          } else if (held?.[0] === at && held[1] === column) {
            advances = undefined;
          }
        }

        const key = advances ?? `${size} ${code}`;
        let by = reckonings.get(key);
        if (by === undefined) {
          reckonings.set(key, (by = { size, code, advances }));
        }

        next.set(
          id,
          column.widths(by).some(({ said, bare }, under) => {
            const left = room - under * step;
            return (said > 0 && said + declared > left) || (bare > 0 && bare + drawn > left);
          }),
        );
      }

      return next;
    };
  });

  const apply = (resized: boolean) => {
    const next = judge.current(resized);
    // The same again sets no state: React would draw the table once more to find that out.
    if (next !== undefined && !same(held.current, next)) {
      held.current = next;
      setCuts(next);
    }

    return next;
  };

  useLayoutEffect(() => {
    latest.current = widest;
    if (drawn && widest.length > 0) {
      apply(false);
    }
  }, [widest, drawn]);

  // What changes a column's room: its width (a resize, a drag) and the size of the text.
  const watched = widest.map(({ id, slot }) => `${id}:${slot}`).join();
  useEffect(() => {
    const region = regionRef.current;
    if (region === null || watched === '' || typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    let size = probe.current?.getBoundingClientRect().width;
    const observer = new ResizeObserver(() => {
      const now = probe.current?.getBoundingClientRect().width;
      // Another size of text makes what stands beside the names another width too.
      if (now !== size) {
        size = now;
        chrome.current.clear();
      }

      // Written on the names that are there, so that the frame with the new width is painted with the new decision. Nothing is rendered
      // here: a render inside this callback also runs the effects and updates that wait, which change sizes that are being observed.
      // The state follows, for the tips and the rows yet to come.
      const next = apply(true);
      for (const { id, slot } of latest.current) {
        const cut = next?.get(id);
        if (cut === undefined) {
          continue;
        }

        for (const name of region.querySelectorAll(
          `tbody tr[data-ov-index] > td:nth-child(${slot + 1}) [data-ov-stem-decided]`,
        )) {
          name.toggleAttribute('data-ov-cut', cut);
        }
      }
    });
    for (const { slot } of latest.current) {
      const head = region.querySelector(`thead th:nth-child(${slot + 1})`);
      if (head !== null) {
        observer.observe(head);
      }
    }

    if (probe.current !== null) {
      observer.observe(probe.current);
    }

    return () => {
      observer.disconnect();
      chrome.current.clear();
      widths.current.clear();
    };
  }, [regionRef, probe, watched]);
  return cuts;
}
