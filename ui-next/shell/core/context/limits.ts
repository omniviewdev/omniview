/**
 * The bounds of the page context record. They are applied where data enters (the store's `set` and the deriver), so what is held is already within them; the whole record is then measured against `bytes`.
 * A bound that cuts a list (crumbs, selection subjects, scope values) keeps its first members. A bound that would change what an identifier or a scope's text says does not cut it: the identifier's record, or the scope entry, is refused.
 */
export const PAGE_CONTEXT_LIMITS = Object.freeze({
  /** The record as UTF-8 of its JSON. */
  bytes: 8192,
  /** The page's title, in UTF-16 units. */
  title: 120,
  crumbs: 8,
  /** One crumb, in UTF-16 units. */
  crumb: 80,
  /** A subject's label, in UTF-16 units. */
  label: 120,
  /** A scope's dimension and each of its values, in UTF-16 units: the most the host allows for a scope value. Longer is not held, and says so (`omitted`). */
  scopeText: 253,
  /** Selection subjects held; the count is held whole. */
  subjects: 20,
  /** Scope dimensions: a page scoped in more has no record. */
  dimensions: 2,
  /** Values of one scope dimension that are held; the rest are counted. */
  values: 16,
  /** An identifier (plugin, contribution, connection), in UTF-16 units. Cutting one would name another, so a longer one has no record. */
  identifier: 512,
});
