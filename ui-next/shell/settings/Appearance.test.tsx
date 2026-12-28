import { ThemeCatalog, ThemeProvider } from '@omniviewdev/kit';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { PropsWithChildren } from 'react';
import { LivePreviewContext, type LivePreview } from '../../livePreview';
import { fakeHost, fakeWindows } from './model/testing';
import { mount, settle, teardown } from './testing';
import SettingsWindow from './window';

const capabilities = vi.hoisted(() => ({ glass: false, translucent: true, forcedOpaque: false }));
vi.mock('../../appearance', () => ({
  useAppearanceCapabilities: () => capabilities,
  useThemePreview: () => undefined,
}));

afterEach(() => {
  Object.assign(capabilities, { glass: false, translucent: true, forcedOpaque: false });
  teardown();
});

const range = (name: string) => screen.getByRole<HTMLInputElement>('slider', { name });
const drag = { pointerId: 4, isPrimary: true, pointerType: 'mouse', button: 0 };
const move = (input: HTMLInputElement, value: number) =>
  fireEvent.input(input, { target: { value: String(value) } });

/** A window's preview sink that records what a row sends it, for the settings it declares live. */
function sink(live: readonly string[]) {
  const calls: Array<readonly [string, ...Array<string | number>]> = [];
  const gestures = new Map<number, string>();
  const value: LivePreview = {
    supports: (setting) => live.includes(setting),
    preview: (setting, percent) => calls.push(['preview', setting, percent]),
    end: (setting) => calls.push(['end', setting]),
    commit: (setting) => {
      if (!live.includes(setting)) {
        return undefined;
      }

      gestures.set(gestures.size + 1, setting);
      return gestures.size;
    },
    release: (gesture, outcome) => calls.push(['release', gestures.get(gesture)!, outcome]),
  };
  const wrapper = ({ children }: PropsWithChildren) => (
    <LivePreviewContext.Provider value={value}>{children}</LivePreviewContext.Provider>
  );
  return { calls, wrapper };
}

describe('Live preview while dragging', () => {
  const material = { 'appearance.windowMaterial': 'translucent' };

  it('previews each step, sends the form nothing until release, then one commit and a release that says it took', async () => {
    const live = sink(['appearance.chromeOpacity']);
    const m = await mount({ values: material, wrapper: live.wrapper });
    const input = range('Window frame opacity');
    fireEvent.pointerDown(input, drag);
    for (const value of [77, 100, 8, 0]) {
      move(input, value);
    }

    expect(live.calls).toEqual(
      [77, 100, 8, 0].map((value) => ['preview', 'appearance.chromeOpacity', value]),
    );
    expect(m.host.calls.commit).toEqual([]);
    fireEvent.pointerUp(input, drag);
    await settle(m.clock);
    expect(m.host.calls.commit).toEqual([{ 'appearance.chromeOpacity': 0 }]);
    expect(live.calls.slice(4)).toEqual([['release', 'appearance.chromeOpacity', 'saved']]);
  });

  it('ends the gesture on Escape, and neither commits nor releases', async () => {
    const live = sink(['appearance.menuOpacity']);
    const m = await mount({ values: material, wrapper: live.wrapper });
    const input = range('Menu and picker opacity');
    fireEvent.pointerDown(input, drag);
    move(input, 22);
    fireEvent.keyDown(input, { key: 'Escape' });
    fireEvent.pointerUp(input, drag);
    expect(live.calls).toEqual([
      ['preview', 'appearance.menuOpacity', 22],
      ['preview', 'appearance.menuOpacity', 90],
      ['end', 'appearance.menuOpacity'],
    ]);
    expect(m.host.calls.commit).toEqual([]);
  });

  it('tells the sink a refused save did not take, so the saved value shows again', async () => {
    const live = sink(['appearance.sheetOpacity']);
    const m = await mount({ values: material, wrapper: live.wrapper });
    m.host.next.commit = async () => {
      throw new Error('disk unavailable');
    };

    move(range('Dialog and sheet opacity'), 40);
    await settle(m.clock);
    expect(live.calls.at(-1)).toEqual(['release', 'appearance.sheetOpacity', 'failed']);
  });

  it('sends the sink nothing for a setting the window does not declare live, and still commits it', async () => {
    const live = sink(['appearance.chromeOpacity']);
    const m = await mount({ values: material, wrapper: live.wrapper });
    const input = range('Sidebar and page opacity');
    fireEvent.pointerDown(input, drag);
    move(input, 50);
    fireEvent.pointerUp(input, drag);
    await settle(m.clock);
    expect(live.calls).toEqual([]);
    expect(m.host.calls.commit).toEqual([{ 'appearance.contentOpacity': 50 }]);
  });
});

