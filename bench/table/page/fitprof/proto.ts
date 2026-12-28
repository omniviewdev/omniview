// Prototypes of faster `longestIndexes` (same result, bench copy only). Not wired into the kit.
import type { ColumnSample, FitFont, SampledColumn, TextMeasurer, TextRun } from './head/sample';

type Slot = { weights: number[]; indexes: number[]; texts: string[] };
const slot = (): Slot => ({ weights: [], indexes: [], texts: [] });

/** Insert into a ranking exactly as the kit's `rank` does (heaviest first, equal weights keep the earlier row first, distinct texts). */
function insert(list: Slot, count: number, weight: number, index: number, text: string): void {
  const n = list.weights.length;
  for (let i = 0; i < n; i += 1) {
    if (list.texts[i] === text) {
      return;
    }
  }

  let at = n;
  for (let i = 0; i < n; i += 1) {
    if (weight > (list.weights[i] as number)) {
      at = i;
      break;
    }
  }

  list.weights.splice(at, 0, weight);
  list.indexes.splice(at, 0, index);
  list.texts.splice(at, 0, text);
  if (n + 1 > count) {
    list.weights.pop();
    list.indexes.pop();
    list.texts.pop();
  }
}

/** P1: same algorithm and result; no closures, no iterators, no per-row Map lookups, the threshold is a local number. */
export function longestIndexesP1<TRow>(
  rows: readonly TRow[],
  columns: ReadonlyArray<SampledColumn<TRow> & { readonly weight?: (row: TRow) => number }>,
  count = 16,
  useHint = false,
): Map<string, number[]> {
  const result = new Map<string, number[]>();
  const total = rows.length;
  for (const column of columns) {
    const lists = new Map<string, Slot>();
    const textList = slot();
    let textFloor = -1; // the weight a string must beat once its list is full
    const kept = slot();
    let keptFloor = -1;
    const read = column.text;
    const tail = column.tail;
    const weigh = column.weight;
    for (let index = 0; index < total; index += 1) {
      const row = rows[index] as TRow;
      // P2: a column that can say how long its text is without building it skips the accessor once its ranking is full and the row cannot enter.
      if (
        useHint &&
        weigh !== undefined &&
        textFloor >= 0 &&
        weigh(row) <= textFloor &&
        tail === undefined
      ) {
        continue;
      }

      const content = read(row);
      let first = '';
      if (typeof content === 'string') {
        first = content;
        const length = content.length;
        if (length > textFloor && length > 0) {
          insert(textList, count, length, index, content);
          textFloor =
            textList.weights.length >= count
              ? (textList.weights[textList.weights.length - 1] as number)
              : -1;
        }
      } else {
        for (let position = 0; position < content.length; position += 1) {
          const run = content[position] as TextRun;
          if (position === 0) {
            first = run.text;
          }

          const key =
            position === 0 && (run.font ?? 'text') === 'text'
              ? '0|text'
              : `${position}|${run.font ?? 'text'}`;
          let list = lists.get(key);
          if (list === undefined) {
            list = slot();
            lists.set(key, list);
          }

          const length = run.text.length;
          const full = list.weights.length >= count;
          if (length > 0 && (!full || length > (list.weights[list.weights.length - 1] as number))) {
            insert(list, count, length, index, run.text);
          }
        }
      }

      if (tail !== undefined) {
        const keep = tail(row);
        if (keep > 0 && (keptFloor < 0 || keep > keptFloor)) {
          insert(kept, count, keep, index, first.slice(-keep));
          keptFloor =
            kept.weights.length >= count ? (kept.weights[kept.weights.length - 1] as number) : -1;
        }
      }
    }

    const indexes = new Set<number>();
    for (const i of textList.indexes) {
      indexes.add(i);
    }

    for (const list of lists.values()) {
      for (const i of list.indexes) {
        indexes.add(i);
      }
    }

    for (const i of kept.indexes) {
      indexes.add(i);
    }

    result.set(column.id, [...indexes]);
  }

  return result;
}

type Candidate = { readonly text: string; readonly font: FitFont; readonly extra: number };

/**
 * P3: the kit's `measureSample` with canvas calls pruned. Per column the candidate strings are ranked by an upper bound of their width (the sum
 * of their characters' advances, measured once per character, plus a slack for kerning and shaping); they are measured widest-bound first and
 * the walk stops when a bound cannot beat the widest width measured. A string outside Latin (a character above U+02FF) has no bound: always measured.
 */
export function measureSamplePruned<TRow>(
  rows: readonly TRow[],
  indexes: readonly number[],
  columns: ReadonlyArray<SampledColumn<TRow>>,
  measure: TextMeasurer,
  raw: (text: string, font: FitFont) => number,
  longest?: ReadonlyMap<string, readonly number[]>,
  slackRatio = 0.04,
  slackPx = 3,
): { samples: Map<string, ColumnSample>; measured: number; candidates: number } {
  const seen = new Map<string, number>();
  const width = (text: string, font: FitFont) => {
    const key = `${font}|${text}`;
    let measured = seen.get(key);
    if (measured === undefined) {
      measured = measure(text, font);
      seen.set(key, measured);
    }

    return measured;
  };

  const advances: Record<FitFont, Map<string, number>> = {
    text: new Map(),
    small: new Map(),
    mono: new Map(),
  };
  const bound = (text: string, font: FitFont): number => {
    const cache = advances[font];
    let total = 0;
    for (let i = 0; i < text.length; i += 1) {
      if (text.charCodeAt(i) > 0x2ff) {
        return Number.POSITIVE_INFINITY;
      }

      const ch = text[i] as string;
      let advance = cache.get(ch);
      if (advance === undefined) {
        advance = raw(ch, font);
        cache.set(ch, advance);
      }

      total += advance;
    }

    return total;
  };

  let measured = 0;
  let candidates = 0;
  const result = new Map<string, ColumnSample>();
  for (const column of columns) {
    const texts = new Map<string, Candidate>();
    const tails = new Map<string, Candidate>();
    const read = (index: number) => {
      const row = rows[index];
      if (row === undefined) {
        return;
      }

      const content = column.text(row);
      const runs: readonly TextRun[] = typeof content === 'string' ? [{ text: content }] : content;
      for (let position = 0; position < runs.length; position += 1) {
        const run = runs[position] as TextRun;
        if (run.text === '') {
          continue;
        }

        const font = run.font ?? 'text';
        texts.set(`${font}|${run.extra ?? 0}|${run.text}`, {
          text: run.text,
          font,
          extra: run.extra ?? 0,
        });
        const kept = position === 0 ? (column.tail?.(row) ?? 0) : 0;
        if (kept > 0) {
          const end = run.text.slice(-kept);
          tails.set(`${font}|${end}`, { text: end, font, extra: 0 });
        }
      }
    };

    for (const index of indexes) {
      read(index);
    }

    for (const index of longest?.get(column.id) ?? []) {
      read(index);
    }

    const walk = (set: Map<string, Candidate>): number => {
      const ranked = [...set.values()].map((entry) => ({
        entry,
        upper: bound(entry.text, entry.font) + entry.extra,
      }));
      candidates += ranked.length;
      ranked.sort((a, b) => b.upper - a.upper);
      let best = 0;
      for (const { entry, upper } of ranked) {
        if (upper + upper * slackRatio + slackPx <= best) {
          break;
        }

        measured += 1;
        best = Math.max(best, width(entry.text, entry.font) + entry.extra);
      }

      return best;
    };

    result.set(column.id, { textWidth: walk(texts), tailWidth: walk(tails) });
  }

  return { samples: result, measured, candidates };
}
