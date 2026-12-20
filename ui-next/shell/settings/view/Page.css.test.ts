import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

const css = await readFile(path.join(import.meta.dirname, 'Page.module.css'), 'utf8');

// The page's rows end in one column, and a folded block's rows must join it when the block is opened. Its body is inset on both sides, so the trailing
// inset is what would move them; the label indent stays, because that belongs to the block and not to the column (the geometry of it is proved by
// `ui-next/shell/probes/settings-probe.mjs`, `page.rows.column`, which opens the blocks; this is the same rule where a test can see it without a browser).

const block = (selector: string): string => {
  const start = css.indexOf(`${selector} {`);
  expect(start, `${selector} has a rule`).toBeGreaterThanOrEqual(0);
  return css.slice(start, css.indexOf('}', start));
};

const COLUMN = '[data-settings-part=\'page\'] [data-ov-part=\'body\']:has(> [data-settings-part=\'rows\'])';

describe('the settings page\'s column', () => {
  it('gives a folded block no trailing inset, so its rows end where the page\'s rows end', () => {
    expect(block(COLUMN)).toContain('padding-inline-end: 0;');
  });

  it('keeps the inset on the label side, which is what says the block is nested', () => {
    expect(block(COLUMN)).not.toContain('padding-inline-start');
    expect(block(COLUMN)).not.toContain('padding-inline:');
  });

  it('spares a body that holds other content, which keeps both of its insets', () => {
    expect(css).not.toMatch(/\[data-ov-part='body'\](?!:) \{\s*padding/);
  });
});
