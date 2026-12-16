import type { PageMemory } from '../../page';
import { fitsUtf8, isPlainObject } from '../../shell/core/tabs/json';
import { ensurePageStateLineage, pageStateLineage, type PageStateLineage } from '../../shell/core/tabs/resolve';
import { LIMITS } from '../../shell/core/tabs/types';
import { normalised } from './diagnostic';
import { keptDrafts, type Drafts } from './parameters';
import { isStrings } from './wire';

export const STATEMENT_BYTES = 16 * 1024;

type Draft = { readonly statement: string; readonly params: Drafts };

// A statement and its parameters each have a full 16 KiB allowance, but the tab's entire JSON state has only one.
// The shell keeps a volatile lineage for exactly the lifetime of a saved view (including reload, Back and reopen).
// No statement, key or value is kept in a route or outlives its entry.
const overflow = new WeakMap<PageStateLineage, Draft>();

export function readQuery(state: Readonly<Record<string, unknown>>): Draft {
  const lineage = pageStateLineage(state);
  const extra = lineage === undefined ? undefined : overflow.get(lineage);
  if (extra !== undefined) {
    return extra;
  }

  const entries: readonly unknown[] = Array.isArray(state.statementParams) ? state.statementParams : [];
  return {
    statement: typeof state.statement === 'string' ? state.statement : '',
    params: entries.every((pair): pair is [string, string] => isStrings(pair) && pair.length === 2) ? Object.fromEntries(entries) : {},
  };
}

export function writeQuery(memory: PageMemory, state: Readonly<Record<string, unknown>>, statement: string, params: Drafts): void {
  // Names are values, not keys of page state: the tab reserves keys such as `constructor`.
  const inline = { ...state, statement, statementParams: Object.entries(params) };
  if (fitsUtf8(JSON.stringify(inline), LIMITS.pageStateBytes)) {
    memory.write(inline);
    return;
  }

  // A change to the draft alone must create a fresh saved view: a history entry may still share the old one.
  const before = memory.read();
  const revision = isPlainObject(before) && typeof before.queryRevision === 'number' ? before.queryRevision + 1 : 1;
  memory.write({ ...state, queryRevision: revision });
  const saved = memory.read();
  if (saved !== before && isPlainObject(saved)) {
    const draft = fitsUtf8(normalised(statement), STATEMENT_BYTES)
      ? { statement, params: keptDrafts(params, inline.statementParams) }
      : { statement: '', params: {} };
    overflow.set(ensurePageStateLineage(saved), draft);
  }
}
