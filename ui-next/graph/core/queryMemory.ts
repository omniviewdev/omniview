import type { PageMemory } from '../../page';
import { fitsUtf8, isPlainObject } from '../../shell/core/tabs/json';
import { ensurePageStateLineage, pageStateLineage, type PageStateLineage } from '../../shell/core/tabs/resolve';
import { LIMITS } from '../../shell/core/tabs/types';
import { normalised } from './diagnostic';
import { bindingsOf, PARAMETER_BYTES, type Drafts, type Parameter } from './parameters';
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

/** Bound even an unfinished draft. Extra whitespace and escapes can make a valid draft longer than its wire value. */
function bounded(statement: string, parameters: readonly Parameter[], params: Drafts): Draft {
  if (!fitsUtf8(normalised(statement), STATEMENT_BYTES)) {
    return { statement: '', params: {} };
  }

  let remaining = PARAMETER_BYTES;
  for (const value of Object.values(params)) {
    remaining -= value.length;
    if (remaining < 0) {
      const bindings = bindingsOf(statement, params, parameters);
      const compact = bindings.ok && bindings.params !== undefined ? Object.entries(bindings.params).map(([name, json]) => [name, JSON.stringify(json)]) : [];
      return { statement, params: Object.fromEntries(compact) as Drafts };
    }
  }

  return { statement, params };
}

export function writeQuery(memory: PageMemory, state: Readonly<Record<string, unknown>>, statement: string, parameters: readonly Parameter[], params: Drafts): void {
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
    overflow.set(ensurePageStateLineage(saved), bounded(statement, parameters, params));
  }
}
