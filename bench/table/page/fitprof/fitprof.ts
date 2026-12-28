// B5 profile: a COPY of bench/table/page/fit.ts's plan path with the kit's TableFit sources snapshotted (head = HEAD, pre = the commit
// before the longest-strings pass) so time can be attributed step by step. Not part of the bench pages; built by bench/table/fitprof.mjs.
import * as headFit from './head/fitColumns';
import * as headPlan from './head/planFit';
import * as headSample from './head/sample';
import * as preSample from './pre/sample';
import * as prePlan from './pre/planFit';
import * as preFit from './pre/fitColumns';
import { longestIndexesP1, measureSamplePruned } from './proto';

type Row = {
  name: string;
  namespace: string;
  nameTail: number;
  ready?: { ready: number; total: number };
  status?: { word: string };
  restarts?: number;
  createdAt?: number;
  node?: string;
  ip?: string;
};
type Col = headSample.SampledColumn<Row> & {
  weight?: (row: Row) => number;
  kind: 'fixed' | 'flex' | 'id';
  header: string;
  sortable: boolean;
  width?: number;
  lead?: number;
  utility?: boolean;
};

const FAMILY = "'Int UI Inter', -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif";
const FONTS = {
  text: `400 13px ${FAMILY}`,
  small: `400 12px ${FAMILY}`,
  mono: '400 13px monospace',
} as const;
const STEM = (row: Row) => row.name.slice(0, row.name.length - row.nameTail);
const stamp = (row: Row) =>
  row.createdAt === undefined
    ? ''
    : new Date(row.createdAt).toISOString().slice(0, 19).replace('T', ' ');
const COLUMNS: Col[] = [
  {
    id: 'select',
    kind: 'fixed',
    header: '',
    sortable: false,
    width: 46,
    utility: true,
    text: () => '',
  },
  {
    id: 'name',
    kind: 'id',
    header: 'Name',
    sortable: true,
    lead: 36,
    text: (row) => [{ text: row.name }, { text: row.namespace, font: 'small' }],
    tail: (row) => row.nameTail,
  },
  {
    id: 'ready',
    kind: 'fixed',
    header: 'Ready',
    sortable: true,
    width: 59,
    text: (row) => (row.ready === undefined ? '' : `${row.ready.ready}/${row.ready.total}`),
  },
  {
    id: 'status',
    kind: 'fixed',
    header: 'Status',
    sortable: true,
    width: 157,
    text: (row) => row.status?.word ?? '',
  },
  {
    id: 'restarts',
    kind: 'fixed',
    header: 'Restarts',
    sortable: true,
    width: 72,
    text: (row) => (row.restarts === undefined ? '' : String(row.restarts)),
  },
  { id: 'age', kind: 'fixed', header: 'Age', sortable: true, width: 59, text: () => '' },
  { id: 'node', kind: 'flex', header: 'Node', sortable: true, text: (row) => row.node ?? '' },
  { id: 'ip', kind: 'flex', header: 'IP', sortable: true, text: (row) => row.ip ?? '' },
  {
    id: 'controller',
    kind: 'flex',
    header: 'Controller',
    sortable: true,
    text: (row) => STEM(row),
  },
  {
    id: 'namespace',
    kind: 'flex',
    header: 'Namespace',
    sortable: true,
    text: (row) => row.namespace,
  },
  {
    id: 'created',
    kind: 'flex',
    header: 'Created',
    sortable: true,
    text: (row) => stamp(row),
    weight: () => 19,
  },
  {
    id: 'selector',
    kind: 'flex',
    header: 'Selector',
    sortable: false,
    text: (row) => `app.kubernetes.io/name=${STEM(row)}`,
  },
];
const FLEX = COLUMNS.filter((c) => c.kind !== 'fixed');

const now = () => performance.now();
const pct = (values: number[], p: number) => {
  const s = [...values].sort((a, b) => a - b);
  return s[Math.min(s.length - 1, Math.max(0, Math.ceil(p * s.length) - 1))] ?? 0;
};
const sum = (values: number[]) => ({
  p50: pct(values, 0.5),
  p95: pct(values, 0.95),
  max: pct(values, 1),
  n: values.length,
});

