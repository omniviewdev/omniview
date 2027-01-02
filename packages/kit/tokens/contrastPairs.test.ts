// @vitest-environment node
import { readdir, readFile } from 'node:fs/promises';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../scripts/cssRules.ts';
import { DATA_COLORS } from '../src/theme/dataColor.ts';
import { checkContrast } from './contrast.ts';
import { contrastPairs } from './contrastPairs.ts';
import { COLOR_ROLES, SURFACE_FILLS, TOKEN_PREFIX, type ColorRole } from './manifest.ts';

const components = new URL('../src/components/', import.meta.url);
const componentCss = async (path: string) => readFile(new URL(path, components), 'utf8');
const varName = (value?: string) => /^var\((--[a-z0-9_-]+)\)$/.exec(value ?? '')?.[1];

function roleOf(
  value: string | undefined,
  locals?: Readonly<Record<string, string>>,
): string | undefined {
  const name = varName(value);
  const role = name?.startsWith('--_') ? varName(locals?.[name]) : name;
  return role?.startsWith(TOKEN_PREFIX) ? role.slice(TOKEN_PREFIX.length) : undefined;
}

function expectRatio(
  foreground: string | undefined,
  background: string | undefined,
  context: string,
) {
  expect(contrastPairs, context).toContainEqual(
    expect.objectContaining({ foreground, background, kind: 'ratio' }),
  );
}

// A deliberately flat palette makes each covered paint unreadable regardless of its backing layers.
const flatPalette = Object.fromEntries(COLOR_ROLES.map((role) => [role, '#444444'])) as Record<
  ColorRole,
  string
>;
const dark = { colors: flatPalette, scheme: 'dark' } as const;
const normalFindings = checkContrast(dark, contrastPairs);
const highFindings = checkContrast({ ...dark, contrast: 'high' }, contrastPairs);

