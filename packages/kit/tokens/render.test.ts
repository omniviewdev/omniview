import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import postcss from 'postcss';
import { describe, expect, it } from 'vitest';
import { DURATIONS, EASINGS, TOKEN_NAMES } from '../src/generated/tokenNames.ts';
import { contrastRatio } from './contrast.ts';
import { COLOR_ROLES, GROUND_TOKENS, SPACING, SURFACE_FILLS } from './manifest.ts';
import { renderThemePalettes, renderTokenNames, renderTokensCss, tokenNames } from './render.ts';
import { DEFAULT_THEME_ID, THEME_DEFINITIONS } from './themes.ts';
import { validateThemeDefinitions } from './validate.ts';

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
      // The theme block, and the block that upgrades its covers where the engine has color-mix().
      expect(
        blocks.map((rule) => rule.parent?.type === 'atrule' && rule.parent.name),
        theme.id,
      ).toEqual(['layer', 'supports']);
      const names = (blocks[0]?.nodes ?? [])
        .filter((node): node is postcss.Declaration => node.type === 'decl')
        .map((decl) => decl.prop);
      const expected = [
        ...COLOR_ROLES,
        ...GROUND_TOKENS,
        'border-rest',
        'surface-backdrop',
        ...Object.keys(SURFACE_FILLS).flatMap((role) => [
          `surface-${role}`,
          `surface-${role}-cover`,
        ]),
      ];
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

  it('derives each material fill from its own theme without changing the solid palette', () => {
    const css = renderTokensCss(THEME_DEFINITIONS, DEFAULT_THEME_ID);
    for (const theme of THEME_DEFINITIONS) {
      const block = css.split(`[data-ov-theme='${theme.id}'] {`)[1]?.split('}')[0];
      for (const [role, { colour, opacity }] of Object.entries(SURFACE_FILLS)) {
        const hex = theme.colors[colour];
        expect(hex, `${theme.id} ${colour}`).toMatch(/^#[a-f0-9]{6}$/i);
        const rgb = [1, 3, 5]
          .map((offset) => Number.parseInt(hex.slice(offset, offset + 2), 16))
          .join(' ');
        expect(block).toContain(`--ov-${colour}: ${hex};`);
        expect(block).toContain(
          `--ov-surface-${role}: rgb(${rgb} / max(var(--_material-floor, 100%), var(--_${opacity}-opacity, 100%)));`,
        );
      }
    }
  });

  it('composites each cover onto the plane under its surface: chrome onto the backdrop, the rest onto chrome', () => {
    const css = renderTokensCss(THEME_DEFINITIONS, DEFAULT_THEME_ID);
    const [, solid, mixed] = css
      .split(`[data-ov-theme='${DEFAULT_THEME_ID}'] {`)
      .map((part) => part.split('}')[0]);
    const block = mixed;
    const island =
      THEME_DEFINITIONS.find(({ id }) => id === DEFAULT_THEME_ID)?.colors['bg-island'] ?? '';
    const rgb = [1, 3, 5]
      .map((offset) => Number.parseInt(island.slice(offset, offset + 2), 16))
      .join(' ');
    expect(block).toContain('--ov-surface-chrome-cover: color-mix(in srgb, rgb(');
    expect(block).toContain(', var(--_cover-backdrop, var(--_opaque-window)));');
    expect(block).toContain(
      `--ov-surface-content-cover: color-mix(in srgb, rgb(${rgb}) max(var(--_material-floor, 100%), var(--_content-opacity, 100%)), var(--ov-surface-chrome-cover));`,
    );
    // Without color-mix() (Safari below 16.2) a mixed cover is invalid and paints nothing, so the default is the solid plane.
    expect(solid).toContain(`--ov-surface-content-cover: rgb(${rgb});`);
    expect(solid).not.toContain('color-mix(');
    expect(css).toMatch(
      /@supports \(color: color-mix\(in srgb, red, blue\)\) \{\s*(?::root,\s*)?\[data-ov-theme=/,
    );
    expect(css).toMatch(
      /\[data-ov-material="in-page"\]\) \{[^}]*--_cover-backdrop: var\(--ov-bg-feedback\);/,
    );
  });

  it('accepts whole percentages only; unselected values, including 100, use the solid default', () => {
    const css = renderTokensCss(THEME_DEFINITIONS, DEFAULT_THEME_ID);
    for (const role of ['chrome', 'content', 'menu', 'sheet']) {
      const matches = [
        ...css.matchAll(
          new RegExp(
            `:root\\[data-ov-${role}-opacity='([^']+)'\\] \\{ --_${role}-opacity: ([^;]+); \\}`,
            'g',
          ),
        ),
      ];
      expect(matches.map((match) => [match[1], match[2]])).toEqual(
        Array.from({ length: 100 }, (_, value) => [String(value), `${value}%`]),
      );
    }
  });

  it('makes the backing and every material fill opaque on system accessibility overrides', () => {
    const stylesheet = postcss.parse(renderTokensCss(THEME_DEFINITIONS, DEFAULT_THEME_ID));
    const overrides = new Map<string, Record<string, string>>();
    stylesheet.walkAtRules('media', (media) => {
      media.walkRules(':root', (rule) => {
        const declarations = Object.fromEntries(
          rule.nodes
            .filter((n): n is postcss.Declaration => n.type === 'decl')
            .map((d) => [d.prop, d.value]),
        );
        for (const query of media.params.split(', ')) {
          overrides.set(query, declarations);
        }
      });
    });
    for (const query of [
      '(forced-colors: active)',
      '(prefers-contrast: more)',
      '(prefers-reduced-transparency: reduce)',
    ]) {
      expect(overrides.get(query), query).toMatchObject({
        '--_material-floor': '100%',
        '--ov-surface-backdrop': 'var(--_opaque-window)',
      });
    }
  });

  it('lets a sticky part clear its cover at rest only on glass and translucent, where no cover equals the surface', () => {
    const at: Record<string, string> = {};
    postcss
      .parse(renderTokensCss(THEME_DEFINITIONS, DEFAULT_THEME_ID))
      .walkDecls('--_cover-at-rest', (decl) => {
        const rule = decl.parent as postcss.Rule;
        const scope = rule.parent;
        at[
          `${scope?.type === 'atrule' && scope.name === 'media' ? `@media ${scope.params} ` : ''}${rule.selector}`
        ] = decl.value;
      });
    expect(at).toEqual({
      ':root:where([data-ov-material="glass"], [data-ov-material="translucent"])': 'transparent',
      '[data-ov-theme^="high-contrast-"]': 'initial',
      '@media (prefers-reduced-transparency: reduce), (prefers-contrast: more), (forced-colors: active) :root':
        'initial',
    });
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
