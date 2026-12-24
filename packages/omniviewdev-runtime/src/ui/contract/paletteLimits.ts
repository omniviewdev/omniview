// What a palette declaration may hold, and what a provider's answer may hold: one table, read by admission when a bundle loads and by the host when a provider answers.

/**
 * The bounds of the palette contract, in characters unless said otherwise. The declaration's (providers, ids, section) are read by `admit.ts` when a bundle loads; the rest by `admitRow` when a provider answers.
 * `matchRows` is how many rows are read from one `match` answer (a set larger than that is a `search` provider: the palette says it was cut), and `scanRows` how many of a `search` answer are looked at in all,
 * whatever it holds: the palette keeps 20 rows of an answer (the model's bound) and looking at five times that many leaves room for a few that are not valid.
 */
export const PALETTE_LIMITS = Object.freeze({
  providers: 4,
  providerId: 64,
  section: 40,
  commandId: 64,
  id: 256,
  label: 120,
  secondary: 160,
  keywords: 200,
  connection: 256,
  params: 8,
  paramName: 64,
  paramValue: 256,
  arg: 1024,
  message: 160,
  matchRows: 1000,
  scanRows: 100,
  /** The rows the palette keeps of one `search` answer: the model's own bound (`LIMITS.rowsPerProvider`), which a test holds this equal to. */
  answerRows: 20,
});
