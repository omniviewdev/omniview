import type { PageMemory } from '../../page';
import { fitsUtf8, isPlainObject } from '../../shell/core/tabs/json';
import {
  ensurePageStateLineage,
  pageStateLineage,
  type PageStateLineage,
} from '../../shell/core/tabs/resolve';
import { LIMITS } from '../../shell/core/tabs/types';
import { normalised } from './diagnostic';
import { keptDrafts, type Drafts } from './parameters';
import { isStrings } from './wire';
import { isRecord } from '../../shell/core/values';

export const STATEMENT_BYTES = 16 * 1024;

/** The most statement tabs a Graph tab holds. */
export const MOST_TABS = 12;

/** What a statement tab keeps with the Graph tab: its text and the drafts of its parameters. What the statement answered is never part of it: it lives in the page and is gone with it. */
export type Draft = { readonly id: string; readonly statement: string; readonly params: Drafts };

type Held = { readonly tabs: readonly Draft[]; readonly active: string };

// A statement and its parameters each have a full 16 KiB allowance, but the tab's entire JSON state has only one.
// The shell keeps a volatile lineage for exactly the lifetime of a saved view (including reload, Back and reopen).
// The tabs that do not fit the state are kept by that lineage: no statement, key or value is kept in a route or outlives its entry.
const overflow = new WeakMap<PageStateLineage, Held>();

const encoded = (tabs: readonly Draft[]) =>
  tabs.map(({ id, statement, params }) => ({ id, statement, params: Object.entries(params) }));

function draftOf(value: unknown): Draft | undefined {
  if (
    !isRecord(value) ||
    typeof value.id !== 'string' ||
    typeof value.statement !== 'string' ||
    !Array.isArray(value.params)
  ) {
    return undefined;
  }

  const entries: readonly unknown[] = value.params;
  // Names are values, not keys of page state: the tab reserves keys such as `constructor`.
  return entries.every((pair): pair is [string, string] => isStrings(pair) && pair.length === 2)
    ? { id: value.id, statement: value.statement, params: Object.fromEntries(entries) }
    : undefined;
}

function heldOf(tabs: readonly Draft[], active: unknown): Held {
  const seen = new Set<string>();
  const own = tabs.filter(({ id }) => !seen.has(id) && seen.add(id)).slice(0, MOST_TABS);
  const first = own[0];
  if (first === undefined) {
    return { tabs: [{ id: '1', statement: '', params: {} }], active: '1' };
  }

  return { tabs: own, active: own.some(({ id }) => id === active) ? String(active) : first.id };
}

/** The tabs and the one that was open, as the memory holds them: what the lineage keeps when it keeps them, else what the state holds. */
export function readQuery(state: Readonly<Record<string, unknown>>): Held {
  const lineage = pageStateLineage(state);
  const extra = lineage === undefined ? undefined : overflow.get(lineage);
  if (extra !== undefined) {
    return extra;
  }

  const listed: readonly unknown[] = Array.isArray(state.statementTabs) ? state.statementTabs : [];
  return heldOf(
    listed.flatMap((value) => draftOf(value) ?? []),
    state.statementTab,
  );
}

export function writeQuery(
  memory: PageMemory,
  state: Readonly<Record<string, unknown>>,
  tabs: readonly Draft[],
  active: string,
): void {
  const inline = { ...state, statementTabs: encoded(tabs), statementTab: active };
  if (fitsUtf8(JSON.stringify(inline), LIMITS.pageStateBytes)) {
    memory.write(inline);
    return;
  }

  // A change to the drafts alone must create a fresh saved view: a history entry may still share the old one. The state holds the first tabs that fit, so that what it holds is the same with or without its lineage.
  const before = memory.read();
  const revision =
    isPlainObject(before) && typeof before.queryRevision === 'number'
      ? before.queryRevision + 1
      : 1;
  const base = { ...state, statementTab: active, queryRevision: revision };
  const inlined: Draft[] = [];
  for (const tab of tabs) {
    if (
      !fitsUtf8(
        JSON.stringify({ ...base, statementTabs: encoded([...inlined, tab]) }),
        LIMITS.pageStateBytes,
      )
    ) {
      break;
    }

    inlined.push(tab);
  }

  memory.write({ ...base, statementTabs: encoded(inlined) });
  const saved = memory.read();
  if (saved !== before && isPlainObject(saved)) {
    const kept = tabs.map((tab): Draft =>
      fitsUtf8(normalised(tab.statement), STATEMENT_BYTES)
        ? { ...tab, params: keptDrafts(tab.params, Object.entries(tab.params)) }
        : { ...tab, statement: '', params: {} },
    );
    overflow.set(ensurePageStateLineage(saved), heldOf(kept, active));
  }
}
