import { compileThemeVariant, type CompileThemeFamily } from '@omniviewdev/kit/theme';
import { describe, expect, it } from 'vitest';
import signal from './plugins/fixture/status-pack/themes/signal.theme.json';
import { portableThemeFamily } from './themeExport';

function installedSignal() {
  const result = compileThemeVariant(signal as CompileThemeFamily, 'night', { owner: 'signal' });
  if (!result.ok) {
    throw new Error(JSON.stringify(result.errors));
  }

  return result.definition;
}

const draft = {
  schema: 'omniview.theme/v1',
  contract: 3,
  id: 'portable',
  name: 'Portable',
  description: 'Favorite tones',
  author: { name: 'Theme Author' },
  palette: { indigo: '#496EDF' },
  variants: [
    {
      id: 'night',
      name: 'Custom Night',
      scheme: 'dark',
      extends: 'theme:plugin:signal/signal/night',
      colors: { accent: '{palette.indigo}' },
      syntaxStyle: { 'syntax-key': 'normal' },
    },
    {
      id: 'later',
      name: 'Later',
      scheme: 'dark',
      extends: 'variant:night',
      colors: { 'graph-edge': '#EABA7B' },
      pluginColors: { 'fixture-a-ok': { 'status-crashloop': '#FFC0DE' } },
    },
  ],
} satisfies CompileThemeFamily;

describe('portable user theme', () => {
  it('retains every variant, runtime palette and inherited style without retaining its installed parent', () => {
    const parent = installedSignal();
    const resolveParent = (id: string) => (id === parent.id ? parent : undefined);
    const portable = portableThemeFamily(draft, resolveParent);
    expect(portable).toMatchObject({
      id: draft.id,
      name: draft.name,
      author: draft.author,
      description: draft.description,
    });
    expect(portable.variants).toHaveLength(2);
    for (const variant of portable.variants) {
      expect(variant.extends).toBeUndefined();
      const effective = compileThemeVariant(draft, variant.id, {
        owner: { kind: 'user' },
        resolveParent,
      });
      const installed = compileThemeVariant(portable, variant.id, { owner: 'theme-portable' });
      if (!effective.ok || !installed.ok) {
        throw new Error(`Variant ${variant.id} did not compile`);
      }

      expect(installed.definition).toMatchObject({
        name: effective.definition.name,
        scheme: effective.definition.scheme,
        contrast: effective.definition.contrast,
        colors: effective.definition.colors,
        syntaxStyle: effective.definition.syntaxStyle,
        material: effective.definition.material,
        presets: effective.definition.presets,
        pluginColors: effective.definition.pluginColors,
      });
    }

    expect(portable.variants[0]).toMatchObject({
      colors: { accent: '#496EDF', 'graph-edge': '#8EACC8' },
      syntaxStyle: { 'syntax-comment': 'bold italic', 'syntax-key': 'normal' },
      presets: { shape: 'round' },
      material: 'opaque-only',
      pluginColors: {
        'fixture-a-ok': { 'status-crashloop': '#F3A6E8', 'theme-outline': '#F6CA61' },
      },
    });
    expect(portable.variants[1]).toMatchObject({
      colors: { 'graph-edge': '#EABA7B' },
      pluginColors: {
        'fixture-a-ok': { 'status-crashloop': '#FFC0DE', 'theme-outline': '#F6CA61' },
      },
    });
  });

  it('refuses to export an unreadable control border as a plugin palette', () => {
    const family = {
      ...draft,
      variants: [
        {
          id: 'void-copy',
          name: 'Void Copy',
          scheme: 'dark',
          extends: 'builtin:void',
          colors: { 'border-control': '#191A1C' },
        },
      ],
    } satisfies CompileThemeFamily;
    expect(() => portableThemeFamily(family, () => undefined)).toThrow(
      /void-copy \(border-control \/ bg-island\)/,
    );
  });
});