describe('Where each background setting shows', () => {
  const surfaces = [
    ['Window frame opacity', /top bar/],
    ['Sidebar and page opacity', /sidebar/],
    ['Menu and picker opacity', /menus/],
    ['Dialog and sheet opacity', /dialogs/],
    ['Window material', /desktop show through/],
  ] as const;

  it('says where each shows on its row, with no reserved lane and no "Saved."', async () => {
    const m = await mount({ values: { 'appearance.windowMaterial': 'translucent' } });
    for (const [, words] of surfaces) {
      expect(screen.getByText(words)).toBeInTheDocument();
    }

    move(range('Sidebar and page opacity'), 40);
    await settle(m.clock);
    expect(screen.queryByText('Saved.')).not.toBeInTheDocument();
  });

  it('opens the picture from an info button, and Escape closes it alone and gives the focus back', async () => {
    const m = await mount({ values: { 'appearance.windowMaterial': 'translucent' } });
    for (const [label, words] of surfaces) {
      const button = screen.getByRole('button', { name: `Where ${label} shows` });
      await m.user.click(button);
      // By selector: the test setup's stand-in for the top layer leaves jsdom believing the popover is shut, which gives it no accessible name.
      const panel = () =>
        document.querySelector(`[role="dialog"][aria-label="Where ${label} shows"]`);
      expect(panel()?.querySelector('svg[role="img"]')?.getAttribute('aria-label')).toMatch(words);
      await m.user.keyboard('{Escape}');
      expect(panel()).toBeNull();
      expect(button).toHaveFocus();
    }

    expect(m.onClose).not.toHaveBeenCalled();
  });
});