describe('contrast pair coverage', () => {
  it.each([
    ['body text', 'fg', 'bg-dialog', 'error', 4.5, 'error', 7],
    ['editor text', 'fg-editor', 'bg-editor', 'error', 4.5, 'error', 7],
    ['secondary text', 'fg-secondary', 'bg-window', 'warning', 4.5, 'error', 7],
    ['disabled text', 'fg-disabled', 'bg-inline', 'info', null, 'warning', 4.5],
    ['accent text', 'fg-over-accent', 'accent', 'error', 4.5, 'error', 7],
    ['data text', 'fg-on-data', 'data-purple', 'error', 4.5, 'error', 7],
    ['rail icon', 'fg-over-accent', 'accent', 'error', 3, 'error', 4.5],
    ['pinned icon', 'icon-active', 'selection-inactive', 'error', 3, 'error', 4.5],
    ['control edge', 'border-control', 'bg-inline', 'error', 3, 'error', 4.5],
    ['selection text', 'fg', 'selection-inactive', 'warning', 4.5, 'error', 7],
    ['severity', 'error-fg', 'error-bg', 'error', 3, 'error', 4.5],
    ['status glyph', 'status-info', 'status-info-tint', 'error', 3, 'error', 4.5],
    ['terminal text', 'terminal-fg', 'terminal-bg', 'warning', 4.5, 'error', 7],
    ['terminal ANSI', 'ansi-red', 'terminal-bg', 'warning', 3, 'error', 4.5],
    ['syntax', 'syntax-comment', 'bg-editor', 'warning', 4.5, 'error', 7],
    ['categorical distance', 'data-purple', 'data-cyan', 'warning', 15, 'warning', 20],
    ['status distance', 'status-healthy', 'status-running', 'warning', 10, 'warning', 10],
  ] as const)(
    'reports %s under its own normal and high policies',
    (_label, foreground, background, normalLevel, normalMin, highLevel, highMin) => {
      expect(normalFindings).toContainEqual(
        expect.objectContaining({ foreground, background, level: normalLevel, min: normalMin }),
      );
      expect(highFindings).toContainEqual(
        expect.objectContaining({ foreground, background, level: highLevel, min: highMin }),
      );
    },
  );

  it("audits the paints of the severity scale as advisory: debug's glyph and the solid fill of fatal on a plain surface, and the two quiet steps against the three status inks they share", () => {
    for (const [foreground, background] of [
      ['data-cyan', 'bg-island'],
      ['error-control', 'bg-island'],
    ] as const) {
      expect(normalFindings).toContainEqual(
        expect.objectContaining({
          foreground,
          background,
          kind: 'ratio',
          level: 'warning',
          min: 3,
        }),
      );
      expect(highFindings).toContainEqual(
        expect.objectContaining({
          foreground,
          background,
          kind: 'ratio',
          level: 'warning',
          min: 4.5,
        }),
      );
    }

    for (const quiet of ['fg-secondary', 'data-cyan'] as const) {
      for (const loud of ['status-info', 'status-attention', 'status-error'] as const) {
        expect(normalFindings, `${quiet} vs ${loud}`).toContainEqual(
          expect.objectContaining({
            foreground: quiet,
            background: loud,
            kind: 'distance',
            level: 'warning',
            min: 10,
          }),
        );
      }
    }

    // Trace and debug are told apart by glyph and container, not by a distance their inks do not have for a reader who sees no red or green.
    expect(
      normalFindings.some(
        ({ foreground, background }) => foreground === 'fg-secondary' && background === 'data-cyan',
      ),
    ).toBe(false);
  });

  it('limits informational exemptions to inactive controls in normal contrast', () => {
    const inactive = ['bg-inline', 'bg-island', 'bg-popup'];
    const ids = (findings: typeof normalFindings) =>
      findings.map((f) => `${f.foreground}/${f.background}`).sort();
    const exempt = normalFindings.filter((f) => f.level === 'info');
    expect(ids(exempt)).toEqual(inactive.map((surface) => `fg-disabled/${surface}`));
    expect(highFindings.filter((f) => f.level === 'info')).toEqual([]);
    expect(
      ids(
        highFindings.filter(
          (f) => f.foreground === 'fg-disabled' && f.level === 'warning' && f.min === 4.5,
        ),
      ),
    ).toEqual(ids(exempt));
  });

  it('measures the fill edge in normal mode and both sides of the visible stroke in high contrast', () => {
    expect(normalFindings).toContainEqual(
      expect.objectContaining({
        foreground: 'selection-active',
        background: 'bg-island',
        min: 1.5,
      }),
    );
    expect(highFindings).toContainEqual(
      expect.objectContaining({ foreground: 'border-control', background: 'bg-island', min: 4.5 }),
    );
    expect(highFindings).toContainEqual(
      expect.objectContaining({
        foreground: 'border-control',
        background: 'selection-active',
        min: 3,
      }),
    );
    expect(
      normalFindings.some(
        (f) => f.foreground === 'border-control' && f.background === 'selection-active',
      ),
    ).toBe(false);
  });

  it.each(['bg-island', 'bg-popup', 'bg-dialog', 'bg-editor'] as const)(
    'audits the translucent selection stripe on the fill next to %s',
    (surface) => {
      const colors = {
        ...flatPalette,
        [surface]: '#9B9B9B',
        'selection-active': '#FFFFFF',
        'border-control': '#000000AA',
      };
      const findings = checkContrast({ scheme: 'light', contrast: 'high', colors }, contrastPairs);
      expect(findings).toContainEqual(
        expect.objectContaining({
          id: `selection:border-control/${surface}@bg-window~selection-active>${surface}>bg-window`,
          level: 'error',
          min: 3,
        }),
      );
      expect(
        findings.some(
          (f) => f.id === `selection:border-control/selection-active@${surface}>bg-window`,
        ),
      ).toBe(false);
    },
  );

  it('covers direct, in-scope role paints introduced in kit stylesheets', async () => {
    const surfaces: readonly string[] = [
      'bg-window',
      'bg-island',
      'bg-popup',
      'bg-dialog',
      'bg-editor',
      'bg-inline',
    ];
    const ambientInk: readonly string[] = [
      'fg',
      'fg-editor',
      'fg-muted',
      'fg-secondary',
      'fg-disabled',
      'icon',
    ];
    const generatedFills: Readonly<Partial<Record<string, ColorRole>>> = Object.fromEntries(
      Object.entries(SURFACE_FILLS).map(([name, { colour }]) => [`surface-${name}`, colour]),
    );
    const files = await readdir(components, { recursive: true });
    for (const file of files.filter(
      (name) => name.endsWith('.module.css') && !name.endsWith('.examples.module.css'),
    )) {
      for (const { selector, declarations } of cssRules(await componentCss(file))) {
        const ink = roleOf(declarations.color);
        const rawFill = roleOf(declarations['background-color'] ?? declarations.background);
        if (ink === undefined || rawFill === undefined) {
          continue;
        }

        const fill = generatedFills[rawFill] ?? rawFill;
        if (
          ink === 'fg-on-data' ||
          ink === 'icon-active' ||
          (ink === 'fg-over-accent' && fill === 'accent') ||
          (ambientInk.includes(ink) && surfaces.includes(fill)) ||
          (ink === 'fg' &&
            (fill.startsWith('selection-') ||
              fill === 'bg-feedback' ||
              fill === 'error-bg' ||
              fill === 'warning-bg'))
        ) {
          expectRatio(ink, fill, `${file} ${selector}`);
        }
      }
    }
  });

  it("covers the inks of a log line's text, in its row and in its details, which give way to the row's own on a filled row", async () => {
    const rules = cssRules(await componentCss('LogView/LogView.module.css'));
    const inks = rules.filter(
      ({ selector, declarations }) =>
        /^:is\(\.text, .+\) \[data-ov-syntax='[a-z]+'\]$/u.test(selector) &&
        declarations.color !== undefined,
    );
    expect(inks).toHaveLength(7);
    for (const { selector, declarations } of inks) {
      expectRatio(roleOf(declarations.color), 'bg-island', selector);
      expectRatio(roleOf(declarations.color), 'hover-row', selector);
    }

    const filled = rules.findIndex(
      ({ selector, declarations }) =>
        selector.includes("[aria-selected='true']") &&
        selector.includes("[data-ov-level='fatal']") &&
        selector.endsWith('.text [data-ov-syntax]') &&
        declarations.color === 'inherit',
    );
    expect(filled).toBeGreaterThan(rules.indexOf(inks.at(-1)!));
    for (const fill of ['selection-active', 'selection-inactive', 'error-bg', 'warning-bg']) {
      expectRatio('fg', fill, fill);
    }
  });

  it('covers the private paint aliases for actual button, avatar, meter and status fills', async () => {
    const command = await readFile(
      new URL('../src/shared/command.module.css', import.meta.url),
      'utf8',
    );
    const commandFace = declarationsOf(command, '.root');
    for (const { selector, declarations } of cssRules(command)) {
      if (declarations['--_fg'] !== 'var(--ov-fg-over-accent)') {
        continue;
      }

      expectRatio(
        roleOf(commandFace.color, declarations),
        roleOf(commandFace['background-color'], declarations),
        selector,
      );
    }

    const avatar = await componentCss('Avatar/Avatar.module.css');
    const box = declarationsOf(avatar, '.box');
    for (const { selector, declarations } of cssRules(avatar)) {
      if (declarations['--_fill'] !== undefined) {
        expectRatio(roleOf(box.color), roleOf(box['background-color'], declarations), selector);
      }
    }

    const meter = await componentCss('Meter/Meter.module.css');
    const part = declarationsOf(meter, '.part');
    const toned = declarationsOf(meter, '.part[data-ov-tone]');
    const track = roleOf(declarationsOf(meter, '.rail')['background-color']);
    const accentLabel = declarationsOf(
      meter,
      ".part:not([data-ov-tone]):not([data-ov-hatch='true']) > .text",
    );
    const labelLayers =
      /^linear-gradient\((var\(--[a-z0-9_-]+\)), \1\), linear-gradient\((var\(--[a-z0-9_-]+\)), \2\)$/u.exec(
        accentLabel['background-image'] ?? '',
      );
    expect(labelLayers?.[1], 'the untoned label uses the same fill as its part').toBe(
      part['background-color'],
    );
    const accentBackdrop = [roleOf(labelLayers?.[2]), roleOf(accentLabel['background-color'])];
    for (const { selector, declarations } of cssRules(meter)) {
      if (declarations['--_fill'] === undefined) {
        continue;
      }

      const untoned = selector === '.part';
      const paint = untoned ? part : { ...part, ...toned, ...declarations };
      expect(contrastPairs, selector).toContainEqual(
        expect.objectContaining({
          foreground: roleOf(part.color, paint),
          background: roleOf(part['background-color'], paint),
          backdrop: untoned ? accentBackdrop : [track, 'bg-island', 'bg-window'],
          kind: 'ratio',
        }),
      );
    }

    const status = await componentCss('Status/StatusGlyph.module.css');
    const badge = declarationsOf(status, '.paint.tinted');
    const priorInks: string[] = [];
    for (const { selector, declarations } of cssRules(status)) {
      const ink = roleOf(declarations['--_status-role-ink']);
      if (ink === undefined) {
        continue;
      }

      expectRatio(ink, roleOf(badge['background-color'], declarations), selector);
      expectRatio(ink, 'bg-island', selector);
      for (const prior of priorInks) {
        expect(
          normalFindings.some(
            ({ kind, foreground, background, min }) =>
              kind === 'distance' &&
              min === 10 &&
              ((foreground === prior && background === ink) ||
                (foreground === ink && background === prior)),
          ),
          `${prior} vs ${ink}`,
        ).toBe(true);
      }

      priorInks.push(ink);
    }
  });

  it('compares neighboring data hues, not chart guides or provider brand inks', () => {
    const dataWarnings = normalFindings.filter(
      ({ kind, min }) => kind === 'distance' && min === 15,
    );
    const neighbors = DATA_COLORS.slice(1).map((hue, i) => [
      `data-${DATA_COLORS[i]}`,
      `data-${hue}`,
    ]);
    expect(dataWarnings.map(({ foreground, background }) => [foreground, background])).toEqual(
      neighbors,
    );
    expect(
      normalFindings.some(
        ({ foreground, background }) =>
          foreground === 'fg-on-data' && background.startsWith('brand-'),
      ),
    ).toBe(false);
  });

  it('exempts only the base ANSI black in dark schemes and base ANSI white in light schemes', async () => {
    const css = await readFile(
      new URL('../../../ui-next/shell/panel/terminal/TerminalBody.module.css', import.meta.url),
      'utf8',
    );
    const ground = roleOf(declarationsOf(css, '.screen')['background-color']);
    const swatches = cssRules(css).flatMap(({ declarations }) => {
      const role = roleOf(declarations.color);
      return role?.startsWith('ansi-') ? [role] : [];
    });
    for (const [scheme, exemptInk] of [
      ['dark', 'ansi-black'],
      ['light', 'ansi-white'],
    ] as const) {
      const findings = checkContrast(
        { colors: flatPalette, scheme, contrast: 'high' },
        contrastPairs,
      );
      const ansiErrors = findings.filter(
        ({ background, foreground, level }) =>
          background === ground && foreground.startsWith('ansi-') && level === 'error',
      );
      expect(ansiErrors.map(({ foreground }) => foreground).sort()).toEqual(
        swatches.filter((role) => role !== exemptInk).sort(),
      );
    }
  });

  it('resolves the same translucent selection against each surface where it is drawn', () => {
    const pairs = contrastPairs.filter(
      ({ foreground, background }) => foreground === 'fg' && background === 'selection-active',
    );
    const colors = {
      ...flatPalette,
      fg: '#000000',
      'bg-island': '#000000',
      'bg-window': '#FFFFFF',
      'bg-popup': '#FFFFFF',
      'selection-active': '#FFFFFF40',
    };
    expect(checkContrast({ ...dark, colors }, pairs)).toEqual([
      expect.objectContaining({ level: 'warning', backdrop: ['bg-island', 'bg-window'] }),
    ]);
  });

  it('audits Monaco selection with plain editor ink preflattened against the editor plane', () => {
    const pairs = contrastPairs.filter(
      ({ foreground, background, backdrop }) =>
        foreground === 'fg-editor' &&
        background.startsWith('selection-') &&
        backdrop?.[0] === 'bg-editor',
    );
    const colors = {
      ...flatPalette,
      'bg-editor': '#000000',
      'fg-editor': '#FFFFFF40',
      'selection-active': '#FFFFFF',
      'selection-inactive': '#FFFFFF',
    };
    const theme = { ...dark, colors, contrast: 'high' } as const;
    expect(checkContrast(theme, pairs)).toEqual([]);
    expect(
      checkContrast({ ...theme, colors: { ...colors, 'fg-editor': '#FFFFFF' } }, pairs),
    ).toEqual([
      expect.objectContaining({ background: 'selection-active', measured: 1, level: 'error' }),
      expect.objectContaining({ background: 'selection-inactive', measured: 1, level: 'error' }),
    ]);
  });

  it('compares adjoining focus inks without requiring the inner border to contrast with its own face', () => {
    const pairs = contrastPairs.filter(
      ({ foreground }) => foreground === 'focus-ring' || foreground === 'focus-ring-inner',
    );
    const colors = {
      ...flatPalette,
      'bg-window': '#000000',
      'bg-island': '#000000',
      'bg-dialog': '#000000',
      'focus-ring': '#FFFFFF80',
      'focus-ring-inner': '#FFFFFF',
    };
    expect(checkContrast({ ...dark, colors }, pairs)).toEqual([]);
    expect(checkContrast({ ...dark, colors, contrast: 'high' }, pairs)).toContainEqual(
      expect.objectContaining({
        foreground: 'focus-ring',
        background: 'focus-ring-inner',
        min: 4.5,
        level: 'error',
      }),
    );
    expect(
      checkContrast({ ...dark, colors: { ...colors, 'focus-ring-inner': '#000000' } }, pairs),
    ).toEqual([]);
  });
});
