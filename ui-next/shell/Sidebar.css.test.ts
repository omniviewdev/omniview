import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const css = await readFile(path.join(import.meta.dirname, 'Sidebar.module.css'), 'utf8');

describe("the sidebar's stylesheet", () => {
  // A terminal pane's sash writes `data-resizing="x"` on the window too.
  it("takes only the cursor from the window's drag attribute, and lights the separator for its own drag", () => {
    const shared = [
      ...css.matchAll(
        /:global\(\[data-shell-part='window'\]\[data-resizing='x'\]\)[^{]*\{([^}]*)\}/g,
      ),
    ];
    expect(shared.map((rule) => rule[1]?.trim())).toEqual(['cursor: col-resize;']);
    expect(css).toContain('.handle[data-dragging]::after {');
  });
});