describe('Theme', () => {
  it('shows a preview from each built-in palette and checks only the saved ID', async () => {
    const m = await mount({ values: { 'appearance.theme': 'solarized-light' } });
    const group = screen.getByRole('radiogroup', { name: 'Color theme' });
    const builtIn = within(group).getByRole('group', { name: 'Built in' });
    expect(within(group).queryByRole('group', { name: 'Yours' })).not.toBeInTheDocument();
    const radios = within(builtIn).getAllByRole<HTMLInputElement>('radio');
    expect(radios.map((radio) => radio.value)).toEqual([
      'void',
      'dark',
      'light',
      'obsidian',
      'carbon',
      'solarized-dark',
      'solarized-light',
      'high-contrast-dark',
      'high-contrast-light',
    ]);
    for (const radio of radios) {
      expect(radio.closest('label')?.querySelector('[data-ov-theme]')).toHaveAttribute(
        'data-ov-theme',
        radio.value,
      );
    }

    const saved = within(group).getByRole('radio', { name: 'Solarized Light' });
    expect(saved).toHaveAccessibleDescription('Light');
    expect(within(group).getAllByRole('radio', { checked: true })).toEqual([saved]);
    expect(radios.filter((radio) => radio.tabIndex === 0)).toEqual([saved]);
    expect(m.host.calls.commit).toEqual([]);
  });

  it('writes the chosen ID, supports keyboard selection, and returns focus to the host default on reset', async () => {
    const m = await mount();
    const group = within(screen.getByRole('radiogroup', { name: 'Color theme' }));
    await m.user.click(group.getByRole('radio', { name: 'Carbon' }));
    await m.user.keyboard('{End}');
    await settle(m.clock);
    const last = group.getByRole('radio', { name: 'High Contrast Light' });
    expect(last).toBeChecked();
    expect(last).toHaveFocus();
    await m.user.click(last);
    await m.user.click(screen.getByRole('button', { name: 'Reset Color theme to default' }));
    await settle(m.clock);
    const first = group.getByRole('radio', { name: 'Void' });
    expect(first).toBeChecked();
    expect(first).toHaveFocus();
    expect(screen.queryByRole('button', { name: 'Reset Color theme to default' })).toBeNull();
    expect(m.host.calls.validate).toEqual([]);
    expect(m.host.calls.commit).toEqual([
      { 'appearance.theme': 'carbon' },
      { 'appearance.theme': 'high-contrast-light' },
      { 'appearance.theme': 'void' },
    ]);
  });

  it('keeps an unavailable saved theme visible until the host changes it or the user replaces it', async () => {
    const m = await mount({ values: { 'appearance.theme': 'extension/example' } });
    const group = within(screen.getByRole('radiogroup', { name: 'Color theme' }));
    const unavailable = group.getByRole('radio', { name: 'Unavailable: extension/example' });
    expect(unavailable).toBeChecked();
    expect(unavailable).toBeDisabled();
    expect(group.getByRole('radio', { name: 'Void' })).not.toBeChecked();
    act(() => {
      m.host.change('appearance.theme', 'light');
    });
    await settle(m.clock);
    expect(group.getByRole('radio', { name: 'Light' })).toBeChecked();
    expect(group.queryByRole('radio', { name: /Unavailable/ })).toBeNull();
    expect(m.host.calls.commit).toEqual([]);
  });

  it('commits an admitted variant ID through keyboard selection and excludes refused picker entries', async () => {
    vi.stubGlobal(
      'CSSStyleSheet',
      class {
        css = '';
        replaceSync(css: string) {
          this.css = css;
        }
      },
    );
    const target = document.implementation.createHTMLDocument('Theme');
    Object.defineProperty(target, 'adoptedStyleSheets', { value: [], writable: true });
    const catalog = new ThemeCatalog(target);
    try {
      const id = 'plugin:test-pack/ice/night';
      catalog.replace('test-pack', [
        {
          schema: 'omniview.theme/v1',
          contract: 3,
          id: 'ice',
          name: 'Ice & Snow',
          variants: [
            {
              id: 'night',
              name: 'Night',
              extends: 'builtin:void',
              scheme: 'dark',
              colors: { 'border-control': '#808A98', 'fg-secondary': '#98A4B0' },
            },
            { id: 'dusk', name: 'Dusk', extends: 'variant:night', scheme: 'dark' },
            {
              id: 'refused',
              name: 'Refused',
              extends: 'builtin:void',
              scheme: 'dark',
              colors: { fg: '#191A1C' },
            },
          ],
        },
      ]);
      const wrapper = ({ children }: PropsWithChildren) => (
        <ThemeProvider catalog={catalog}>{children}</ThemeProvider>
      );
      const m = await mount({ wrapper });
      const group = within(screen.getByRole('radiogroup', { name: 'Color theme' }));
      const installed = within(group.getByRole('group', { name: 'Installed' }));
      const family = within(installed.getByRole('group', { name: 'Ice & Snow' }));
      expect(family.getByRole('radio', { name: 'Dusk' })).toBeVisible();
      expect(group.queryByRole('radio', { name: 'Refused' })).toBeNull();
      group.getByRole('radio', { name: 'Void' }).focus();
      await m.user.keyboard('{End}');
      await settle(m.clock);
      const chosen = family.getByRole('radio', { name: 'Night' });
      expect(chosen).toHaveFocus();
      expect(chosen).toHaveAccessibleDescription('Dark');
      expect(m.host.calls.commit).toEqual([{ 'appearance.theme': id }]);
      const saved = m.host.values.get('appearance.theme');
      m.unmount();

      const restarted = await mount({ values: { 'appearance.theme': saved }, wrapper });
      const restored = screen.getByRole('radio', { name: 'Night' });
      expect(restored).toBeChecked();
      restored.focus();
      act(() => {
        catalog.replace('test-pack', []);
      });
      expect(screen.getByRole('radiogroup', { name: 'Color theme' })).toHaveAccessibleDescription(
        `Unavailable: ${id}`,
      );
      expect(screen.getByRole('radio', { name: `Unavailable: ${id}` })).toBeChecked();
      expect(screen.getByRole('radio', { name: 'Void' })).toHaveFocus();
      expect(restarted.host.calls.commit).toEqual([]);
    } finally {
      teardown();
      catalog.replace('test-pack', []);
      vi.unstubAllGlobals();
    }
  });

  it('keeps a selected personal theme in Yours and announces its temporary base', async () => {
    vi.stubGlobal(
      'CSSStyleSheet',
      class {
        css = '';

        replaceSync(value: string) {
          this.css = value;
        }
      },
    );
    const target = document.implementation.createHTMLDocument('Theme');
    Object.defineProperty(target, 'adoptedStyleSheets', { value: [], writable: true });
    const catalog = new ThemeCatalog(target);
    const parent = 'plugin:user/ice/night';
    const id = 'user:ice/night';
    const user = { kind: 'user' } as const;
    const variant = {
      id: 'night',
      name: 'Night',
      extends: 'builtin:void',
      scheme: 'dark',
      colors: { 'border-control': '#808A98', 'fg-secondary': '#98A4B0' },
    } as const;
    const family = {
      schema: 'omniview.theme/v1',
      contract: 3,
      id: 'ice',
      name: 'Ice',
      variants: [variant],
    } as const;
    const personal = {
      ...family,
      variants: [{ ...variant, name: 'My Night', extends: `theme:${parent}` as const }],
    };
    const wrapper = ({ children }: PropsWithChildren) => (
      <ThemeProvider catalog={catalog}>{children}</ThemeProvider>
    );
    try {
      catalog.replace('user', [family]);
      catalog.replace(user, [personal]);
      const m = await mount({ wrapper });
      const group = within(screen.getByRole('radiogroup', { name: 'Color theme' }));
      expect(
        within(group.getByRole('group', { name: 'Installed' })).getByRole('radio', {
          name: 'Night',
        }),
      ).toBeVisible();
      const choice = within(group.getByRole('group', { name: 'Yours' })).getByRole('radio', {
        name: 'My Night',
      });
      await m.user.click(choice);
      await settle(m.clock);
      expect(choice).toBeChecked();
      expect(m.host.calls.commit).toEqual([{ 'appearance.theme': id }]);

      act(() => {
        catalog.replace('user', []);
        catalog.replace(user, [personal]);
      });
      expect(choice).toBeChecked();
      expect(choice).toHaveAccessibleDescription(
        'Dark Base theme unavailable. Using Void until it returns.',
      );
      expect(group.getByText('Base theme unavailable. Using Void until it returns.')).toBeVisible();

      act(() => {
        catalog.replace('user', [family]);
        catalog.replace(user, [personal]);
      });
      expect(choice).toBeChecked();
      expect(choice).toHaveAccessibleDescription('Dark');
      expect(group.queryByText(/Base theme unavailable/)).not.toBeInTheDocument();
    } finally {
      teardown();
      vi.unstubAllGlobals();
    }
  });

  it('keeps separate fixed and scheme choices when switching theme mode', async () => {
    const missing = 'plugin:ice/polar/night';
    const m = await mount({
      values: { 'appearance.theme': 'carbon', 'appearance.themeDark': missing },
    });
    const appearance = within(screen.getByRole('region', { name: 'Theme' }));
    const mode = within(appearance.getByRole('radiogroup', { name: 'Theme mode' }));
    const pick = (name: string) => within(appearance.getByRole('radiogroup', { name }));
    expect(mode.getByRole('radio', { name: 'Fixed' })).toBeChecked();
    expect(pick('Color theme').getByRole('radio', { name: 'Carbon' })).toBeChecked();
    expect(appearance.queryByRole('radiogroup', { name: 'Dark theme' })).not.toBeInTheDocument();
    await m.user.type(screen.getByRole('searchbox', { name: 'Search settings' }), 'Dark theme');
    expect(screen.getByText('No matching settings.')).toBeInTheDocument();

    await m.user.click(mode.getByRole('radio', { name: 'Follow system' }));
    await settle(m.clock);
    expect(appearance.queryByRole('radiogroup', { name: 'Color theme' })).not.toBeInTheDocument();
    const dark = pick('Dark theme');
    const light = pick('Light theme');
    expect(dark.getByRole('radio', { name: `Unavailable: ${missing}` })).toBeChecked();
    const hits = within(screen.getByRole('group', { name: 'Search results' }));
    await m.user.click(hits.getByRole('button', { name: /Dark theme/ }));
    expect(dark.getByRole('radio', { name: 'Void' })).toHaveFocus();
    expect(light.getByRole('radio', { name: 'Light' })).toBeChecked();
    expect(dark.queryByRole('radio', { name: 'High Contrast Light' })).not.toBeInTheDocument();
    expect(light.queryByRole('radio', { name: 'High Contrast Dark' })).not.toBeInTheDocument();
    await m.user.click(dark.getByRole('radio', { name: 'Obsidian' }));
    await settle(m.clock);
    await m.user.click(light.getByRole('radio', { name: 'Solarized Light' }));
    await settle(m.clock);

    await m.user.click(mode.getByRole('radio', { name: 'Fixed' }));
    await settle(m.clock);
    expect(pick('Color theme').getByRole('radio', { name: 'Carbon' })).toBeChecked();
    expect(m.host.calls.commit).toEqual([
      { 'appearance.themeMode': 'system' },
      { 'appearance.themeDark': 'obsidian' },
      { 'appearance.themeLight': 'solarized-light' },
      { 'appearance.themeMode': 'fixed' },
    ]);
  });

  it('restores the applied theme after a refused save and describes the error on the group', async () => {
    const m = await mount({ values: { 'appearance.theme': 'obsidian' } });
    m.host.next.commit = () => {
      throw new Error('disk unavailable');
    };

    const group = screen.getByRole('radiogroup', { name: 'Color theme' });
    await m.user.click(within(group).getByRole('radio', { name: 'Dark' }));
    await settle(m.clock);
    expect(within(group).getByRole('radio', { name: 'Obsidian' })).toBeChecked();
    expect(group).toHaveAttribute('aria-invalid', 'true');
    expect(group).toHaveAccessibleDescription(/error/i);
    await m.user.click(within(group).getByRole('radio', { name: 'Solarized Dark' }));
    await settle(m.clock);
    expect(group).not.toHaveAttribute('aria-invalid');
    expect(m.host.values.get('appearance.theme')).toBe('solarized-dark');
  });

  it('keeps the saved theme when its reset is refused, and a later policy lock prevents any choice', async () => {
    const m = await mount({ values: { 'appearance.theme': 'light' } });
    m.host.next.commit = () => {
      throw new Error('disk unavailable');
    };

    await m.user.click(screen.getByRole('button', { name: 'Reset Color theme to default' }));
    await settle(m.clock);
    const group = screen.getByRole('radiogroup', { name: 'Color theme' });
    expect(within(group).getByRole('radio', { name: 'Light' })).toBeChecked();
    expect(group).toHaveAttribute('aria-invalid', 'true');
    const ready = m.session.getState();
    if (ready.phase !== 'ready') {
      throw new Error('Settings not ready');
    }

    act(() => {
      ready.form.setFieldLock('appearance.theme', {
        source: 'managed',
        readonly: false,
        reason: 'Managed by policy.',
      });
    });
    expect(group).toHaveAttribute('aria-disabled', 'true');
    expect(group).toHaveAccessibleDescription(/Managed by policy/);
    await m.user.click(within(group).getByRole('radio', { name: 'Void' }));
    expect(m.host.calls.commit).toEqual([{ 'appearance.theme': 'void' }]);
  });
});

