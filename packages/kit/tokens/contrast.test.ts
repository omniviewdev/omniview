import { describe, expect, it } from 'vitest';
import {
  checkColorVision,
  checkContrast,
  contrastRatio,
  deltaE,
  inspectContrastPair,
} from './contrast.ts';
import type { ContrastPair } from './contrast.ts';
import { COLOR_ROLES } from './manifest.ts';
import type { ColorRole } from './manifest.ts';

describe('sRGB contrast measurements', () => {
  it('uses WCAG relative luminance, not channel averages or hue', () => {
    expect(contrastRatio('#FFFFFF', '#000000')).toBe(21);
    expect(contrastRatio('#FF0000', '#FF0000')).toBe(1);
    // These red and green paints have almost the same relative luminance, but very different hues.
    expect(contrastRatio('#FF0000', '#009400')).toBeCloseTo(1.003063080869442, 12);
    expect(deltaE('#FF0000', '#009400')).toBeGreaterThan(100);
  });

  it('composites the background first, then the foreground, without quantizing the blend', () => {
    expect(contrastRatio('#FFFFFF', '#ABCDEF00', '#000000')).toBe(21);
    expect(contrastRatio('#FFFFFF00', '#000000')).toBe(1);
    // The background's gray byte is 128; the foreground's is 128 * 127/255, not 64.
    expect(contrastRatio('#00000080', '#FFFFFF80', '#000000')).toBeCloseTo(2.63555577390411, 12);
    // The fractional channel is between the old 0.03928 and current 0.04045 WCAG breakpoints.
    expect(contrastRatio('#1A1A1A65', '#000000')).toBeCloseTo(1.062514655592098, 12);
  });

  it('matches the CIE76 distance between D65 sRGB references', () => {
    // Red Lab (53.2408, 80.0925, 67.2032); green Lab (87.7347, −86.1827, 83.1793).
    expect(deltaE('#FF0000', '#00FF00')).toBeCloseTo(170.56526, 4);
    expect(deltaE('#FFFFFF', '#000000')).toBeCloseTo(100, 4);
    expect(deltaE('#ABCDEF', '#ABCDEF')).toBe(0);
  });

  it('paints distance inputs independently over their shared surface', () => {
    expect(deltaE('#00000080', '#ffffff80', '#000000')).toBeCloseTo(53.58501577166942, 6);
    expect(deltaE('#ffffff80', '#00000080', '#000000')).toBeCloseTo(53.58501577166942, 6);
  });

  it('does not assume a color behind a transparent final surface', () => {
    expect(() => contrastRatio('#FFFFFF', '#00000080')).toThrow('opaque backdrop');
    expect(() => deltaE('#FFFFFF', '#00000080', '#00000080')).toThrow('opaque backdrop');
  });
});

const base = Object.fromEntries(COLOR_ROLES.map((role) => [role, '#FFFFFF'])) as Record<
  ColorRole,
  string
>;
const body = {
  id: 'body/island',
  kind: 'ratio',
  foreground: 'fg',
  background: 'bg-island',
  normal: { level: 'error', min: 4.5 },
  high: { level: 'error', min: 7 },
} as const satisfies ContrastPair;

describe('theme editor contrast readings', () => {
  it('returns passing WCAG measurements and preserves APCA polarity', () => {
    const darkOnLight = inspectContrastPair(
      { scheme: 'light', colors: { ...base, fg: '#000000' } },
      body,
    )!;
    const lightOnDark = inspectContrastPair(
      { scheme: 'dark', colors: { ...base, 'bg-island': '#000000' } },
      body,
    )!;
    expect(darkOnLight.measured).toBe(21);
    expect(lightOnDark.measured).toBe(21);
    expect(darkOnLight.apca).toBeCloseTo(106.04, 1);
    expect(lightOnDark.apca).toBeCloseTo(-107.88, 1);
  });

  it('computes advice from the same resolved, layered paints as the WCAG audit', () => {
    const pair = { ...body, backdrop: ['bg-dialog', 'bg-window'] } as const;
    const colors = { ...base, fg: '#000000', 'bg-island': '#00000000', 'bg-dialog': '#00000000' };
    const layered = inspectContrastPair({ scheme: 'light', colors }, pair);
    const opaque = inspectContrastPair(
      { scheme: 'light', colors: { ...colors, 'bg-island': '#FFFFFF' } },
      body,
    );
    expect(layered).toEqual(opaque);
  });
});

