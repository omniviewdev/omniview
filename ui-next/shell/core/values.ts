// A pure leaf with no imports: the model folders' closed import lists allow it (`.oxlintrc.json`).

/** Orders two strings by their UTF-16 code units: the same on every machine, whatever its language. */
export function compareText(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0;
}

/** An object that is not an array: a plain one, one with no prototype, and an instance of a class alike. */
export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

/** The message of an `Error`, and anything else thrown as its own text. */
export function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}