const makeMeasurer = () => {
  const context = document.createElement('canvas').getContext('2d');
  if (context === null) throw new Error('no canvas');
  return headSample.createTextMeasurer(FONTS, context);
};

async function load(name: string): Promise<Row[]> {
  return (await (await fetch(`/corpus/rows-${name}.json`)).json()) as Row[];
}

type Variant = 'pre' | 'head' | 'p1' | 'p2' | 'p3' | 'p4';
const rawContext = document.createElement('canvas').getContext('2d') as CanvasRenderingContext2D;
const rawMeasure = (text: string, font: headSample.FitFont) => {
  if (rawContext.font !== FONTS[font]) rawContext.font = FONTS[font];
  return rawContext.measureText(text).width;
};
const stats = { measured: 0, candidates: 0 };
type Step = {
  longest: number;
  indexes: number;
  measure: number;
  merge: number;
  inputs: number;
  plan: number;
  total: number;
};

/** One plan from a fresh or given measurer, each step timed. */
function once(
  variant: Variant,
  rows: Row[],
  measure: headSample.TextMeasurer,
  window: { first: number; last: number },
  longestIn?: Map<string, number[]>,
): Step & {
  longestOut?: Map<string, number[]>;
  widths: readonly number[];
  samples: Map<string, headSample.ColumnSample>;
} {
  const sample = variant === 'pre' ? preSample : headSample;
  const fit = variant === 'pre' ? preFit : headFit;
  const planFit = variant === 'pre' ? prePlan.planFit : headPlan.planFit;
  const t0 = now();
  let longest = longestIn;
  if (variant !== 'pre' && longest === undefined) {
    longest =
      variant === 'p1' || variant === 'p4'
        ? longestIndexesP1(rows, FLEX, 16, variant === 'p4')
        : variant === 'p2'
          ? longestIndexesP1(rows, FLEX, 16, true)
          : headSample.longestIndexes(rows, FLEX);
  }
  const t1 = now();
  const idx = sample.sampleIndexes(rows.length, window);
  const t2 = now();
  let samples: Map<string, headSample.ColumnSample>;
  if (variant === 'p3' || variant === 'p4') {
    const r = measureSamplePruned(rows, idx, FLEX, measure, rawMeasure, longest);
    samples = r.samples;
    stats.measured = r.measured;
    stats.candidates = r.candidates;
  } else {
    samples = (sample.measureSample as any)(rows, idx, FLEX, measure, longest);
  }
  const t3 = now();
  const merged = sample.mergeSamples(undefined, samples);
  const t4 = now();
  const inputs = fit.fitInputs(COLUMNS as any, merged, measure);
  const t5 = now();
  const result = planFit(inputs, 1117);
  const t6 = now();
  return {
    samples,
    longest: t1 - t0,
    indexes: t2 - t1,
    measure: t3 - t2,
    merge: t4 - t3,
    inputs: t5 - t4,
    plan: t6 - t5,
    total: t6 - t0,
    longestOut: longest,
    widths: result.widths,
  };
}

const KEYS = ['longest', 'indexes', 'measure', 'merge', 'inputs', 'plan', 'total'] as const;

