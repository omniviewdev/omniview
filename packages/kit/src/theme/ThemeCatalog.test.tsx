import { act, cleanup, renderHook } from '@testing-library/react';
import type { PropsWithChildren } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ThemeCatalog, ThemeProvider, useTheme } from '../index';
import {
  applyFirstThemePaint,
  compileThemeVariant,
  type CompileThemeFamily,
} from '../themeCompiler';

const pins = { 'border-control': '#808A98', 'fg-secondary': '#98A4B0' } as const;
const nightID = 'plugin:demo/palette/night';
const installed = {
  id: 'night',
  name: 'Night',
  scheme: 'dark',
  extends: 'builtin:void',
  colors: pins,
} as const;
const invalid = { ...installed, name: 'Unreadable', colors: { ...pins, fg: '#151617' } } as const;
const sister = { ...installed, id: 'sister', name: 'Sister' } as const;
const day = {
  id: 'day',
  name: 'Day',
  scheme: 'light',
  extends: 'builtin:light',
  colors: { 'border-control': '#696F79', 'fg-secondary': '#434952', 'error-control': '#A72A42' },
} as const;

function family(...variants: CompileThemeFamily['variants']): CompileThemeFamily {
  return { schema: 'omniview.theme/v1', contract: 3, id: 'palette', name: 'Palette', variants };
}

class TestSheet {
  css = '';
  replaceSync(css: string) {
    this.css = css;
  }
}