describe('Layout & Text', () => {
  it('draws a segmented choice and a select as the host declares them, and sends just the changed value', async () => {
    const m = await mount();
    const density = within(screen.getByRole('radiogroup', { name: 'Density' }));
    const motion = screen.getByRole('combobox', { name: 'Motion' });
    expect(density.getByRole('radio', { name: 'Comfortable' })).toBeChecked();
    expect(motion).toHaveValue('system');
    expect(screen.getByRole('option', { name: 'Follow system' })).toBeInTheDocument();
    await m.user.click(density.getByRole('radio', { name: 'Compact' }));
    await m.user.selectOptions(motion, 'reduced');
    await settle(m.clock);
    expect(motion).toHaveValue('reduced');
    await m.user.click(screen.getByRole('button', { name: 'Reset Motion to default' }));
    await settle(m.clock);
    expect(motion).toHaveValue('system');
    expect(motion).toHaveFocus();
    expect(m.host.calls.commit).toEqual([
      { 'appearance.density': 'compact' },
      { 'appearance.motion': 'reduced' },
      { 'appearance.motion': 'system' },
    ]);
  });

  it('offers the five sizes the host declares as one choice, sends the chosen host string, and resets independently', async () => {
    const m = await mount({ values: { 'appearance.textSize': '90' } });
    const size = within(screen.getByRole('radiogroup', { name: 'Text size' }));
    expect(
      size
        .getAllByRole('radio')
        .map((radio) => radio.getAttribute('aria-label') ?? radio.closest('label')?.textContent),
    ).toEqual(['80%', '90%', '100%', '110%', '125%']);
    expect(size.getByRole('radio', { name: '90%' })).toBeChecked();
    expect(screen.getByRole('radiogroup', { name: 'Text size' })).toHaveAccessibleDescription(
      /interface, terminal and code editor text/,
    );
    await m.user.click(size.getByRole('radio', { name: '125%' }));
    await settle(m.clock);
    expect(m.host.values.get('appearance.textSize')).toBe('125');
    await m.user.click(screen.getByRole('button', { name: 'Reset Text size to default' }));
    await settle(m.clock);
    expect(size.getByRole('radio', { name: '100%' })).toBeChecked();
    expect(size.getByRole('radio', { name: '100%' })).toHaveFocus();
    expect(m.host.calls.commit).toEqual([
      { 'appearance.textSize': '125' },
      { 'appearance.textSize': '100' },
    ]);
  });

  it('does not change the saved size when the host refuses the choice', async () => {
    const m = await mount();
    const size = within(screen.getByRole('radiogroup', { name: 'Text size' }));
    m.host.next.commit = () => {
      throw new Error('disk unavailable');
    };

    await m.user.click(size.getByRole('radio', { name: '125%' }));
    await settle(m.clock);
    expect(size.getByRole('radio', { name: '100%' })).toBeChecked();
    expect(screen.getByRole('radiogroup', { name: 'Text size' })).toHaveAttribute(
      'aria-invalid',
      'true',
    );
    act(() => {
      m.host.change('appearance.textSize', '110');
    });
    await settle(m.clock);
    expect(size.getByRole('radio', { name: '110%' })).toBeChecked();
    expect(m.host.calls.commit).toEqual([{ 'appearance.textSize': '125' }]);
  });
});

