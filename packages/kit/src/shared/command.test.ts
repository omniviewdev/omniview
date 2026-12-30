// @vitest-environment node
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { declarationsOf } from '../../scripts/cssRules.ts';

// The stylesheet of Button and IconButton, as text: jsdom lays nothing out, so what the stylesheet must say is asserted here and
// what the browser paints from it is probed in WebKit and Chromium (packages/kit/probes).
const css = await readFile(path.join(import.meta.dirname, 'command.module.css'), 'utf8');

describe('the command stylesheet (Button and IconButton)', () => {
  it('has a rule for every variant, tone, size and shape its parts accept; the base is the secondary variant', () => {
    for (const variant of ['primary', 'ghost']) {
      expect(css, variant).toContain(`[data-ov-variant='${variant}']`);
    }

    expect(css).toContain("[data-ov-tone='danger']");
    for (const size of ['compact', 'row']) {
      expect(css, size).toContain(`[data-ov-size='${size}']`);
    }

    expect(css).toContain("[data-ov-shape='icon']");
  });

  it('paints from tokens: the control border, the accent, the error control, the hover and pressed overlays, the disabled roles', () => {
    for (const token of [
      '--ov-border-rest',
      '--ov-accent',
      '--ov-fg-over-accent',
      '--ov-error-fg',
      '--ov-error-control',
      '--ov-hover-row',
      '--ov-hover-toolbar',
      '--ov-pressed',
      '--ov-fg-disabled',
      '--ov-bg-island',
      '--ov-border-disabled',
      '--ov-icon',
      '--ov-icon-disabled',
    ]) {
      expect(css, token).toContain(`var(${token})`);
    }
  });

  it('paints a unavailable command by its aria-disabled attribute, never by opacity, and no hover or pressed paint reaches it', () => {
    expect(css).toContain("[aria-disabled='true']");
    expect(css).not.toMatch(/opacity\s*:/);
    for (const [, selector] of css.matchAll(/([^{}]*:(?:hover|active)[^{}]*)\{/g)) {
      expect(selector, selector).toContain(":not([aria-disabled='true'])");
    }
  });

  it('draws the theme’s focus ring only for the keyboard, outside the box', () => {
    expect(css).toMatch(
      /:focus-visible\s*\{[^}]*outline:\s*2px solid var\(--ov-focus-ring\)[^}]*outline-offset:\s*2px/,
    );
    expect(css).not.toMatch(/:focus\s*\{/);
  });

  it("paints the chevron of a command that opens a menu in the text colour on the filled command and in the disabled icon role on an unavailable one; a neutral command keeps the artwork's own chevron role", () => {
    const chevron = "> svg[data-ov-chevron] path[data-ov-stroke='chevron']";
    expect(declarationsOf(css, `.root:where([data-ov-variant='primary']) ${chevron}`).stroke).toBe(
      'var(--_icon)',
    );
    expect(declarationsOf(css, `.root[aria-disabled='true'] ${chevron}`).stroke).toBe(
      'var(--_icon)',
    );
  });
});
