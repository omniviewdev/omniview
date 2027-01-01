import { describe, expect, it } from 'vitest';
import { compileThemeVariant, type CompileThemeFamily } from './compiler';
import { compileDefinition } from './variants';

const pins = { 'border-control': '#808A98', 'fg-secondary': '#98A4B0' } as const;
const variant = {
  id: 'child',
  name: 'Child',
  scheme: 'dark',
  extends: 'builtin:void',
  colors: pins,
} as const;

function compile(input: CompileThemeFamily['variants'][number]) {
  return compileThemeVariant(
    { schema: 'omniview.theme/v1', contract: 3, id: 'example', name: 'Example', variants: [input] },
    input.id,
    { owner: 'demo' },
  );
}

function rendered(input: CompileThemeFamily['variants'][number]): string {
  const definition = compile(input);
  if (!definition.ok) {
    throw new Error(JSON.stringify(definition.errors));
  }

  const result = compileDefinition(definition.definition, true);
  if (!result.ok) {
    throw new Error(JSON.stringify(result.issues));
  }

  return result.css;
}

describe('derived paint in installed themes', () => {
  it('inherits the resting edge, then recomputes it for authored colors without muting essential borders', () => {
    expect(rendered({ ...variant, colors: {} })).toContain('--ov-border-rest: #40434A;');
    const css = rendered({ ...variant, colors: { ...pins, 'bg-island': '#000000' } });
    expect(css).toContain('--ov-border-rest: #3C4147;');
    expect(css).toContain('--ov-border-control: #808A98;');
  });

  it.each([
    ['void', '#3D3D3D'],
    ['solarized-dark', '#2E2E2E'],
  ] as const)('mixes the final hue over the final surface using %s’s share', (base, tint) => {
    const css = rendered({
      ...variant,
      extends: `builtin:${base}`,
      colors: { ...pins, link: '#FFFFFF', 'bg-island': '#000000' },
    });
    expect(css).toContain(`--ov-tint-blue: ${tint};`);
  });

  it('keeps the light Solarized tint share with an authored hue and background', () => {
    const css = rendered({
      ...variant,
      extends: 'builtin:solarized-light',
      scheme: 'light',
      colors: {
        fg: '#31414A',
        'fg-secondary': '#484848',
        'border-control': '#515151',
        'error-control': '#A00000',
        'icon-active': '#101010',
        link: '#121212',
        'bg-island': '#F5F5F5',
        'status-error-tint': '#F4DCDE',
        'status-info-tint': '#E6EEFF',
      },
    });
    expect(css).toContain('--ov-tint-blue: #C3C3C3;');
  });

  it('preserves an explicit tint and premultiplies transparent colors in derived tints', () => {
    const css = rendered({
      ...variant,
      colors: { ...pins, 'tint-green': '#123456', link: '#FFFFFFCC', 'bg-island': '#010304' },
    });
    expect(css).toContain('--ov-tint-green: #123456;');
    expect(css).toContain('--ov-tint-blue: #343637F3;');
  });

  it('scopes plugin overrides without collisions or leakage into nested previews', () => {
    const css = rendered({
      ...variant,
      pluginColors: { 'one-two': { three: '#123456' }, one: { 'two-three': '#ABCDEF80' } },
    });
    expect(css).toContain('--ov-plugin-one-two_three: #123456;');
    expect(css).toContain('--ov-plugin-one_two-three: #ABCDEF80;');
    expect(css).toContain(':where([data-ov-theme]) {');
    expect(css).toContain('--ov-plugin-one-two_three: initial;');
  });

  it.each([
    ['one.two.three', '#FFFFFF'],
    ['one.two\n', '#FFFFFF'],
    ['one.bad}', '#FFFFFF'],
    ['one.two', 'url(example.org)'],
  ])('rejects unsafe plugin property %j with value %j', (role, color) => {
    const result = compile(variant);
    if (!result.ok) {
      throw new Error(JSON.stringify(result.errors));
    }

    expect(
      compileDefinition({ ...result.definition, pluginColors: { [role]: color } }),
    ).toMatchObject({ ok: false });
  });

  it('fills the new roles from final overrides without replacing explicit ancestor paint', () => {
    const css = rendered({
      ...variant,
      material: 'opaque-only',
      colors: {
        ...pins,
        accent: '#486884',
        'focus-ring': '#81A1C1',
        link: '#88C0D0',
        'bg-island': '#000000',
        'bg-editor': '#102030',
        'fg-editor': '#C0D0E0',
        'fg-muted': '#A0B0C0',
        'success-fg': '#84C394',
        'error-bg': '#49202B',
        'icon-success': '#80D9A2',
        'data-blue': '#FFFFFF',
        'data-purple': '#B99DFF',
        'tint-green': '#142339',
        'status-healthy': '#93CC99',
        'graph-ring': '#556677',
      },
    });

    for (const [role, paint] of Object.entries({
      'focus-ring-inner': '#000000',
      'terminal-bg': '#102030',
      'terminal-cursor-accent': '#102030',
      'ansi-white': '#C0D0E0',
      'ansi-bright-black': '#A0B0C0',
      'ansi-bright-magenta': '#B99DFF',
      'status-running': '#80D9A2',
      'status-healthy': '#93CC99',
      'status-healthy-tint': '#142339',
      'status-info-tint': '#3D3D3D',
      'data-green': '#84C394',
      'graph-selected': '#486884',
      'graph-ring': '#556677',
      'diff-removed-bg': '#49202B',
    })) {
      expect(css).toContain(`--ov-${role}: ${paint};`);
    }

    // The ring of a solid window is the theme's own colour, as light as still stands off the sheet.
    expect(css).toMatch(/--ov-focus-ring: #81A1C1[0-9A-F]{2};/);
    expect(css).not.toMatch(/--ov-chart-(?:purple|teal):/);
  });

  it('does not grant high contrast to a palette that only passes normal thresholds', () => {
    expect(compile({ ...variant, contrast: 'high' })).toMatchObject({
      ok: false,
      errors: expect.arrayContaining([
        expect.objectContaining({
          code: 'contrast_failed',
          finding: expect.objectContaining({ min: 7 }),
        }),
      ]),
    });
  });
});
