import assert from 'node:assert/strict';
import { chromium, webkit } from 'playwright';
import { renderThemeRule } from '../src/theme/renderThemeRule.ts';

// Compare actual element paint to the translucent theme's audited paint in opaque mode.
const fills = [['content', { colour: 'bg-island', opacity: 'content' }]];
for (const engine of [chromium, webkit]) {
  const browser = await engine.launch();
  try {
    const page = await browser.newPage();
    for (const [alpha, expected] of [['00', 'rgb(0, 0, 0)'], ['80', 'rgb(128, 128, 128)']]) {
      for (const forceOpaque of [true, false]) {
        const theme = { id: 'plugin:probe/test/night', scheme: 'dark', colors: { 'bg-window': '#000000', 'bg-island': `#FFFFFF${alpha}` } };
        const css = renderThemeRule(theme, [], fills, '--ov-', false, forceOpaque);
        await page.setContent(`<html data-ov-theme="${theme.id}" data-ov-material="opaque"><style>@layer ov.tokens {${css}} main{background:var(--ov-surface-content)}</style><main></main></html>`);
        assert.equal(await page.locator('main').evaluate(el => getComputedStyle(el).backgroundColor), expected);
        assert.equal(await page.locator('html').getAttribute('style'), null);
      }
    }
    console.log(`${engine.name()}: opaque and forced-opaque theme surface paint passed`);
  } finally {
    await browser.close();
  }
}
