/*
 * Adapted from omniviewdev/ui `packages/base-ui/src/theme/applyTheme.ts` and the root-preference part of `ThemeProvider.tsx`
 * at 65bbefb. Carried over: the root is flipped by data attributes alone, applied before paint, and restored on cleanup.
 * Not carried over: custom themes written as inline `--ov-*` properties on the root (strategy R6 forbids a custom property
 * written at the root at run time), the owner stack for several providers on one root (one provider per document), and
 * `color-scheme` set as an inline style (each generated theme block sets it).
 */

function writeAttribute(root: HTMLElement, attribute: string, value: string | null): void {
  if (root.getAttribute(attribute) === value) {
    return;
  }

  if (value === null) {
    root.removeAttribute(attribute);
  } else {
    root.setAttribute(attribute, value);
  }
}

/** Set theme attributes before paint and restore their previous values on cleanup. */
export function applyRootAttributes(
  root: HTMLElement,
  values: ReadonlyArray<readonly [string, string | null]>,
): () => void {
  const previous = values.map(([attribute]) => [attribute, root.getAttribute(attribute)] as const);
  for (const [attribute, value] of values) {
    writeAttribute(root, attribute, value);
  }

  return () => {
    for (const [attribute, value] of previous) {
      writeAttribute(root, attribute, value);
    }
  };
}
