// What the log bench changes in its page's copy of the built kit (vite.config.ts), each place asserted to exist exactly once: a patch that finds none, or two, is a bench that is stale, and says which.

/**
 * The overscan of the model's window: a literal in two places of the built kit, because a list that wraps finds its window through `windowAround` and one of a single row height through `windowOf`.
 * Whitespace after the colons and the commas is optional: Babel, which plugin-react runs over the kit's dist, writes a file over 500 KB without it.
 */
export const OVERSCAN_SITES = [
  {
    name: 'the window of a list of one row height (`computeWindow`)',
    /** `scrollTop: this.effectiveTop(), overscan: 10, step: 4` */
    pattern: /(scrollTop:\s*this\.effectiveTop\(\),\s*overscan:\s*)(\d+)(,\s*step:\s*\d+)/g,
  },
  {
    name: 'the window of a wrapped list (`windowAround`)',
    /** `windowAround(this.view.length, first, Math.max(first, this.wrappedRowAt(top + this.viewport - BOTTOM_EDGE)), 10, 4)` */
    pattern:
      /(windowAround\(this\.view\.length,\s*first,\s*Math\.max\(first,\s*this\.wrappedRowAt\([^()]*\)\),\s*)(\d+)(,\s*\d+\))/g,
  },
] as const;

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

/** The built kit with the overscan of both windows set to `rows`. */
export function patchOverscan(code: string, rows: number): string {
  for (const site of OVERSCAN_SITES) {
    once(code, site.pattern, `the overscan literal of ${site.name}`);
  }

  return OVERSCAN_SITES.reduce(
    (patched, site) => patched.replace(site.pattern, `$1${String(rows)}$3`),
    code,
  );
}

/** The built kit with one call at the head of `attach()` that tells the harness of the model. */
export function patchTap(code: string): string {
  once(code, ATTACH_SITE, "the model's attach()");
  return code.replace(ATTACH_SITE, '$1 globalThis.__benchModel?.(this);$2');
}
