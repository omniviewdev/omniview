// The selection of a paged picker, as a value with a few operations on it. The picker edits a draft of the caller's selection, and it reads a row's tick from the draft with no help from the
// catalog: a rule is read here with the matcher the catalog's own search uses (LOGS-MS 3.3: the text is a case-insensitive substring of the label, the id and the values; OR inside a filter,
// AND across filters; a row without the key fails a positive filter and passes a negated one), so the tick answers at once, for a rule the user has just added too.
import type {
  PagedPickerFilter,
  PagedPickerRow,
  PagedPickerRule,
  PagedPickerSelection,
} from './types';

/** A selection with nothing in it: it chooses nothing. */
export const NO_SELECTION: PagedPickerSelection = { rules: [], include: [], exclude: [] };

/** The most rows a selection names, in `include` and `exclude` together (LOGS-MS 3.4.11): beyond it the selection is a rule. */
export const NAMED_MAX = 5000;

/** How many rows a selection names: the rows it includes and the rows it leaves out. A rule names none. */
export function namedCount(selection: PagedPickerSelection): number {
  return selection.include.length + selection.exclude.length;
}

/** Whether a rule covers a row: every part of the rule that is set must match. */
export function matchesRule(rule: PagedPickerRule, row: PagedPickerRow): boolean {
  if (rule.defaultsOnly === true && row.default !== true) {
    return false;
  }

  const text = rule.text?.trim().toLowerCase() ?? '';
  // The text a search of text reads in a row: its label, its id and what it holds for each dimension. The keys of the values are no text of the row.
  if (
    text !== '' &&
    ![row.label, row.id, ...Object.values(row.values ?? {})].join('\n').toLowerCase().includes(text)
  ) {
    return false;
  }

  return (rule.where ?? []).every((filter) => {
    const value = row.values?.[filter.key];
    const has = value !== undefined && filter.values.includes(value);
    return filter.not === true ? !has : has;
  });
}

type Names = { readonly include: ReadonlySet<string>; readonly exclude: ReadonlySet<string> };

/** The names of a selection as sets, made once for a selection: a render asks about every row it draws. */
const names = new WeakMap<PagedPickerSelection, Names>();

function namesOf(selection: PagedPickerSelection): Names {
  let known = names.get(selection);
  if (known === undefined) {
    known = { include: new Set(selection.include), exclude: new Set(selection.exclude) };
    names.set(selection, known);
  }

  return known;
}

function covers(selection: PagedPickerSelection, row: PagedPickerRow): boolean {
  return selection.rules.some((rule) => matchesRule(rule, row));
}

/**
 * Does this row match this selection: not when the selection leaves the row out, whatever else it says, and else when it names the row or a rule covers it. It is the matcher the picker ticks its rows with, and a caller
 * can use it to say what a draft selects among the rows it holds (the rows the picker has loaded; it knows no row it is not given).
 *
 * It is the catalog's matcher (LOGS-MS 3.3) and agrees with a server's for text a person typed in the picker. It can differ from a server matcher for a rule the picker did not write:
 * - It trims the text of a rule before it compares (`' web '` is `'web'`); a matcher that does not trim reads the spaces as part of the text. The picker trims what it writes, so its own rules are the same for both.
 * - It folds the case of the label, the id and the values with the language's own mapping of whole texts (`toLowerCase`), where a server may lower one character at a time; they differ for a few letters, such as the
 *   dotted capital I of Turkish, which the language lowers to an "i" and a combining dot.
 * - It joins the label, the id and the values with a newline to search them as one text, where a server may use another separator; text a person types has no newline, so it never matches across two of them.
 */
export function selectionMatchesRow(selection: PagedPickerSelection, row: PagedPickerRow): boolean {
  const { include, exclude } = namesOf(selection);
  return !exclude.has(row.id) && (include.has(row.id) || covers(selection, row));
}

/**
 * The selection with a row ticked or left. A row a rule covers is left by excluding it, and ticked again by forgetting the exclusion: the rule selects it, and nothing is named. A row no rule covers is
 * ticked by naming it and left by forgetting the name. A name is a pin and means more than a rule, so a row that is named and covered keeps its name when it is left, with the exclusion beside it (the exclusion wins
 * while it stands), and ticking it again takes the exclusion out and finds the pin where it was. The same selection comes back when the row is as asked.
 */
