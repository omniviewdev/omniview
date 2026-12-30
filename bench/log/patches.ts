// What the log bench changes in its page's copy of the built kit (vite.config.ts), each place asserted to exist exactly once: a patch that finds none, or two, is a bench that is stale, and says which.

/**
 * The overscan of the window of a list of one row height: a literal of the built kit. A list that wraps counts its overscan in px and keeps the kit's own.
 * Whitespace after the colons and the commas is optional: Babel, which plugin-react runs over the kit's dist, writes a file over 500 KB without it.
 * `scrollTop: this.effectiveTop(), overscan: 10, step: 4`
 */
export const OVERSCAN_SITE =
  /(scrollTop:\s*this\.effectiveTop\(\),\s*overscan:\s*)(\d+)(,\s*step:\s*\d+)/g;

/** The head of the model's `attach()` in the built kit: `attach() { if (this.unsubscribe !== void 0) return;`. Every space is optional for the reason above. */
export const ATTACH_SITE =
  /(\battach\(\)\s*\{)(\s*if\s*\(this\.unsubscribe\s*!==\s*(?:void 0|undefined)\)\s*return\s*;)/g;

function once(code: string, pattern: RegExp, what: string): void {
  const found = [...code.matchAll(pattern)].length;
  if (found !== 1) {
    throw new Error(
      `the built kit must hold ${what} exactly once, found ${String(found)}: the bench patch is stale`,
    );
  }
}

/** The built kit with the overscan of the list of one row height set to `rows`. */
export function patchOverscan(code: string, rows: number): string {
  once(code, OVERSCAN_SITE, 'the overscan literal of the list of one row height');
  return code.replace(OVERSCAN_SITE, `$1${String(rows)}$3`);
}

/** The built kit with one call at the head of `attach()` that tells the harness of the model. */
export function patchTap(code: string): string {
  once(code, ATTACH_SITE, "the model's attach()");
  return code.replace(ATTACH_SITE, '$1 globalThis.__benchModel?.(this);$2');
}