const distance = {
  id: 'data/red-gray',
  kind: 'distance',
  foreground: 'data-red',
  background: 'data-gray',
  normal: { level: 'warning', min: 15 },
  high: { level: 'warning', min: 20 },
} as const satisfies ContrastPair;

it('warns when simulated vision loses separation that ordinary vision can distinguish', () => {
  const colors = { ...base, 'data-red': '#FF0000', 'data-gray': '#009400' };
  const pair = { ...distance, normal: { level: 'warning', min: 50 } } as const;
  expect(checkContrast({ scheme: 'dark', colors }, [pair])).toEqual([]);
  const findings = checkColorVision({ scheme: 'dark', colors }, [pair, body]);
  expect(findings.map((f) => f.id)).toEqual([
    'data/red-gray@protanopia',
    'data/red-gray@deuteranopia',
  ]);
  expect(
    findings.every((f) => f.level === 'warning' && f.measured !== null && f.measured < 50),
  ).toBe(true);
});

it('only reports a simulated separation for marks visible in the selected contrast mode', () => {
  const pair = { ...distance, onlyContrast: 'high' } as const;
  const theme = { scheme: 'dark', colors: base } as const;
  expect(checkColorVision(theme, [pair])).toEqual([]);
  expect(checkColorVision({ ...theme, contrast: 'high' }, [pair])).toEqual([
    expect.objectContaining({ id: 'data/red-gray@protanopia', measured: 0 }),
    expect.objectContaining({ id: 'data/red-gray@deuteranopia', measured: 0 }),
    expect.objectContaining({ id: 'data/red-gray@tritanopia', measured: 0 }),
  ]);
});