export function setChecked(
  selection: PagedPickerSelection,
  row: PagedPickerRow,
  checked: boolean,
): PagedPickerSelection {
  const covered = covers(selection, row);
  let { include, exclude } = selection;
  if (checked) {
    if (exclude.includes(row.id)) {
      exclude = exclude.filter((id) => id !== row.id);
    }

    if (!covered && !include.includes(row.id)) {
      include = [...include, row.id];
    }
  } else if (covered) {
    if (!exclude.includes(row.id)) {
      exclude = [...exclude, row.id];
    }
  } else if (include.includes(row.id)) {
    include = include.filter((id) => id !== row.id);
  }

  return include === selection.include && exclude === selection.exclude
    ? selection
    : { rules: selection.rules, include, exclude };
}

/** The rule a search is: its text, trimmed, and its filters, and nothing it does not say. A search that says nothing covers every row. */
export function ruleOfQuery(text: string, where: readonly PagedPickerFilter[]): PagedPickerRule {
  const trimmed = text.trim();
  return { ...(trimmed === '' ? {} : { text: trimmed }), ...(where.length === 0 ? {} : { where }) };
}

/** A rule as text that two rules that say the same thing have in common: the order of the filters and of their values is no difference, and nor is an absent flag. */
function ruleKey(rule: PagedPickerRule): string {
  const where = (rule.where ?? [])
    .map((filter) => JSON.stringify([filter.key, filter.not === true, [...filter.values].sort()]))
    .sort();
  return JSON.stringify([rule.defaultsOnly === true, rule.text?.trim() ?? '', where]);
}

/** The selection with the rule of a search added, once: a search that is a rule of the selection already adds nothing. The rows the user named or left out stay as they were. */
export function selectAllMatching(
  selection: PagedPickerSelection,
  text: string,
  where: readonly PagedPickerFilter[],
): PagedPickerSelection {
  const rule = ruleOfQuery(text, where);
  const key = ruleKey(rule);
  return selection.rules.some((existing) => ruleKey(existing) === key)
    ? selection
    : { ...selection, rules: [...selection.rules, rule] };
}

/** The selection with every one of these rows ticked: a row that was left out is taken back, and a row no rule covers is named, in the order given. The same selection comes back when every row is ticked already. */
export function selectRows(
  selection: PagedPickerSelection,
  rows: readonly PagedPickerRow[],
): PagedPickerSelection {
  const { include, exclude } = namesOf(selection);
  const named = new Set<string>();
  const taken = new Set<string>();
  for (const row of rows) {
    if (selectionMatchesRow(selection, row)) {
      continue;
    }

    if (exclude.has(row.id)) {
      taken.add(row.id);
    }

    if (!include.has(row.id) && !covers(selection, row)) {
      named.add(row.id);
    }
  }

  if (named.size === 0 && taken.size === 0) {
    return selection;
  }

  return {
    rules: selection.rules,
    include: named.size === 0 ? selection.include : [...selection.include, ...named],
    exclude:
      taken.size === 0 ? selection.exclude : selection.exclude.filter((id) => !taken.has(id)),
  };
}

function sameSet(a: readonly string[], b: readonly string[]): boolean {
  const left = new Set(a);
  const right = new Set(b);
  return left.size === right.size && [...left].every((id) => right.has(id));
}

/** Whether two selections choose the same rows by the same words: rules, names and exclusions are compared as sets. */
export function sameSelection(a: PagedPickerSelection, b: PagedPickerSelection): boolean {
  if (a === b) {
    return true;
  }

  const keys = (selection: PagedPickerSelection) =>
    [...new Set(selection.rules.map(ruleKey))].sort();
  const left = keys(a);
  const right = keys(b);
  return (
    left.length === right.length &&
    left.every((key, index) => key === right[index]) &&
    sameSet(a.include, b.include) &&
    sameSet(a.exclude, b.exclude)
  );
}
