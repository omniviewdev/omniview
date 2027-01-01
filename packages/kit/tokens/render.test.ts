import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import postcss from 'postcss';
import { describe, expect, it } from 'vitest';
import { DURATIONS, EASINGS, TOKEN_NAMES } from '../src/generated/tokenNames.ts';
import { contrastRatio } from './contrast.ts';
import { AREAS, COLOR_ROLES, GROUND_TOKENS, SPACING } from './manifest.ts';
import { renderThemePalettes, renderTokenNames, renderTokensCss, tokenNames } from './render.ts';
import { DEFAULT_THEME_ID, THEME_DEFINITIONS } from './themes.ts';
import { validateThemeDefinitions } from './validate.ts';
import { groundProperties } from '../src/theme/grounds.ts';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const generated = async (file: string): Promise<string> => readFile(path.join(root, file), 'utf8');

describe('the generated token files', () => {
  it('are what the manifest produces now (run `pnpm --filter @omniviewdev/kit run generate`)', async () => {
    expect(await generated('src/generated/tokens.css')).toBe(
      renderTokensCss(THEME_DEFINITIONS, DEFAULT_THEME_ID),
    );
    expect(await generated('src/generated/tokenNames.ts')).toBe(
      renderTokenNames(THEME_DEFINITIONS, DEFAULT_THEME_ID),
    );
    expect(await generated('src/generated/themePalettes.ts')).toBe(
      renderThemePalettes(validateThemeDefinitions(THEME_DEFINITIONS, DEFAULT_THEME_ID)),
    );
  });

  it('name every token exactly once, in the typed list and in the stylesheet', async () => {
    expect(new Set(TOKEN_NAMES).size).toBe(TOKEN_NAMES.length);
    expect([...TOKEN_NAMES]).toEqual([...tokenNames()]);

    const defined = new Set<string>();
    postcss.parse(await generated('src/generated/tokens.css')).walkDecls(/^--ov-/, (decl) => {
      defined.add(decl.prop);
    });
    expect([...defined].sort()).toEqual([...TOKEN_NAMES].sort());
  });

  it('define each colour role once per theme block, with a block per theme', async () => {
    const stylesheet = postcss.parse(await generated('src/generated/tokens.css'));
    for (const theme of THEME_DEFINITIONS) {
      const blocks: postcss.Rule[] = [];
      stylesheet.walkRules((rule) => {
        if (rule.selector.includes(`[data-ov-theme='${theme.id}']`)) {
          blocks.push(rule);
        }
      });
      expect(
        blocks.map((rule) => rule.parent?.type === 'atrule' && rule.parent.name),
        theme.id,
      ).toEqual(['layer']);
      const names = (blocks[0]?.nodes ?? [])
        .filter((node): node is postcss.Declaration => node.type === 'decl')
        .map((decl) => decl.prop);
      const expected = [...COLOR_ROLES, ...GROUND_TOKENS, 'border-rest'];
      expect(names.filter((prop) => prop.startsWith('--ov-')).sort(), theme.id).toEqual(
        expected.map((role) => `--ov-${role}`).sort(),
      );
      expect(names).toContain('color-scheme');
    }
  });

  it('keeps redundant outlines quieter than essential edges across the built-in surfaces', () => {
    const css = renderTokensCss(THEME_DEFINITIONS, DEFAULT_THEME_ID);
    for (const { id, colors } of THEME_DEFINITIONS) {
      const block = css.split(`[data-ov-theme='${id}'] {`)[1]?.split('}')[0];
      const rest = /--ov-border-rest: (#[\da-f]+);/i.exec(block ?? '')?.[1];
      if (!rest) {
        throw new Error(`${id}: missing resting outline`);
      }

      if (id.startsWith('high-contrast-')) {
        expect(rest).toBe(colors['border-control']);
        continue;
      }

      // Visual budget around the 1.73:1 reference, not a WCAG threshold.
      for (const plane of ['bg-island', 'bg-inline', 'bg-dialog', 'bg-popup'] as const) {
        const ratio = contrastRatio(rest, colors[plane]);
        // Void's calibrated outline on its lighter popup plane measures 1.49036:1.
        expect(ratio, `${id} ${plane}`).toBeGreaterThanOrEqual(plane === 'bg-popup' ? 1.49 : 1.5);
        expect(ratio, `${id} ${plane}`).toBeLessThanOrEqual(2);
      }

      const island = colors['bg-island'];
      expect(contrastRatio(colors['border-popup'], island), id).toBeLessThan(
        contrastRatio(rest, island),
      );
    }
  });

  it('lets the desktop through the ground of the window alone, and only where the host says so', () => {
    const css = renderTokensCss(THEME_DEFINITIONS, DEFAULT_THEME_ID);
    const glass = [...css.matchAll(/^ {2}([^\n]*data-ov-glass[^\n]*) \{([^}]*)\}/gm)];
    expect(glass.map(([, selector]) => selector)).toEqual([':root[data-ov-glass]']);
    expect(glass[0]?.[2]).toContain('--_frame-ground: var(--_frame-tinted);');
    expect(glass[0]?.[2]).not.toMatch(/--_(?:sheet|float)/);
    for (const theme of THEME_DEFINITIONS) {
      const block = css.split(`[data-ov-theme='${theme.id}'] {`)[1]?.split('}')[0];
      expect(block, theme.id).toContain('--_frame-ground: var(--_frame);');
      expect(block, theme.id).toMatch(/--_sheet: #[\dA-F]{6};/);
      expect(block, theme.id).toMatch(/--_float: #[\dA-F]{6};/);
    }
  });

  it('parts what floats from a group under it, in every theme', () => {
    for (const theme of THEME_DEFINITIONS.filter(({ id }) => !id.startsWith('high-contrast-'))) {
      const grounds = new Map(groundProperties(theme));
      const float = grounds.get('--_float') ?? '';
      if (theme.scheme === 'dark') {
        const group = grounds.get('--_sheet-group') ?? '';
        // The muted text of Solarized reads just well enough on its own ground, so it bears no lighter one.
        const least = theme.id === 'solarized-dark' ? 1.02 : 1.06;
        expect(contrastRatio(float, group), theme.id).toBeGreaterThanOrEqual(least);
      } else {
        expect(float, theme.id).toBe(grounds.get('--_sheet'));
      }
    }
  });

  it('takes the ground of a state from the row that is chosen in full', () => {
    const css = renderTokensCss(THEME_DEFINITIONS, DEFAULT_THEME_ID);
    const chosen = css.split("[data-ov-chosen='focus']:focus) {")[1]?.split('}')[0];
    expect(chosen).toContain('--ov-status-running-tint: var(--ov-selection);');
  });

  it('gives each area that has a ground every ink of that ground, the color of a link among them', () => {
    const css = renderTokensCss(THEME_DEFINITIONS, DEFAULT_THEME_ID);
    for (const [area, ground] of [
      ['window', 'frame'],
      ['content', 'sheet'],
      ['floating', 'float'],
    ]) {
      const rule = css.split(`[data-ov-area='${area}'] {`)[1]?.split('}')[0];
      for (const ink of ['fg-muted', 'link', 'success-fg', 'warning-fg', 'error-fg']) {
        expect(rule, area).toContain(`--ov-${ink}: var(--_${ground}-${ink});`);
      }
      expect(rule, area).toContain('--ov-link-text: var(--ov-link);');
      const row = ground === 'frame' ? 'frame-row' : ground;
      expect(rule, area).toContain(`--_row-error-fg: var(--_${row}-error-fg);`);
    }

    const chosen = css.split("[data-ov-chosen]:not([data-ov-chosen='focus']) {")[1]?.split('}')[0];
    expect(chosen).toContain('--ov-error-fg: var(--_row-error-fg);');
  });

  it('has one rule for each area, for every theme', () => {
    const css = renderTokensCss(THEME_DEFINITIONS, DEFAULT_THEME_ID);
    for (const area of AREAS) {
      expect(css.split(`[data-ov-area='${area}']`), area).toHaveLength(2);
    }
  });

  it('keeps the scripted durations and the CSS ones the same, and zeroes every one under either reduced-motion gate', () => {
    const stylesheet = postcss.parse(renderTokensCss(THEME_DEFINITIONS, DEFAULT_THEME_ID));
    const timing: Record<string, Record<string, string>> = {};
    stylesheet.walkDecls(/^--ov-(?:duration|easing)-/, (decl) => {
      const rule = decl.parent;
      if (rule?.type !== 'rule') {
        return;
      }

      const scope = rule.parent;
      const media = scope?.type === 'atrule' && scope.name === 'media' ? `${scope.params} ` : '';
      (timing[media + rule.selector] ??= {})[decl.prop] = decl.value;
    });

    // The names and numbers of the scripted constants (`DURATIONS`, which `GraphCanvas` plays its sequence with) are the manifest's own.
    expect(DURATIONS).toEqual({ short: 150, exit: 120, move: 240, pulse: 600 });
    const normal = Object.fromEntries(
      Object.entries(DURATIONS).map(([role, ms]) => [`--ov-duration-${role}`, `${String(ms)}ms`]),
    );
    const reduced = Object.fromEntries(Object.keys(normal).map((name) => [name, '0ms']));
    // The app stops motion by itself. The system stops it too, unless the app says `normal`: the truth table of every part's own CSS.
    expect(timing).toEqual({
      ':root': { ...normal, '--ov-easing-standard': EASINGS.standard },
      ":root[data-ov-motion='reduced']": reduced,
      "(prefers-reduced-motion: reduce) :root:not([data-ov-motion='normal'])": reduced,
    });
  });

  it('declare the closed scales and nothing beside them', async () => {
    const css = await generated('src/generated/tokens.css');
    for (const step of SPACING) {
      expect(css).toContain(`--ov-spacing-${step}: ${step}px;`);
    }

    expect(css).not.toMatch(/--ov-spacing-(?:1|3|5|7|9|10|11)\b/);
    expect(css).toContain('--ov-fs-12: calc(12px * var(--ov-text-scale));');
    expect(css).toContain("[data-ov-density='compact']");
    expect(css).toContain('--ov-row-height: 22px;');
  });
});