describe('Window material', () => {
  it('keeps unavailable saved choices visible without relabelling the requested material', async () => {
    const m = await mount({
      values: { 'appearance.windowMaterial': 'glass', 'appearance.glassStyle': 'clear' },
    });
    const material = screen.getByRole('combobox', { name: 'Window material' });
    expect(material).toHaveValue('glass');
    expect(screen.getByRole('option', { name: 'Liquid Glass' })).toBeDisabled();
    expect(
      within(screen.getByRole('radiogroup', { name: 'Glass style' })).getByRole('radio', {
        name: 'Clear',
      }),
    ).toBeChecked();
    expect(range('Sidebar and page opacity')).not.toHaveAttribute('aria-disabled');
    expect(m.host.calls.commit).toEqual([]);
  });

  it('shows the glass style only for glass, and keeps the four percentages through a change of material', async () => {
    capabilities.glass = true;
    const m = await mount();
    const material = screen.getByRole('combobox', { name: 'Window material' });
    const surfaces = within(screen.getByRole('region', { name: 'Opacity' }));
    const percentages = () =>
      surfaces.getAllByRole<HTMLInputElement>('slider').map((input) => input.valueAsNumber);
    expect(screen.queryByRole('radiogroup', { name: 'Glass style' })).not.toBeInTheDocument();
    expect(percentages()).toEqual([62, 94, 90, 96]);
    await m.user.selectOptions(material, 'glass');
    await settle(m.clock);
    await m.user.click(
      within(screen.getByRole('radiogroup', { name: 'Glass style' })).getByRole('radio', {
        name: 'Clear',
      }),
    );
    await m.user.selectOptions(material, 'opaque');
    await settle(m.clock);
    expect(screen.queryByRole('radiogroup', { name: 'Glass style' })).not.toBeInTheDocument();
    expect(percentages()).toEqual([62, 94, 90, 96]);
    expect(m.host.calls.commit).toEqual([
      { 'appearance.windowMaterial': 'glass' },
      { 'appearance.glassStyle': 'clear' },
      { 'appearance.windowMaterial': 'opaque' },
    ]);
  });

  it('locks the opacity sliders while the window material is opaque, and frees them for translucent and glass', async () => {
    const m = await mount();
    for (const name of [
      'Window frame opacity',
      'Sidebar and page opacity',
      'Menu and picker opacity',
      'Dialog and sheet opacity',
    ]) {
      expect(range(name)).toHaveAttribute('aria-disabled', 'true');
    }

    const input = range('Sidebar and page opacity');
    move(input, 20);
    expect(m.host.calls.commit).toEqual([]);
    teardown();
    for (const material of ['translucent', 'glass']) {
      await mount({ values: { 'appearance.windowMaterial': material } });
      expect(range('Sidebar and page opacity')).not.toHaveAttribute('aria-disabled', 'true');
      teardown();
    }
  });

  it('honors a system opacity override without a preference write', async () => {
    capabilities.forcedOpaque = true;
    const m = await mount({
      values: { 'appearance.windowMaterial': 'translucent', 'appearance.contentOpacity': 79 },
    });
    const input = range('Sidebar and page opacity');
    expect(input).toHaveAttribute('aria-disabled', 'true');
    expect(input.valueAsNumber).toBe(79);
    move(input, 20);
    expect(input.valueAsNumber).toBe(79);
    expect(m.host.calls.commit).toEqual([]);
  });

  it('previews in one slider and sends one changed integer only on release', async () => {
    const m = await mount({ values: { 'appearance.windowMaterial': 'translucent' } });
    const state = m.session.getState();
    if (state.phase !== 'ready') {
      throw new Error('Settings not ready');
    }

    const before = state.form.getSnapshot();
    const input = range('Window frame opacity');
    fireEvent.pointerDown(input, drag);
    for (const value of [77, 100, 8, 0]) {
      move(input, value);
    }

    expect(input).toHaveAttribute('aria-valuetext', '0%');
    expect(state.form.getSnapshot()).toBe(before);
    expect(m.host.calls.commit).toEqual([]);
    fireEvent.pointerUp(input, drag);
    await settle(m.clock);
    expect(m.host.calls.validate).toEqual([]);
    expect(m.host.calls.commit).toEqual([{ 'appearance.chromeOpacity': 0 }]);
    expect(input.valueAsNumber).toBe(0);
  });

  it('takes the latest committed value on Escape during a drag, without closing Settings or sending a change', async () => {
    const m = await mount({ values: { 'appearance.windowMaterial': 'translucent' } });
    const input = range('Menu and picker opacity');
    fireEvent.pointerDown(input, drag);
    move(input, 22);
    act(() => {
      m.host.change('appearance.menuOpacity', 76);
    });
    await settle(m.clock);
    expect(input.valueAsNumber).toBe(22);
    fireEvent.keyDown(input, { key: 'Escape' });
    fireEvent.pointerUp(input, drag);
    expect(input.valueAsNumber).toBe(76);
    expect(m.host.calls.commit).toEqual([]);
    expect(m.onClose).not.toHaveBeenCalled();
  });

  it('cancels an unfinished native-window gesture on host hide, even without a document visibility event', async () => {
    const host = fakeHost({ 'appearance.windowMaterial': 'translucent' });
    const windows = fakeWindows({
      requestId: 1,
      target: '/settings?category=appearance',
      visible: true,
    });
    render(<SettingsWindow client={host.client} windows={windows.client} />);
    const input = await screen.findByRole<HTMLInputElement>('slider', {
      name: 'Dialog and sheet opacity',
    });
    fireEvent.pointerDown(input, drag);
    move(input, 42);
    expect(input.valueAsNumber).toBe(42);
    await act(async () => {
      windows.emit({ ...windows.state, visible: false });
    });
    await act(async () => {
      windows.emit({ ...windows.state, visible: true });
    });
    fireEvent.pointerUp(document.body, drag);
    expect(range('Dialog and sheet opacity').valueAsNumber).toBe(96);
    expect(host.calls.commit).toEqual([]);
  });

  it('rolls a refused adjustment back and shows the error instead of presenting it as saved', async () => {
    const m = await mount({ values: { 'appearance.windowMaterial': 'translucent' } });
    m.host.next.commit = async () => {
      throw new Error('disk unavailable');
    };

    const input = range('Sidebar and page opacity');
    move(input, 40);
    await settle(m.clock);
    expect(m.host.calls.commit).toEqual([{ 'appearance.contentOpacity': 40 }]);
    expect(input.valueAsNumber).toBe(94);
    expect(input).toHaveAttribute('aria-invalid', 'true');
    move(input, 100);
    await settle(m.clock);
    expect(input.valueAsNumber).toBe(100);
    expect(input).not.toHaveAttribute('aria-invalid');
  });

  it('resets the six material preferences in one write, including inactive sliders, without resetting layout', async () => {
    const m = await mount({
      values: {
        'appearance.contentOpacity': 48,
        'appearance.glassStyle': 'clear',
        'appearance.density': 'compact',
      },
    });
    const reset = screen.getByRole('button', { name: 'Reset material settings' });
    await m.user.click(reset);
    await settle(m.clock);
    expect(m.host.calls.commit).toEqual([
      {
        'appearance.windowMaterial': 'opaque',
        'appearance.glassStyle': 'regular',
        'appearance.chromeOpacity': 62,
        'appearance.contentOpacity': 94,
        'appearance.menuOpacity': 90,
        'appearance.sheetOpacity': 96,
      },
    ]);
    expect(range('Sidebar and page opacity').valueAsNumber).toBe(94);
    expect(screen.getByRole('radio', { name: 'Compact' })).toBeChecked();
    expect(reset).toHaveAttribute('aria-disabled', 'true');
  });
});