/** Cold (fresh canvas context and measurer each rep) and warm (one measurer, longest kept / found again) by step. */
function attribute(variant: Variant, rows: Row[], reps: number) {
  const cold: Step[] = [];
  const dataChange: Step[] = [];
  const warm: Step[] = [];
  let widths: readonly number[] = [];
  for (let rep = 0; rep < reps; rep += 1) {
    const r = once(variant, rows, makeMeasurer(), { first: 0, last: 40 });
    cold.push(r);
    widths = r.widths;
  }
  const m = makeMeasurer();
  const first = once(variant, rows, m, { first: 0, last: 40 });
  for (let rep = 0; rep < reps; rep += 1) {
    warm.push(
      once(variant, rows, m, { first: 100 + rep * 90, last: 140 + rep * 90 }, first.longestOut),
    );
    dataChange.push(once(variant, rows, m, { first: 100 + rep * 90, last: 140 + rep * 90 }));
  }
  const reference = once('head', rows, makeMeasurer(), { first: 0, last: 40 }).samples;
  const mine = once(variant, rows, makeMeasurer(), { first: 0, last: 40 });
  const sampleDiff = FLEX.map((c) => {
    const a = reference.get(c.id)!;
    const b = mine.samples.get(c.id)!;
    return Math.max(Math.abs(a.textWidth - b.textWidth), Math.abs(a.tailWidth - b.tailWidth));
  });
  const fold = (list: Step[]) =>
    Object.fromEntries(KEYS.map((k) => [k, sum(list.map((s) => s[k]))]));
  return {
    cold: fold(cold),
    warm: fold(warm),
    dataChange: fold(dataChange),
    widths,
    sampleDiffVsHead: sampleDiff,
    measuredStrings: { ...stats },
  };
}

/** Floors: the accessors alone, the ranking on top of them, the canvas alone. */
function floors(rows: Row[], reps: number) {
  const accessors: number[] = [];
  const perColumn: Record<string, number[]> = {};
  let sink = 0;
  for (let rep = 0; rep < reps; rep += 1) {
    const t0 = now();
    for (const column of FLEX) {
      const c0 = now();
      for (let i = 0; i < rows.length; i += 1) {
        const content = column.text(rows[i] as Row);
        sink += typeof content === 'string' ? content.length : content.length;
        if (column.tail !== undefined) sink += column.tail(rows[i] as Row);
      }
      (perColumn[column.id] ??= []).push(now() - c0);
    }
    accessors.push(now() - t0);
  }
  const longestPerColumn: Record<string, number[]> = {};
  const longestHead: number[] = [];
  for (let rep = 0; rep < reps; rep += 1) {
    const t0 = now();
    for (const column of FLEX) {
      const c0 = now();
      headSample.longestIndexes(rows, [column]);
      (longestPerColumn[column.id] ??= []).push(now() - c0);
    }
    longestHead.push(now() - t0);
  }
  // Canvas: the unique strings of the sample, measured on a fresh context, and the same on a warmed canvas (the engine's glyph cache).
  const longest = headSample.longestIndexes(rows, FLEX);
  const seen = new Map<string, [string, 'text' | 'small' | 'mono']>();
  const idx = headSample.sampleIndexes(rows.length, { first: 0, last: 40 });
  for (const column of FLEX) {
    const take = (i: number) => {
      const content = column.text(rows[i] as Row);
      const runs =
        typeof content === 'string' ? [{ text: content, font: undefined as any }] : content;
      runs.forEach((run: any, position: number) => {
        if (run.text === '') return;
        const font = run.font ?? 'text';
        seen.set(`${font}|${run.text}`, [run.text, font]);
        const kept = position === 0 ? (column.tail?.(rows[i] as Row) ?? 0) : 0;
        if (kept > 0) seen.set(`${font}|${run.text.slice(-kept)}`, [run.text.slice(-kept), font]);
      });
    };
    for (const i of idx) take(i);
    for (const i of longest.get(column.id) ?? []) take(i);
  }
  const strings = [...seen.values()];
  const canvas: number[] = [];
  const canvasWarm: number[] = [];
  for (let rep = 0; rep < reps; rep += 1) {
    const context = document.createElement('canvas').getContext('2d') as CanvasRenderingContext2D;
    const t0 = now();
    for (const [text, font] of strings) {
      if (context.font !== FONTS[font]) context.font = FONTS[font];
      sink += context.measureText(text).width;
    }
    canvas.push(now() - t0);
    const t1 = now();
    for (const [text, font] of strings) {
      if (context.font !== FONTS[font]) context.font = FONTS[font];
      sink += context.measureText(text).width;
    }
    canvasWarm.push(now() - t1);
  }
  return {
    sink,
    accessors: sum(accessors),
    accessorsPerColumn: Object.fromEntries(Object.entries(perColumn).map(([k, v]) => [k, sum(v)])),
    longestHead: sum(longestHead),
    longestPerColumn: Object.fromEntries(
      Object.entries(longestPerColumn).map(([k, v]) => [k, sum(v)]),
    ),
    uniqueStrings: strings.length,
    longestSizes: Object.fromEntries([...longest].map(([k, v]) => [k, v.length])),
    canvasFresh: sum(canvas),
    canvasWarmCtx: sum(canvasWarm),
  };
}

