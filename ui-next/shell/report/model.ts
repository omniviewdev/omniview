// The Report window's plain logic: words, sizes, what is highlighted and how a flat tree nests. No React, no kit.

import type { Category, Form, Support, TreeRow } from './types';

export const CATEGORIES: ReadonlyArray<{ readonly value: Category; readonly label: string }> = [
  { value: 'bug', label: 'Bug' },
  { value: 'slow', label: 'Slow' },
  { value: 'crash', label: 'Crash' },
  { value: 'plugin', label: 'Plugin problem' },
];

export function categoryOf(value: string): Category {
  return CATEGORIES.find((category) => category.value === value)?.value ?? 'bug';
}

const KIB = 1024;
const MIB = KIB * KIB;

/** A size in the units a person reads: bytes under 1 KiB, then KiB and MiB with one decimal. */
export function formatBytes(bytes: number): string {
  if (bytes < KIB) {
    return `${bytes} B`;
  }

  return bytes < MIB ? `${(bytes / KIB).toFixed(1)} KiB` : `${(bytes / MIB).toFixed(1)} MiB`;
}

export type Piece = { readonly text: string; readonly marker: boolean };

/** The replacement markers the scrubber writes: `<user>`, `<home>`, `<redacted>`, `<context>` and the like. */
const MARKER = /<[a-z][a-z0-9-]*>/g;

/** Splits a text into plain pieces and replacement markers, so that the markers are drawn highlighted. */
export function pieces(text: string): readonly Piece[] {
  const out: Piece[] = [];
  let from = 0;
  for (const match of text.matchAll(MARKER)) {
    if (match.index > from) {
      out.push({ text: text.slice(from, match.index), marker: false });
    }

    out.push({ text: match[0], marker: true });
    from = match.index + match[0].length;
  }

  if (from < text.length) {
    out.push({ text: text.slice(from), marker: false });
  }

  return out;
}

export type TreeNode = { readonly row: TreeRow; readonly children: readonly TreeNode[] };

/** Nests the flat rows of a tree preview by their depth. A row deeper than its predecessor by more than one level hangs from that predecessor. */
export function nest(rows: readonly TreeRow[]): readonly TreeNode[] {
  const roots: Array<{ row: TreeRow; children: unknown[] }> = [];
  const stack: Array<{ row: TreeRow; children: unknown[] }> = [];
  for (const row of rows) {
    const node = { row, children: [] as unknown[] };
    while (stack.length > 0 && stack[stack.length - 1].row.depth >= row.depth) {
      stack.pop();
    }

    (stack.length === 0 ? roots : stack[stack.length - 1].children).push(node);
    stack.push(node);
  }

  return roots as TreeNode[];
}

export const LIMITS = { description: 8192, expected: 4096, steps: 4096 } as const;

export const FREQUENCIES: ReadonlyArray<{ readonly value: string; readonly label: string }> = [
  { value: '', label: 'Not sure' },
  { value: 'once', label: 'Happened once' },
  { value: 'sometimes', label: 'Happens sometimes' },
  { value: 'always', label: 'Happens every time' },
];

export const IMPACTS: ReadonlyArray<{ readonly value: string; readonly label: string }> = [
  { value: '', label: 'Not sure' },
  { value: 'blocked', label: 'Blocks my work' },
  { value: 'degraded', label: 'Makes work harder' },
  { value: 'cosmetic', label: 'Cosmetic' },
];

const encoder = new TextEncoder();

/** The UTF-8 size of a text: the unit the limits are in. */
export function byteLength(text: string): number {
  return encoder.encode(text).length;
}

/** A reference to an earlier report, as the service issues it: `ovr_` and its id. Empty is allowed. */
export function validReference(text: string): boolean {
  return text === '' || /^ovr_[A-Za-z0-9_-]{4,80}$/.test(text);
}

export function validEmail(text: string): boolean {
  return text === '' || /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(text);
}

/** What is missing before a report can be sent or saved: the description is required, and each text has its limit. */
export function missing(form: Pick<Form, 'description'> & Partial<Pick<Form, 'steps'>>, extra?: Pick<Support, 'expected' | 'email' | 'priorReport'>): string | undefined {
  if (form.description.trim() === '') {
    return 'Describe the problem first.';
  }

  if (byteLength(form.description) > LIMITS.description) {
    return 'The description is longer than 8 KiB.';
  }

  if (byteLength(form.steps ?? '') > LIMITS.steps) {
    return 'The steps are longer than 4 KiB.';
  }

  if (extra === undefined) {
    return undefined;
  }

  if (byteLength(extra.expected) > LIMITS.expected) {
    return 'The expected result is longer than 4 KiB.';
  }

  if (!validEmail(extra.email.trim())) {
    return 'The reply e-mail is not an address.';
  }

  if (!validReference(extra.priorReport.trim())) {
    return 'The earlier report reference starts with ovr_.';
  }

  return undefined;
}

/** Adds a text to hide, trimmed; nothing for an empty text or one already hidden (ignoring case). */
export function withLiteral(list: readonly string[], text: string): readonly string[] {
  const next = text.trim();
  if (next === '' || list.some((known) => known.toLowerCase() === next.toLowerCase())) {
    return list;
  }

  return [...list, next];
}
