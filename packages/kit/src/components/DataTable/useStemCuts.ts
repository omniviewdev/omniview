import { useLayoutEffect, useMemo, useRef, useState, type RefObject } from 'react';
import { NO_CUTS, useFontsArrived, type StemCuts } from '../MiddleEllipsis/stemCuts';
import { canvasContext, measureText, type Measuring } from '../SourceChips/measure';
import type { DataTableColumn } from './types';
import type { NestEntry } from './useNestRows';
import type { SortedRow } from './useRowModel';

/** The levels a nested table indents (`Row.tsx`). */
const INDENTS = 6;

type Longest = {
  readonly id: string;
  /** The cell's place in its row. */
  readonly slot: number;
  readonly text: string;
  /** Levels of indent before it, in a nested table's identity column. */
  readonly depth: number;
  readonly beyond: number;
};

type Room = { readonly font: string; readonly width: number; readonly step: number };

/** The longest stemmed name of each column that says its texts, in one pass over the rows. */
function longestOf<TRow>(
  columns: ReadonlyArray<DataTableColumn<TRow>>,
  rows: ReadonlyArray<SortedRow<TRow>>,
  nest: ReadonlyArray<NestEntry<TRow>> | undefined,
  identity: number,
  lead: number,
): readonly Longest[] {
  const longest: Longest[] = [];
  columns.forEach((column, position) => {
    const { stem, text: read } = column;
    if (!stem || read === undefined) {
      return;
    }

    let text = '';
    let depth = 0;
    let most = 0;
    for (let index = 0; index < rows.length; index += 1) {
      const said = read(rows[index]!.original);
      const name: string | undefined =
        typeof said === 'string' ? said : said.find((run) => run.text.startsWith(stem))?.text;
      if (name === undefined || name.length <= stem.length || !name.startsWith(stem)) {
        continue;
      }

      const level = position === identity ? (nest?.[index]?.level ?? 1) : 1;
      const under = Math.min(level - 1, INDENTS);
      // A level of indent takes about the room of three characters.
      const length = name.length + under * 3;
      if (length > most) {
        most = length;
        text = name;
        depth = under;
      }
    }

    if (most > 0) {
      longest.push({
        id: column.id,
        slot: position + lead,
        text,
        depth,
        beyond: (column.lead ?? 0) + (column.trail ?? 0),
      });
    }
  });
  return longest;
}

/** The room for a name of no indent in the column, read from one drawn cell of it; undefined where nothing is laid out. */
function roomIn(region: HTMLElement, slot: number): Room | undefined {
  const cell = region.querySelector<HTMLElement>(
    `tbody tr[data-ov-index] > td:nth-child(${slot + 1})`,
  );
  if (cell === null || cell.clientWidth === 0) {
    return undefined;
  }

  const style = getComputedStyle(cell);
  const font = `${style.fontWeight} ${style.fontSize} ${style.fontFamily}`;
  const content = cell.querySelector<HTMLElement>('[data-ov-part="content"]');
  const step = indentStep(region);
  if (content === null) {
    const padding = Number.parseFloat(style.paddingLeft) + Number.parseFloat(style.paddingRight);
    return { font, width: cell.clientWidth - (padding || 0), step };
  }

  const level = Number(cell.parentElement?.getAttribute('aria-level') ?? 1);
  return { font, width: content.clientWidth + Math.min(level - 1, INDENTS) * step, step };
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
 * Whether each column's stems give way, decided before the rows are painted: the longest name among all rows, found when the rows
 * change, against the column's room, read when `shape` (the widths, the density) changes. A scroll asks nothing.
 */
export function useStemCuts<TRow>(
  regionRef: RefObject<HTMLElement | null>,
  columns: ReadonlyArray<DataTableColumn<TRow>>,
  rows: ReadonlyArray<SortedRow<TRow>>,
  nest: ReadonlyArray<NestEntry<TRow>> | undefined,
  identity: number,
  lead: number,
  shape: string,
): StemCuts {
  const longest = useMemo(
    () => longestOf(columns, rows, nest, identity, lead),
    [columns, rows, nest, identity, lead],
  );
  const face = useFontsArrived();
  const [cuts, setCuts] = useState(NO_CUTS);
  const pen = useRef<Measuring | null | undefined>(undefined);
  const rooms = useRef<{ key: string; of: Map<number, Room> }>({ key: '', of: new Map() });
  useLayoutEffect(() => {
    const region = regionRef.current;
    if (region === null || longest.length === 0) {
      return;
    }

    pen.current ??= canvasContext(region.ownerDocument);
    if (pen.current === null) {
      return;
    }

    const key = `${shape}|${face}`;
    if (rooms.current.key !== key) {
      rooms.current = { key, of: new Map() };
    }

    const next = new Map<string, boolean>();
    for (const { id, slot, text, depth, beyond } of longest) {
      let room = rooms.current.of.get(slot);
      if (room === undefined) {
        room = roomIn(region, slot);
        if (room === undefined) {
          continue;
        }

        rooms.current.of.set(slot, room);
      }

      next.set(
        id,
        measureText(pen.current, room.font, text) > room.width - depth * room.step - beyond + 0.5,
      );
    }

    setCuts((held) => (same(held, next) ? held : next));
  }, [regionRef, longest, shape, face]);
  return cuts;
}