/** The prototype returns the same row set as the kit for each column? */
function sameLongest(rows: Row[]) {
  const a = headSample.longestIndexes(rows, FLEX);
  const b = longestIndexesP1(rows, FLEX);
  return FLEX.map((c) => {
    const x = [...(a.get(c.id) ?? [])].sort((p, q) => p - q).join(',');
    const y = [...(b.get(c.id) ?? [])].sort((p, q) => p - q).join(',');
    return { id: c.id, same: x === y };
  });
}

/** The very first plan of a fresh page (JIT cold, canvas cold): what a table's first mount pays. */
function firstCall(variant: Variant, rows: Row[], prewarm: boolean) {
  if (prewarm) {
    // One short string per face on a throwaway context: the engine's font setup, outside the timed plan.
    for (const font of ['text', 'small', 'mono'] as const) rawMeasure('Hg', font);
  }
  const r = once(variant, rows, makeMeasurer(), { first: 0, last: 40 });
  return Object.fromEntries(KEYS.map((k) => [k, r[k]]));
}

/** How far a string's true canvas width exceeds the sum of its characters' advances (what P3 bounds by), over random Latin strings. */
function boundCheck() {
  let seed = 7;
  const random = () => {
    seed = (seed * 1664525 + 1013904223) % 4294967296;
    return seed / 4294967296;
  };
  const alphabet = 'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-./:=_ ';
  const out: Record<string, { worstOver: number; worstRatio: number; strings: number }> = {};
  for (const font of ['text', 'small', 'mono'] as const) {
    let worstOver = -Infinity;
    let worstRatio = -Infinity;
    for (let n = 0; n < 4000; n += 1) {
      const length = 1 + Math.floor(random() * 60);
      let text = '';
      for (let i = 0; i < length; i += 1) text += alphabet[Math.floor(random() * alphabet.length)];
      let sumAdvance = 0;
      for (const ch of text) sumAdvance += rawMeasure(ch, font);
      const real = rawMeasure(text, font);
      worstOver = Math.max(worstOver, real - sumAdvance);
      worstRatio = Math.max(worstRatio, (real - sumAdvance) / sumAdvance);
    }
    out[font] = { worstOver, worstRatio, strings: 4000 };
  }
  return out;
}

window.__prof = {
  boundCheck,
  first: async (variant: Variant, name: string, prewarm = false) => {
    const rows = await load(name);
    return firstCall(variant, rows, prewarm);
  },
  accuracy: async (variant: Variant, name: string) => {
    const rows = await load(name);
    const reference = once('head', rows, makeMeasurer(), { first: 0, last: 40 }).samples;
    const mine = once(variant, rows, makeMeasurer(), { first: 0, last: 40 });
    return FLEX.map((c) => {
      const a = reference.get(c.id)!;
      const b = mine.samples.get(c.id)!;
      return Math.max(Math.abs(a.textWidth - b.textWidth), Math.abs(a.tailWidth - b.tailWidth));
    });
  },
  attribute: async (variant: Variant, name: string, reps: number) =>
    attribute(variant, await load(name), reps),
  floors: async (name: string, reps: number) => floors(await load(name), reps),
  same: async (name: string) => sameLongest(await load(name)),
  // for the CDP profile: n cold plans, no timing inside
  loop: async (variant: Variant, name: string, reps: number) => {
    const rows = await load(name);
    for (let rep = 0; rep < reps; rep += 1)
      once(variant, rows, makeMeasurer(), { first: 0, last: 40 });
  },
  ua: navigator.userAgent,
};

declare global {
  interface Window {
    __prof: any;
  }
}