describe('checkContrast', () => {
  it('applies severity and minimum by contrast mode, keeping exempt disabled text informational', () => {
    const pairs = [
      body,
      {
        ...body,
        id: 'secondary/island',
        foreground: 'fg-muted',
        normal: { level: 'warning', min: 4.5 },
      },
      {
        ...body,
        id: 'disabled/inline',
        foreground: 'fg-disabled',
        background: 'bg-inline',
        normal: { level: 'info' },
        high: { level: 'warning', min: 4.5 },
      },
    ] as const satisfies readonly ContrastPair[];
    const theme = {
      scheme: 'light',
      colors: { ...base, fg: '#666666', 'fg-muted': '#999999', 'fg-disabled': '#AAAAAA' },
    } as const;
    expect(checkContrast(theme, pairs)).toMatchObject([
      { id: 'secondary/island', level: 'warning', min: 4.5 },
      { id: 'disabled/inline', level: 'info', min: null, measured: null },
    ]);
    expect(checkContrast({ ...theme, contrast: 'high' }, pairs)).toMatchObject([
      { id: 'body/island', level: 'error', min: 7 },
      { id: 'secondary/island', level: 'error', min: 7 },
      { id: 'disabled/inline', level: 'warning', min: 4.5 },
    ]);
  });

  it('accepts equality but keeps a ratio below the minimum as a failure even if it displays as 4.5', () => {
    const scheme = 'light' as const;
    expect(
      checkContrast({ scheme, colors: { ...base, fg: '#000000' } }, [
        { ...body, normal: { level: 'error', min: 21 } },
      ]),
    ).toEqual([]);
    const findings = checkContrast({ scheme, colors: { ...base, fg: '#777777' } }, [body]);
    expect(findings).toMatchObject([
      { id: 'body/island', kind: 'ratio', level: 'error', min: 4.5 },
    ]);
    expect(findings[0]?.measured).toBeCloseTo(4.478089453577214, 12);
  });

  it('uses the named backdrop stack in paint order', () => {
    const findings = checkContrast(
      {
        scheme: 'light',
        colors: {
          ...base,
          fg: '#000000',
          'selection-active': '#FFFFFF80',
          'bg-island': '#00000080',
        },
      },
      [
        {
          ...body,
          id: 'text/selection',
          background: 'selection-active',
          backdrop: ['bg-island', 'bg-window'],
          normal: { level: 'warning', min: 12 },
        },
      ],
    );
    expect(findings).toMatchObject([
      { id: 'text/selection', backdrop: ['bg-island', 'bg-window'], level: 'warning', min: 12 },
    ]);
    expect(findings[0]?.measured).toBeCloseTo(11.450550866637622, 12);
  });

  it('paints adjacent focus-ring colors over their own surfaces before comparing them', () => {
    const findings = checkContrast(
      {
        scheme: 'dark',
        colors: {
          ...base,
          'focus-ring': '#FFFFFF80',
          'focus-ring-inner': '#00000080',
          'bg-window': '#000000',
          'bg-editor': '#00000080',
        },
      },
      [
        {
          ...body,
          id: 'focus/adjacent',
          foreground: 'focus-ring',
          background: 'focus-ring-inner',
          backdrop: ['bg-island', 'bg-editor'],
          foregroundBackdrop: ['bg-window'],
          normal: { level: 'error', min: 2 },
        },
      ],
    );
    expect(findings).toMatchObject([
      { id: 'focus/adjacent', foregroundBackdrop: ['bg-window'], level: 'error', min: 2 },
    ]);
    expect(findings[0]?.measured).toBeCloseTo(1.0138417885668263, 12);
  });

  it('compares the ratio before rounding either painted color to bytes', () => {
    expect(
      checkContrast(
        {
          scheme: 'dark',
          colors: { ...base, fg: '#00000080', 'bg-island': '#FFFFFF80', 'bg-window': '#000000' },
        },
        [{ ...body, backdrop: ['bg-window'], normal: { level: 'error', min: 2.63 } }],
      ),
    ).toEqual([]);
  });

  it('uses the distance policy and the same backdrop for both colors', () => {
    const theme = {
      scheme: 'dark',
      colors: {
        ...base,
        'data-red': '#00000080',
        'data-gray': '#FFFFFF2D',
        'bg-island': '#000000',
      },
    } as const;
    const pairs = [{ ...distance, backdrop: ['bg-island'] }] as const;
    expect(checkContrast(theme, pairs)).toEqual([]);
    const findings = checkContrast({ ...theme, contrast: 'high' }, pairs);
    expect(findings).toMatchObject([
      { id: 'data/red-gray', kind: 'distance', level: 'warning', min: 20 },
    ]);
    expect(findings[0]?.measured).toBeCloseTo(18.470905215423294, 6);
  });

  it('reports an error instead of guessing a backdrop, even for a warning policy', () => {
    const findings = checkContrast(
      {
        scheme: 'light',
        colors: {
          ...base,
          'bg-island': '#00000080',
          'bg-window': '#00000080',
          'data-gray': '#00000080',
          'focus-ring': '#FFFFFF80',
        },
      },
      [
        { ...body, backdrop: ['bg-window'] },
        distance,
        {
          ...body,
          id: 'focus/unresolved',
          foreground: 'focus-ring',
          background: 'focus-ring-inner',
          foregroundBackdrop: ['bg-window'],
        },
      ],
    );
    expect(findings).toMatchObject([
      {
        id: 'body/island',
        level: 'error',
        min: 4.5,
        measured: null,
        message: expect.stringContaining('opaque backdrop'),
      },
      {
        id: 'data/red-gray',
        level: 'error',
        min: 15,
        measured: null,
        message: expect.stringContaining('opaque backdrop'),
      },
      {
        id: 'focus/unresolved',
        level: 'error',
        min: 4.5,
        measured: null,
        message: expect.stringContaining('opaque backdrop'),
      },
    ]);
  });

  it('skips a pair in its excluded scheme only', () => {
    const pairs = [{ ...body, excludeScheme: 'light' }] as const;
    expect(checkContrast({ scheme: 'light', contrast: 'high', colors: base }, pairs)).toEqual([]);
    expect(checkContrast({ scheme: 'dark', contrast: 'high', colors: base }, pairs)).toMatchObject([
      { id: 'body/island', level: 'error', measured: 1, min: 7 },
    ]);
  });

  it('rejects duplicate pair IDs instead of returning ambiguous findings', () => {
    expect(() =>
      checkContrast({ scheme: 'light', colors: base }, [
        body,
        { ...body, foreground: 'fg-editor' },
      ]),
    ).toThrow('Duplicate contrast pair ID: body/island');
  });
});
