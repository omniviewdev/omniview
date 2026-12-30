import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { expect, it } from 'vitest';
import { declarationsOf } from '../../packages/kit/scripts/cssRules.ts';

// jsdom lays nothing out: that larger text is not cut is read from the rules.
it.each([
  ['panel/terminal/TerminalBody.module.css', '.row'],
  ['frame/TabRow.module.css', '.row'],
  ['frame/Switcher.module.css', '.cell'],
  ['plugins-page/Row.module.css', '.row'],
  [
    '../../packages/kit/src/components/LogView/LogView.module.css',
    '.root[data-ov-one-row] .filters',
  ],
])('lets the two lines of %s make the bar higher', async (sheet, selector) => {
  const bar = declarationsOf(
    await readFile(path.join(import.meta.dirname, sheet), 'utf8'),
    selector,
  );
  expect(bar['min-block-size'] ?? bar['min-height']).toBeDefined();
  expect([undefined, 'auto']).toContain(bar['block-size'] ?? bar.height);
  expect(bar.flex ?? 'none').toBe('none');
});