beforeEach(() => {
  vi.stubGlobal('CSSStyleSheet', TestSheet);
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function context() {
  const target = document.implementation.createHTMLDocument('Theme');
  const otherSheet = new CSSStyleSheet();
  Object.defineProperty(target, 'adoptedStyleSheets', { value: [otherSheet], writable: true });
  return { target, otherSheet, catalog: new ThemeCatalog(target) };
}

function compile(owner: string) {
  const result = compileThemeVariant(
    {
      schema: 'omniview.theme/v1',
      contract: 3,
      id: 'palette',
      name: 'Palette',
      variants: [
        {
          id: 'parent',
          name: 'Parent',
          scheme: 'dark',
          extends: 'builtin:void',
          colors: pins,
          syntaxStyle: { 'syntax-comment': 'bold italic' },
          presets: { shape: 'round' },
          material: 'opaque-only',
        },
        { id: 'night', name: 'Night', scheme: 'dark', extends: 'variant:parent' },
      ],
    },
    'night',
    { owner },
  );
  if (!result.ok) {
    throw new Error(JSON.stringify(result.errors));
  }

  return result.definition;
}

describe('theme catalog', () => {
  it('registers a compiled definition, paints only its document, and restores the selected fallback on dispose', () => {
    const { target, otherSheet, catalog } = context();
    const owner = "quoted'owner/child";
    const definition = compile(owner);
    const id = 'plugin:quoted%27owner%2Fchild/palette/night';
    const original = catalog.getSnapshot();
    const stop = catalog.register(definition, owner);
    const rendered = catalog.getSnapshot();
    expect(rendered).not.toBe(original);
    expect(catalog.getSnapshot()).toBe(rendered);
    expect(target.adoptedStyleSheets[0]).toBe(otherSheet);
    expect(target.adoptedStyleSheets[1]).toMatchObject({
      css: expect.stringContaining(`[data-ov-theme='${id}']`),
    });
    expect(target.adoptedStyleSheets[1]).toMatchObject({
      css: expect.stringContaining('--ov-radius-control: 6px;'),
    });
    expect(target.adoptedStyleSheets[1]).toMatchObject({
      css: expect.stringContaining('--ov-syntax-comment-style: bold italic;'),
    });
    expect(catalog.resolve(id)).toMatchObject({ id, material: 'opaque-only' });

    const rootTheme = document.documentElement.getAttribute('data-ov-theme');
    const wrapper = ({ children }: PropsWithChildren) => (
      <ThemeProvider catalog={catalog} themeId={id}>
        {children}
      </ThemeProvider>
    );
    const { result } = renderHook(useTheme, { wrapper });
    expect(result.current).toMatchObject({
      isFallback: false,
      activeTheme: { id, name: 'Night', scheme: 'dark' },
    });
    expect(target.documentElement.getAttribute('data-ov-theme')).toBe(id);
    expect(target.documentElement.hasAttribute('style')).toBe(false);
    expect(document.documentElement.getAttribute('data-ov-theme')).toBe(rootTheme);

    act(() => {
      stop();
    });
    expect(result.current).toMatchObject({
      isFallback: true,
      requestedThemeId: id,
      activeTheme: { id: 'system-dark' },
    });
    expect(target.documentElement.getAttribute('data-ov-theme')).toBe('system-dark');
    expect(target.adoptedStyleSheets).toEqual([otherSheet]);
    expect(catalog.getSnapshot()).toBe(original);
  });

  it.each([
    ['dark', installed, sister, day, 'system-dark'],
    ['light', day, { ...day, id: 'morning', name: 'Morning' }, installed, 'system-light'],
  ] as const)(
    'falls back within the requested %s scheme and restores its variant on return',
    (scheme, selected, sibling, opposite, defaultID) => {
      const { catalog, target } = context();
      const id = `plugin:demo/palette/${selected.id}`;
      const siblingID = `plugin:demo/palette/${sibling.id}`;
      const wrapper = ({ children }: PropsWithChildren) => (
        <ThemeProvider catalog={catalog} themeId={id}>
          {children}
        </ThemeProvider>
      );
      const { result } = renderHook(useTheme, { wrapper });
      act(() => {
        catalog.replace('another-owner', [family(sibling)]);
        catalog.replace('demo', [family(selected, sibling, opposite)]);
      });
      expect(result.current).toMatchObject({
        requestedThemeId: id,
        isFallback: false,
        activeTheme: { id },
      });

      act(() => {
        catalog.replace('demo', [family(sibling, opposite)]);
      });
      expect(result.current).toMatchObject({
        requestedThemeId: id,
        isFallback: true,
        activeTheme: { id: siblingID },
      });
      expect(target.documentElement.getAttribute('data-ov-theme')).toBe(siblingID);

      act(() => {
        catalog.replace('demo', [family(opposite)]);
      });
      expect(result.current).toMatchObject({
        requestedThemeId: id,
        isFallback: true,
        activeTheme: { id: defaultID, scheme },
      });
      act(() => {
        catalog.replace('demo', []);
      });
      expect(target.documentElement.getAttribute('data-ov-theme')).toBe(defaultID);

      act(() => {
        catalog.replace('demo', [family(selected)], { lifetime: 'reinstalled' });
      });
      expect(result.current).toMatchObject({
        requestedThemeId: id,
        isFallback: false,
        activeTheme: { id },
      });
      expect(target.documentElement.getAttribute('data-ov-theme')).toBe(id);
    },
  );

  it('keeps user and plugin:user IDs separate and never uses a sibling as the user base', () => {
    const { catalog } = context();
    const parent = 'plugin:user/palette/night';
    const user = { kind: 'user' } as const;
    const id = 'user:palette/night';
    const patched = family({
      ...installed,
      name: 'Mine',
      extends: `theme:${parent}`,
      colors: { link: '#72A1FE' },
    });
    catalog.replace('user', [family(installed, sister)]);
    catalog.replace(user, [patched]);
    expect(catalog.resolve(id)).toMatchObject({ id, name: 'Mine', ownerKind: 'user' });
    expect(catalog.resolve(parent)).toMatchObject({
      id: parent,
      name: 'Night',
      ownerKind: 'plugin',
    });
    expect(ThemeCatalog.ownerOf(id)).not.toBe(ThemeCatalog.ownerOf(parent));
    expect(catalog.getDefinition(id)).toMatchObject({
      colors: { link: '#72A1FE', 'border-control': '#808A98' },
    });

    catalog.replace('user', [family(sister)]);
    catalog.replace(user, [patched]);
    expect(catalog.resolve(id)).toMatchObject({ id, missingParent: parent, base: 'void' });
    expect(catalog.getDefinition(id)?.colors['border-control']).toBe(
      catalog.getDefinition('void')?.colors['border-control'],
    );
    expect(catalog.getDefinition(id)?.colors.link).toBe('#72A1FE');
  });

  it('paints a user override from boot sources even when its plugin parent follows it', () => {
    const { target, otherSheet } = context();
    const id = 'user:palette/night';
    const parent = 'plugin:user/palette/night';
    const personal = family({
      ...installed,
      extends: `theme:${parent}`,
      colors: { link: '#72A1FE' },
    });
    const plugin = family({ ...installed, colors: { ...pins, 'bg-window': '#27292D' } });
    const paint = applyFirstThemePaint(target, {
      id,
      owners: [
        { ownerID: 'user', ownerKind: 'user', families: [personal] },
        { ownerID: 'user', families: [plugin] },
      ],
    });

    expect(target.documentElement.getAttribute('data-ov-theme')).toBe(id);
    expect(paint.backdrop).toBe('#27292D');
    expect(target.adoptedStyleSheets[2]).toMatchObject({
      css: expect.stringContaining('--ov-link: #72A1FE;'),
    });
    paint.dispose();
    expect(target.adoptedStyleSheets).toEqual([otherSheet]);
  });

  it('uses validated user cache paint before sources and rejects an invalid cached role', () => {
    const { target, otherSheet } = context();
    Object.defineProperty(target, 'defaultView', { value: globalThis });
    const id = 'user:palette/night';
    const { colors } = compile('user');
    const cache = {
      themeId: id,
      contract: 3,
      scheme: 'dark',
      contrast: 'normal',
      material: 'any',
      shape: 'default',
      colors,
    };
    const first = applyFirstThemePaint(target, { id, cache });
    expect(target.documentElement.getAttribute('data-ov-theme')).toBe(id);
    expect(target.adoptedStyleSheets[1]).toMatchObject({
      css: expect.stringContaining('--ov-border-control: #808A98;'),
    });
    first.dispose();

    const second = applyFirstThemePaint(target, {
      id,
      cache: { ...cache, colors: { ...colors, 'made-up-role': '#FFFFFF' } },
    });
    expect(target.documentElement.getAttribute('data-ov-theme')).toBe('system-dark');
    expect(target.adoptedStyleSheets[1]).not.toMatchObject({ css: expect.stringContaining(id) });
    second.dispose();
    expect(target.adoptedStyleSheets).toEqual([otherSheet]);
  });

  it('uses only the saved ID’s scheme hint in a fresh catalog without admitting its paint', () => {
    const { catalog, target, otherSheet } = context();
    const id = `plugin:demo/palette/${day.id}`;
    const wrapper = ({ children }: PropsWithChildren) => (
      <ThemeProvider catalog={catalog} themeId={id}>
        {children}
      </ThemeProvider>
    );
    const { result } = renderHook(useTheme, { wrapper });
    expect(result.current.activeTheme.id).toBe('system-dark');
    act(() => {
      catalog.rememberScheme('plugin:another-owner/palette/day', 'light');
    });
    expect(result.current.activeTheme.id).toBe('system-dark');
    act(() => {
      catalog.rememberScheme(id, 'light');
    });
    expect(result.current).toMatchObject({
      requestedThemeId: id,
      isFallback: true,
      activeTheme: { id: 'system-light' },
    });
    expect(target.adoptedStyleSheets).toEqual([otherSheet]);
  });

  it('refuses duplicate definitions and cross-owner writes without replacing a registered stylesheet', () => {
    const { target, catalog } = context();
    const definition = compile('demo');
    expect(() => catalog.register(definition, 'different')).toThrow('Invalid owner');
    const stop = catalog.register(definition, 'demo');
    const before = catalog.getSnapshot();
    const sheets = target.adoptedStyleSheets;
    expect(() => catalog.register(definition, 'demo')).toThrow('already registered');
    expect(catalog.replace('demo', [family(installed), family(installed)]).refusals).toMatchObject([
      { issues: [{ code: 'duplicate_id' }] },
    ]);
    expect(catalog.getSnapshot()).toBe(before);
    expect(target.adoptedStyleSheets).toBe(sheets);

    catalog.replace('demo', [
      family({ ...installed, name: 'Replacement', presets: { shape: 'sharp' } }),
    ]);
    stop();
    expect(catalog.resolve(nightID)).toMatchObject({ name: 'Replacement' });
  });

  it('revalidates caller-supplied compiled paint before adopting any sheet', () => {
    const { target, otherSheet, catalog } = context();
    const definition = compile('demo');
    expect(() =>
      catalog.register(
        { ...definition, colors: { ...definition.colors, fg: definition.colors['bg-island'] } },
        'demo',
      ),
    ).toThrow('contrast_failed');
    expect(target.adoptedStyleSheets).toEqual([otherSheet]);
    expect(catalog.resolve(definition.id).id).toBe('system-dark');
  });

  it('keeps snapshot, definitions and sheets for equivalent replacements within a lifetime', () => {
    const { target, catalog } = context();
    const sisterID = 'plugin:demo/palette/sister';
    const lifetime = 'live';
    catalog.replace('demo', [family(installed, sister)], { lifetime });
    const snapshot = catalog.getSnapshot();
    const definition = catalog.getDefinition(nightID);
    const retained = catalog.getDefinition(sisterID);
    const retainedSummary = catalog.resolve(sisterID);
    const sheets = target.adoptedStyleSheets;
    const listener = vi.fn();
    const stop = catalog.subscribe(listener);

    const { admitted } = catalog.replace(
      'demo',
      [family({ ...sister }, { ...installed, colors: { ...pins } })],
      { lifetime },
    );

    expect(catalog.getSnapshot()).toBe(snapshot);
    expect(catalog.getDefinition(nightID)).toBe(definition);
    expect(admitted.get(sisterID)).toBe(retained);
    expect(target.adoptedStyleSheets).toBe(sheets);
    expect(listener).not.toHaveBeenCalled();

    catalog.replace('demo', [family({ ...installed, name: 'New Night' }, sister)], { lifetime });
    expect(catalog.getSnapshot()).not.toBe(snapshot);
    expect(catalog.resolve(nightID).name).toBe('New Night');
    expect(catalog.resolve(sisterID)).toBe(retainedSummary);
    expect(catalog.getDefinition(sisterID)).toBe(retained);
    expect(target.adoptedStyleSheets).toBe(sheets);
    expect(listener).toHaveBeenCalledTimes(1);
    stop();
  });

  it('supersedes the registration disposer without publishing an equivalent replacement', () => {
    const { target, catalog } = context();
    const input = family(installed);
    const result = compileThemeVariant(input, 'night', { owner: 'demo' });
    if (!result.ok) {
      throw new Error(JSON.stringify(result.errors));
    }

    const stop = catalog.register(result.definition, 'demo');
    const snapshot = catalog.getSnapshot();
    const sheets = target.adoptedStyleSheets;
    catalog.replace('demo', [input]);
    stop();

    expect(catalog.getSnapshot()).toBe(snapshot);
    expect(target.adoptedStyleSheets).toBe(sheets);
    expect(catalog.resolve(nightID).id).toBe(nightID);
  });

  it('publishes a changed palette source while reusing unchanged paint', () => {
    const { target, catalog } = context();
    catalog.replace('demo', [family(installed)]);
    const snapshot = catalog.getSnapshot();
    const definition = catalog.getDefinition(nightID);
    const sheets = target.adoptedStyleSheets;
    const fromPalette = {
      ...installed,
      colors: { ...pins, 'border-control': '{palette.outline}' },
    } as const;

    catalog.replace('demo', [
      { ...family(fromPalette), palette: { outline: pins['border-control'] } },
    ]);

    expect(catalog.getSnapshot()).not.toBe(snapshot);
    expect(catalog.getDefinition(nightID)?.colors).toEqual(definition?.colors);
    expect(catalog.getDefinition(nightID)?.report.roles['border-control']).toMatchObject({
      kind: 'authored',
      paletteKey: 'outline',
    });
    expect(target.adoptedStyleSheets).toBe(sheets);
  });

  it('publishes valid siblings and their sheets together without admitting refused candidates', () => {
    const { target, catalog } = context();
    catalog.replace('demo', [family(installed)], { lifetime: 'live' });
    const before = catalog.resolve(nightID);
    const sheet = target.adoptedStyleSheets[1];
    const observed: string[][] = [];
    const off = catalog.subscribe(() => {
      observed.push(
        catalog
          .getSnapshot()
          .filter((theme) => theme.owner === 'demo')
          .map((theme) => theme.name),
      );
      expect(target.adoptedStyleSheets).toHaveLength(3);
    });

    const neverAdmitted = { ...invalid, id: 'refused' };
    const { admitted, refusals } = catalog.replace(
      'demo',
      [family(invalid, sister, neverAdmitted)],
      { lifetime: 'live' },
    );
    expect(admitted.has(nightID)).toBe(false);
    expect(refusals).toMatchObject([
      {
        id: nightID,
        issues: expect.arrayContaining([
          expect.objectContaining({ code: 'contrast_failed', variantId: 'night' }),
        ]),
      },
      {
        id: 'plugin:demo/palette/refused',
        issues: expect.arrayContaining([expect.objectContaining({ code: 'contrast_failed' })]),
      },
    ]);
    expect(observed).toEqual([['Night', 'Sister']]);
    expect(catalog.resolve(nightID)).toBe(before);
    expect(target.adoptedStyleSheets[1]).toBe(sheet);
    expect(catalog.resolve('plugin:demo/palette/refused').id).toBe('system-dark');
    off();
  });

  it('uses last good paint within a lifetime, including in a fresh window, but not across reinstalls', () => {
    const { target, otherSheet, catalog } = context();
    catalog.replace('demo', [family(invalid)], {
      lifetime: 'first',
      lastAccepted: [{ family: family(installed), variants: ['night'] }],
    });
    expect(catalog.resolve(nightID).name).toBe('Night');
    catalog.replace('demo', [family(invalid)], { lifetime: 'second' });
    expect(catalog.resolve(nightID).id).toBe('system-dark');
    expect(target.adoptedStyleSheets).toEqual([otherSheet]);
  });

  it('retires local last-good when a refused variant is removed and re-added between reads', () => {
    const { target, otherSheet, catalog } = context();
    const sisterID = 'plugin:demo/palette/sister';
    catalog.replace('demo', [family(installed, sister)], {
      lifetime: 'live',
      variantLifetimes: { [nightID]: 'first', [sisterID]: 'sibling' },
    });
    const sisterSheet = target.adoptedStyleSheets[2];

    catalog.replace('demo', [family(invalid, sister)], {
      lifetime: 'live',
      variantLifetimes: { [nightID]: 'second', [sisterID]: 'sibling' },
    });
    expect(catalog.resolve(nightID).id).toBe(sisterID);
    expect(catalog.resolve(sisterID).name).toBe('Sister');
    expect(target.adoptedStyleSheets).toEqual([otherSheet, sisterSheet]);
  });

  it('leaves built-ins usable when the document cannot adopt constructed stylesheets', () => {
    const target = document.implementation.createHTMLDocument('Theme');
    Object.defineProperty(target, 'adoptedStyleSheets', { value: undefined });
    const catalog = new ThemeCatalog(target);
    expect(catalog.replace('demo', [family(installed)]).refusals).toMatchObject([
      { id: nightID, issues: [{ code: 'stylesheets_unavailable' }] },
    ]);
    expect(catalog.resolve(nightID).id).toBe('system-dark');
    expect(catalog.resolve('light').id).toBe('light');
  });

  it('refuses malformed selectors while admitting an unchanged built-in palette', () => {
    const { catalog } = context();
    const malformed = { ...installed, id: "night'] { color: red }" };
    const unchanged = { ...installed, colors: {} };
    expect(catalog.replace('demo', [family(malformed, unchanged)]).refusals).toMatchObject([
      { issues: [{ code: 'id_invalid' }] },
    ]);
    expect(catalog.resolve(nightID).id).toBe(nightID);
    expect(catalog.getDefinition(nightID)?.colors).toEqual(catalog.getDefinition('void')?.colors);
  });
});
