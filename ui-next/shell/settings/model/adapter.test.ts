import { describe, expect, it } from 'vitest';
import { compileSchema } from '../../core/fields';
import { modelOf, sectionId } from './adapter';
import { category, hostSnapshot, setting } from './testing';
import type { HostSnapshot } from './types';

// The adapter reads what the host's settings service declares and writes the form model's schema, so that the Settings sheet draws each field by its kind and nothing is a hand-written form. These tests
// read the host's own categories as the Go side declares them today (`testing.ts`) and the cases that a plugin's or a newer host's snapshot would add.

const REAL = hostSnapshot({}, { 'telemetry.endpoint_header': true });
const model = modelOf(REAL);
const kindOf = (id: string): string | undefined =>
  model.schema.sections.flatMap((section) => section.fields).find((field) => field.id === id)?.kind;
const fieldOf = (id: string) =>
  model.schema.sections.flatMap((section) => section.fields).find((field) => field.id === id);

describe('the pages', () => {
  it('are the host categories by their declared order, not the alphabetical order the host sends', () => {
    expect(model.pages.map((page) => page.id)).toEqual([
      'appearance',
      'general',
      'editor',
      'terminal',
      'telemetry',
      'developer',
    ]);
  });

  it('say what the host says: its label, its description and its glyph name', () => {
    expect(model.pages.find((page) => page.id === 'developer')).toMatchObject({
      title: 'Advanced',
      description: '',
      icon: 'LuBeaker',
    });
  });

  it('sort pages of equal order by label, and carry the parent, keywords and custom page a category declares', () => {
    const one = (id: string, label: string, meta = {}) =>
      category(id, label, '', '', [setting('on', 'toggle', 'On', '', true)], {
        order: 1000,
        ...meta,
      });
    const snapshot: HostSnapshot = {
      categories: {
        ...REAL.categories,
        zeta: one('zeta', 'Zeta'),
        alpha: one('alpha', 'Alpha', {
          parent: 'zeta',
          keywords: ['first', ''],
          page: 'plugin:x',
          pageOnly: true,
        }),
      },
    };
    const pages = modelOf(snapshot).pages;
    expect(pages.map((page) => page.id)).toEqual([
      'appearance',
      'general',
      'editor',
      'terminal',
      'telemetry',
      'developer',
      'alpha',
      'zeta',
    ]);
    expect(pages.find((page) => page.id === 'alpha')).toMatchObject({
      parent: 'zeta',
      order: 1000,
      keywords: ['first'],
      page: 'plugin:x',
      pageOnly: true,
    });
  });

  it('list the settings of a page by declared order, then by label', () => {
    const fields = model.pages.find((page) => page.id === 'terminal')?.fields ?? [];
    expect(fields).toEqual([
      'terminal.defaultShell',
      'terminal.remoteShells',
      'terminal.shellIntegration',
      'terminal.theme',
      'terminal.fontFamily',
      'terminal.fontSize',
      'terminal.lineHeight',
      'terminal.cursorStyle',
      'terminal.blinkingCursor',
      'terminal.scrollback',
      'terminal.copyOnSelect',
      'terminal.multiLinePasteWarning',
      'terminal.macOptionIsMeta',
      'terminal.bell',
      'terminal.confirmOnExit',
      'terminal.wordSeparators',
      'terminal.gpuAcceleration',
    ]);
    const ordered = modelOf({
      categories: {
        x: category('x', 'X', '', '', [
          setting('b', 'toggle', 'B', '', true, { order: 1 }),
          setting('a', 'toggle', 'A', '', true, { order: 2 }),
          setting('c', 'toggle', 'C', '', true, { order: 2 }),
        ]),
      },
    });
    expect(ordered.pages[0]?.fields).toEqual(['x.b', 'x.a', 'x.c']);
  });

  it('draw the opt-out of the shell integration as a switch that is on until it is turned off: a toggle the host declares in the terminal category', () => {
    expect(
      model.schema.sections
        .find((section) => section.id === 'terminal/shell')
        ?.fields.find((field) => field.id === 'terminal.shellIntegration'),
    ).toMatchObject({ kind: 'boolean', label: 'Shell integration', default: true });
    expect(model.initial['terminal.shellIntegration']).toBe(true);
  });

  it('are sections of one schema, and the schema compiles with nothing left out', () => {
    const compiled = compileSchema(model.schema);
    expect(compiled.ok).toBe(true);
    expect(compiled.ok ? compiled.problems : []).toEqual([]);
    expect(model.schema.sections.map((section) => section.id)).toEqual([
      'appearance/theme',
      'appearance/layout-text',
      'appearance/window-material',
      'appearance/opacity',
      'appearance/accessibility',
      'general/language-region',
      'general/startup',
      'general/updates',
      'general/metrics',
      'editor/appearance',
      'editor/font',
      'editor/code-editing',
      'editor/gutter',
      'editor/minimap',
      'terminal/shell',
      'terminal/appearance',
      'terminal/cursor',
      'terminal/behavior',
      'terminal/performance',
      'telemetry/sharing',
      'telemetry/export',
      'developer/general',
      'developer/diagnostics',
      'developer/profiling',
      'developer/marketplace',
      'developer/toolchain',
    ]);
  });

  it('have no page without a field: a category whose settings cannot be drawn is not offered', () => {
    const only = category('custom', 'Custom', '', '', [setting('x', 'datetime', 'When', '', '')]);
    expect(modelOf({ categories: { custom: only } }).pages).toEqual([]);
  });
});

describe('a field is the id a commit takes, and its kind follows what the host declares', () => {
  it('is category.setting', () => {
    expect(
      model.pages.flatMap((page) => page.fields).every((id) => /^[a-z]+\.[A-Za-z_]+$/.test(id)),
    ).toBe(true);
    expect(fieldOf('editor.fontSize')).toBeDefined();
  });

  it("draws text with options as a select, with the host's words", () => {
    expect(kindOf('general.language')).toBe('select');
    expect(fieldOf('general.language')?.options).toEqual([
      { value: 'en', label: 'English', description: '' },
      { value: 'es', label: 'Spanish', description: '' },
    ]);
  });

  it('draws a whole number as a number that must be whole, and a toggle as a boolean', () => {
    expect(fieldOf('editor.fontSize')).toMatchObject({
      kind: 'number',
      constraints: { integer: true },
    });
    expect(kindOf('editor.folding')).toBe('boolean');
  });

  it('draws a float as a number that may have a fraction', () => {
    const one = modelOf({
      categories: { x: category('x', 'X', '', '', [setting('ratio', 'float', 'Ratio', '', 1.5)]) },
    });
    const field = one.schema.sections[0]?.fields[0];
    expect(field).toMatchObject({ kind: 'number' });
    expect(field?.constraints?.integer).toBeUndefined();
  });

  it('renders only the four declared surface percentages as bounded sliders, not remotely checked typed numbers', () => {
    for (const [key, value] of [
      ['chromeOpacity', 62],
      ['contentOpacity', 94],
      ['menuOpacity', 90],
      ['sheetOpacity', 96],
    ] as const) {
      const field = fieldOf(`appearance.${key}`);
      expect(field).toMatchObject({
        kind: 'number',
        display: 'slider',
        unit: '%',
        constraints: { integer: true, max: 100 },
        default: value,
      });
      expect(field?.validate).toBeUndefined();
    }

    expect(fieldOf('terminal.fontSize')?.display).toBeUndefined();
  });

  it('does not synthesize material settings in hosts that do not declare them', () => {
    const appearance = category('appearance', 'Appearance', 'Host appearance', '', [
      setting('density', 'text', 'Density', '', 'compact'),
    ]);
    const older = modelOf({ categories: { appearance } });
    expect(older.pages[0]).toMatchObject({
      description: 'Host appearance',
      fields: ['appearance.density'],
    });
    expect(older.schema.sections[0]?.fields).toHaveLength(1);
  });

  it('draws text that picks a file as a path, in the code face, and plain text as text', () => {
    expect(fieldOf('developer.gopath')).toMatchObject({
      kind: 'path',
      mono: true,
      constraints: { pathKind: 'file' },
    });
    expect(kindOf('developer.registry_url')).toBe('text');
    expect(fieldOf('developer.registry_url')?.mono).toBeUndefined();
  });

  it('says a folder when the host allows folders', () => {
    const folder = setting('dir', 'text', 'Folder', '', '', {
      fileSelection: {
        enabled: true,
        allowFolders: true,
        multiple: false,
        relative: false,
        extensions: [],
      },
    });
    expect(
      modelOf({ categories: { x: category('x', 'X', '', '', [folder]) } }).schema.sections[0]
        ?.fields[0],
    ).toMatchObject({ kind: 'path', constraints: { pathKind: 'directory' } });
  });

  it('carries the label, the description as help, the default and a restart', () => {
    expect(fieldOf('developer.pprof_port')).toMatchObject({
      label: 'Profiling port',
      help: 'Local pprof port after restarting Omniview. Use 0 to select an available port.',
      default: 6060,
      restart: true,
    });
    expect(fieldOf('developer.show_feature_channels')?.restart).toBeUndefined();
  });

  it('is asked of the host when it is typed (text, path, number) and never when it is chosen', () => {
    expect(fieldOf('developer.pprof_port')?.validate).toEqual({ remote: 'host' });
    expect(fieldOf('developer.gopath')?.validate).toEqual({ remote: 'host' });
    expect(fieldOf('developer.registry_url')?.validate).toEqual({ remote: 'host' });
    expect(fieldOf('editor.folding')?.validate).toBeUndefined();
    expect(fieldOf('general.language')?.validate).toBeUndefined();
    expect(fieldOf('telemetry.endpoint_header')?.validate).toBeUndefined();
  });
});

describe('what is not drawn, and why', () => {
  const reason = (id: string): string | undefined =>
    model.notDrawn.find((entry) => entry.id === id)?.reason;

  it('draws the theme through its declared editor, with its declared condition, and the declared controls', () => {
    expect(fieldOf('appearance.theme')).toMatchObject({
      kind: 'text',
      editor: 'host:theme-picker',
      group: 'theme',
      default: 'void',
      visibleWhen: { field: 'appearance.themeMode', notEquals: 'system' },
    });
    expect(fieldOf('appearance.theme')?.validate).toBeUndefined();
    expect(fieldOf('appearance.themeDark')).toMatchObject({
      editor: 'host:theme-picker',
      visibleWhen: { field: 'appearance.themeMode', equals: 'system' },
    });
    expect(fieldOf('appearance.density')).toMatchObject({ kind: 'select', display: 'segmented' });
    expect(fieldOf('appearance.textSize')).toMatchObject({
      kind: 'select',
      display: 'segmented',
      default: '100',
    });
    expect(model.pages.find((page) => page.id === 'appearance')?.fields).toEqual([
      'appearance.themeMode',
      'appearance.theme',
      'appearance.themeDark',
      'appearance.themeLight',
      'appearance.density',
      'appearance.textSize',
      'appearance.tabLabels',
      'appearance.windowMaterial',
      'appearance.glassStyle',
      'appearance.chromeOpacity',
      'appearance.contentOpacity',
      'appearance.menuOpacity',
      'appearance.sheetOpacity',
      'appearance.motion',
      'appearance.reduceTransparency',
    ]);
  });

  it('nests a group in its parent group, after it, one level deeper', () => {
    const sections = model.schema.sections.filter((section) =>
      section.id?.startsWith('appearance/'),
    );
    expect(
      sections.map((section) => [section.id, section.label, section.parent, section.depth]),
    ).toEqual([
      [sectionId('appearance', 'theme'), 'Theme', undefined, 1],
      [sectionId('appearance', 'layout-text'), 'Layout & Text', undefined, 1],
      [sectionId('appearance', 'window-material'), 'Window Material', undefined, 1],
      [
        sectionId('appearance', 'opacity'),
        'Opacity',
        sectionId('appearance', 'window-material'),
        2,
      ],
      [sectionId('appearance', 'accessibility'), 'Accessibility', undefined, 1],
    ]);
  });

  it('maps the declared metadata: slider bounds and unit, a condition with its reason, and the groups the setting names', () => {
    expect(fieldOf('appearance.menuOpacity')).toMatchObject({
      kind: 'number',
      display: 'slider',
      unit: '%',
      constraints: { integer: true, max: 100 },
      default: 90,
      group: 'opacity',
    });
    expect(fieldOf('appearance.menuOpacity')?.validate).toBeUndefined();
    expect(fieldOf('appearance.glassStyle')?.visibleWhen).toEqual({
      field: 'appearance.windowMaterial',
      equals: 'glass',
    });
    expect(fieldOf('developer.pprof_port')?.enabledWhen).toMatchObject({
      any: [{ field: 'developer.pprof_enabled' }, { field: 'developer.plugin_pprof_enabled' }],
      reason: 'Turn on host or plugin profiling to set a port.',
    });
    expect(fieldOf('terminal.fontSize')?.display).toBeUndefined();
  });

  it('leaves out a setting whose editor a page draws itself, and keeps the others', () => {
    expect(kindOf('terminal.nativeApplication')).toBeUndefined();
    expect(model.notDrawn).toContainEqual({
      id: 'terminal.nativeApplication',
      reason: 'elsewhere',
    });
  });

  it("draws the switch of every extension before the developer page, and leaves out the list of the ones turned off: for the host, and for nobody else's setting of that name", () => {
    const extensions = category(
      'extensions',
      'Extensions',
      "What plugins add to other plugins' pages",
      'LuPuzzle',
      [
        setting(
          'enabled',
          'toggle',
          'Plugin extensions',
          'Let plugins add tabs, menu items, sections and pages to other plugins.',
          true,
        ),
        setting(
          'disabled',
          'text',
          'Turned-off extensions',
          'Managed on the Extensions page.',
          '[]',
          { editor: 'host:extensions-disabled' },
        ),
      ],
      { order: 70 },
    );
    const one = modelOf({ categories: { ...REAL.categories, extensions } });
    expect(one.pages.map((page) => page.id)).toEqual([
      'appearance',
      'general',
      'editor',
      'terminal',
      'extensions',
      'telemetry',
      'developer',
    ]);
    expect(one.pages.find((page) => page.id === 'extensions')).toMatchObject({
      title: 'Extensions',
      icon: 'LuPuzzle',
      fields: ['extensions.enabled'],
    });
    expect(
      one.schema.sections.find((section) => section.id === 'extensions')?.fields[0],
    ).toMatchObject({ kind: 'boolean', label: 'Plugin extensions', default: true });
    expect(one.initial['extensions.disabled']).toBeUndefined();
    expect(one.notDrawn).toContainEqual({ id: 'extensions.disabled', reason: 'elsewhere' });
    const theirs = modelOf(
      {
        categories: {
          plugin: category('plugin', 'Acme', '', '', [
            setting('extensions.disabled', 'text', 'Their own list', '', 'a'),
          ]),
        },
      },
      { kind: 'plugin', pluginId: 'acme' },
    );
    expect(theirs.pages[0]?.fields).toEqual(['extensions.disabled']);
    expect(theirs.notDrawn).toEqual([]);
  });

  it('offers the resource visual editor without exposing its saved configuration as a field', () => {
    const resourceVisuals = category(
      'resourceVisuals',
      'Resource Visuals',
      '',
      'paintbrush',
      [
        setting('configuration', 'text', 'Resource visual configuration', '', '{"version":1}', {
          editor: 'host:resource-visuals',
        }),
      ],
      { order: 20, parent: 'appearance' },
    );
    const visualModel = modelOf({ categories: { ...REAL.categories, resourceVisuals } });
    expect(visualModel.pages.slice(0, 3).map((page) => page.id)).toEqual([
      'appearance',
      'resourceVisuals',
      'general',
    ]);
    expect(visualModel.pages[1]).toMatchObject({ parent: 'appearance', order: 20 });
    expect(visualModel.pages[1]?.fields).toEqual([]);
    expect(visualModel.initial['resourceVisuals.configuration']).toBeUndefined();
  });

  it('offers the layout page with its one command and without the document as a field', () => {
    const layout = category(
      'layout',
      'Layout',
      '',
      'LuLayoutTemplate',
      [
        setting('document', 'text', 'Layout', '', '{"version":1,"revision":0}', {
          editor: 'host:layout',
        }),
      ],
      { order: 25 },
    );
    const layoutModel = modelOf({ categories: { ...REAL.categories, layout } });
    expect(layoutModel.pages.map((page) => page.id)).toContain('layout');
    expect(layoutModel.pages.find((page) => page.id === 'layout')).toMatchObject({
      title: 'Layout',
      icon: 'LuLayoutTemplate',
      fields: [],
    });
    expect(layoutModel.initial['layout.document']).toBeUndefined();
    expect(layoutModel.notDrawn).toContainEqual({ id: 'layout.document', reason: 'elsewhere' });
    const theirs = modelOf(
      {
        categories: {
          plugin: category('plugin', 'Acme', '', '', [
            setting('document', 'text', 'Their own', '', 'a'),
          ]),
        },
      },
      { kind: 'plugin', pluginId: 'acme' },
    );
    expect(theirs.pages[0]?.fields).toEqual(['document']);
  });

  it("leaves out a setting that is for developers: none of the host's core settings is, and no flag says developer mode is on here", () => {
    const dev = setting('hidden', 'toggle', 'Hidden', '', false, { devOnly: true });
    const one = modelOf({
      categories: {
        x: category('x', 'X', '', '', [dev, setting('shown', 'toggle', 'Shown', '', false)]),
      },
    });
    expect(one.pages[0]?.fields).toEqual(['x.shown']);
    expect(one.notDrawn).toContainEqual({ id: 'x.hidden', reason: 'developer' });
  });

  it('draws a multiple choice with its options and a colour, and leaves out a multiple choice without options, date and time and a type it does not know', () => {
    const settings = [
      setting('a', 'multiselect', 'A', '', [], { options: [{ value: 'x', label: 'X' }] }),
      setting('b', 'color', 'B', '', '#ffffff'),
      setting('f', 'multiselect', 'F', '', []),
      setting('c', 'datetime', 'C', '', ''),
      setting('d', 'quaternion', 'D', '', ''),
      setting('e', 'toggle', 'E', '', true),
    ];
    const one = modelOf({ categories: { x: category('x', 'X', '', '', settings) } });
    expect(one.pages[0]?.fields).toEqual(['x.a', 'x.b', 'x.e']);
    expect(one.schema.sections[0]?.fields.map((field) => field.kind)).toEqual([
      'multiselect',
      'color',
      'boolean',
    ]);
    expect(one.notDrawn.map((entry) => [entry.id, entry.reason])).toEqual([
      ['x.f', 'type'],
      ['x.c', 'type'],
      ['x.d', 'type'],
    ]);
  });

  it('leaves out an option whose value is not a text, a number or a switch, and a select with none left is plain text', () => {
    const odd = setting('mode', 'text', 'Mode', '', 'a', {
      options: [{ value: { x: 1 }, label: 'Object' }],
    });
    expect(
      modelOf({ categories: { x: category('x', 'X', '', '', [odd]) } }).schema.sections[0]
        ?.fields[0],
    ).toMatchObject({ kind: 'text' });
  });
});

describe("secrets: drawn from the host's own fact that one is stored, and from nothing else", () => {
  it('draws a sensitive setting as a secret, with no value and no default', () => {
    expect(fieldOf('telemetry.endpoint_header')).toMatchObject({
      kind: 'secret',
      sensitive: true,
      label: 'Auth header',
    });
    expect(fieldOf('telemetry.endpoint_header')?.default).toBeUndefined();
    expect(model.initial['telemetry.endpoint_header']).toBeUndefined();
  });

  it("says for each whether one is saved, from the snapshot's stored fact", () => {
    expect(model.presence).toEqual({ 'telemetry.endpoint_header': true });
    expect(modelOf(hostSnapshot()).presence).toEqual({ 'telemetry.endpoint_header': false });
  });

  it('does not draw a secret the host does not say anything about: it would be a guess (a host older than the fact)', () => {
    const old: HostSnapshot = { categories: REAL.categories };
    const one = modelOf(old);
    expect(one.pages.find((page) => page.id === 'telemetry')?.fields).not.toContain(
      'telemetry.endpoint_header',
    );
    expect(one.notDrawn).toContainEqual({ id: 'telemetry.endpoint_header', reason: 'presence' });
    expect(one.presence).toEqual({});
  });

  it('never holds a value of a secret, whatever the snapshot carries by mistake', () => {
    const leaky = hostSnapshot({}, { 'telemetry.endpoint_header': true });
    const category = leaky.categories.telemetry;
    const sneaky = {
      ...leaky,
      categories: {
        ...leaky.categories,
        telemetry: {
          ...category!,
          settings: {
            ...category!.settings,
            endpoint_header: {
              ...category!.settings.endpoint_header!,
              value: 'sk-live-SENTINEL',
              default: 'sk-live-SENTINEL',
            },
          },
        },
      },
    };
    expect(JSON.stringify(modelOf(sneaky))).not.toContain('sk-live-SENTINEL');
  });
});

describe('the values', () => {
  it("start from the host's values, by id", () => {
    const one = modelOf(
      hostSnapshot({
        'editor.fontSize': 14,
        'terminal.defaultShell': '/bin/bash',
        'telemetry.level': 'all',
      }),
    );
    expect(one.initial['editor.fontSize']).toBe(14);
    expect(one.initial['terminal.defaultShell']).toBe('/bin/bash');
    expect(one.initial['telemetry.level']).toBe('all');
    expect(one.initial['editor.folding']).toBe(true);
  });

  it('say which settings wait for a restart, from the host', () => {
    const snapshot = hostSnapshot();
    const developer = snapshot.categories.developer!;
    const marked: HostSnapshot = {
      ...snapshot,
      categories: {
        ...snapshot.categories,
        developer: {
          ...developer,
          settings: {
            ...developer.settings,
            pprof_port: { ...developer.settings.pprof_port!, pendingRestart: true },
          },
        },
      },
    };
    expect(modelOf(marked).pendingRestart).toEqual(['developer.pprof_port']);
    expect(modelOf(snapshot).pendingRestart).toEqual([]);
  });

  it('keep a value of the wrong type out of the form rather than guessing: the field starts from its default', () => {
    const wrong = hostSnapshot({ 'editor.fontSize': 'big' });
    expect(modelOf(wrong).initial['editor.fontSize']).toBeUndefined();
  });
});

describe('a plugin snapshot', () => {
  const scope = { kind: 'plugin', pluginId: 'profile.a' } as const;

  it('uses the opaque map key, not the category or a separately declared id, without host-only presentations', () => {
    const ordinary = setting('not-the-key', 'text', 'Provider theme', '', 'local');
    const plugin = {
      ...category('plugin', 'Plugin', '', '', []),
      settings: {
        'appearance.theme': ordinary,
        'terminal.nativeApplication': ordinary,
        'limits.cpu.soft': { ...ordinary, label: '' },
      },
    };
    const one = modelOf({ categories: { plugin } }, scope);
    expect(one.pages).toHaveLength(1);
    expect(one.pages[0]?.fields).toEqual([
      'limits.cpu.soft',
      'appearance.theme',
      'terminal.nativeApplication',
    ]);
    expect(one.schema.sections[0]?.fields[1]).toMatchObject({
      kind: 'text',
      validate: { remote: 'host' },
    });
    expect(one.schema.sections[0]?.fields[1]?.display).toBeUndefined();
    expect(one.schema.sections[0]?.fields[0]?.label).toBe('limits.cpu.soft');
    expect(one.initial).toEqual({
      'appearance.theme': 'local',
      'terminal.nativeApplication': 'local',
      'limits.cpu.soft': 'local',
    });
  });

  it('preserves text arrays, including an empty multi-file picker, and never exposes mixed or sensitive arrays as text', () => {
    const fileSelection = { enabled: true, multiple: true, allowFolders: false, relative: false };
    const paths = setting('contexts.files', 'text', 'Configuration files', '', [], {
      fileSelection,
    });
    const list = setting('labels', 'text', 'Labels', '', ['one', 'two']);
    const plugin = category('plugin', 'Plugin', '', '', [
      paths,
      list,
      { ...paths, id: 'mixed', value: [false] },
      { ...list, id: 'secret', sensitive: true, value: ['secret-array-marker'] },
    ]);
    const one = modelOf({ categories: { plugin } }, scope);
    expect(one.pages[0]?.fields).toEqual(['contexts.files', 'labels']);
    expect(one.schema.sections[0]?.fields[0]).toMatchObject({
      kind: 'list',
      mono: true,
      constraints: { item: 'path' },
      default: [],
    });
    expect(one.initial).toEqual({ 'contexts.files': [], labels: ['one', 'two'] });
    expect(JSON.stringify(one)).not.toContain('secret-array-marker');
  });

  it('discards sensitive values, defaults, options and file metadata; it never invents a stored fact', () => {
    const marker = 'never-send-this-to-search';
    const leaky = {
      ...setting('token', 'text', 'API key', '', ''),
      value: marker,
      default: marker,
      sensitive: true,
      options: [{ value: marker, label: marker }],
      fileSelection: {
        enabled: true,
        allowFolders: false,
        extensions: [marker],
        multiple: false,
        relative: false,
      },
    };
    const plugin = category('plugin', 'Plugin', '', '', [
      leaky,
      { ...leaky, type: 'password', sensitive: false, id: 'password' },
      { ...leaky, type: 'integer', id: 'pin', value: 123456, default: 123456 },
    ]);
    const one = modelOf({ categories: { plugin } }, scope);
    expect(one.pages).toEqual([]);
    expect(one.initial).toEqual({});
    expect(one.presence).toEqual({});
    expect(JSON.stringify(one)).not.toContain(marker);
    expect(JSON.stringify(one)).not.toContain('123456');
  });
});

const opts = (...pairs: ReadonlyArray<readonly [string, string]>) =>
  pairs.map(([value, label]) => ({ value, label, description: '' }));

describe('declared metadata', () => {
  const one = (settings: Array<ReturnType<typeof setting>>, meta = {}) =>
    modelOf({ categories: { x: category('x', 'X', '', '', settings, meta) } });
  const find = (model: ReturnType<typeof one>, id: string) =>
    model.schema.sections.flatMap((section) => section.fields).find((field) => field.id === id);

  it('maps a condition over sibling settings to the local ids, and drops one it cannot evaluate', () => {
    const model = one(
      [
        setting('on', 'toggle', 'On', '', true),
        setting('mode', 'text', 'Mode', '', 'a', { options: opts(['a', 'A'], ['b', 'B']) }),
        setting('token', 'password', 'Token', '', '', { sensitive: true }),
        setting('name', 'text', 'Name', '', ''),
        setting('p', 'toggle', 'P', '', true, {
          visibleWhen: {
            all: [
              { setting: 'on' },
              {
                any: [
                  { setting: 'mode', equals: 'a' },
                  { setting: 'name', truthy: false },
                ],
              },
            ],
          },
        }),
        setting('q', 'toggle', 'Q', '', true, {
          visibleWhen: { setting: 'ghost', equals: 1 },
          enabledWhen: { setting: 'token', truthy: true },
        }),
        setting('r', 'toggle', 'R', '', true, {
          enabledWhen: { setting: 'mode', notEquals: 'b' },
          disabledReason: 'Not with B.',
        }),
      ],
      {},
    );
    expect(find(model, 'x.p')?.visibleWhen).toEqual({
      all: [
        { field: 'x.on', equals: true },
        {
          any: [
            { field: 'x.mode', equals: 'a' },
            { field: 'x.name', empty: true },
          ],
        },
      ],
    });
    expect(find(model, 'x.q')?.visibleWhen).toBeUndefined();
    expect(find(model, 'x.r')?.enabledWhen).toEqual({
      field: 'x.mode',
      notEquals: 'b',
      reason: 'Not with B.',
    });
    expect(compileSchema(model.schema).ok).toBe(true);
  });

  it('judges a select that offers a falsy value by its options, not by whether it is empty', () => {
    const model = one(
      [
        setting('flag', 'select', 'Flag', '', false, {
          options: [
            { value: true, label: 'Yes', description: '' },
            { value: false, label: 'No', description: '' },
          ],
        }),
        setting('when_on', 'toggle', 'On', '', true, { enabledWhen: { setting: 'flag' } }),
        setting('when_off', 'toggle', 'Off', '', true, {
          enabledWhen: { setting: 'flag', truthy: false },
        }),
      ],
      {},
    );
    expect(find(model, 'x.when_on')?.enabledWhen).toEqual({ field: 'x.flag', in: [true] });
    expect(find(model, 'x.when_off')?.enabledWhen).toEqual({ field: 'x.flag', in: [false] });
  });

  it('places grouped settings in their section, nests a group, and sends an undeclared group to the page', () => {
    const model = one(
      [
        setting('a', 'toggle', 'A', '', true, { group: 'g1', order: 2 }),
        setting('b', 'toggle', 'B', '', true, { group: 'g1', order: 1 }),
        setting('c', 'toggle', 'C', '', true, { group: 'child' }),
        setting('d', 'toggle', 'D', '', true, { group: 'nope' }),
        setting('e', 'toggle', 'E', '', true, { group: 'adv', advanced: true }),
      ],
      {
        groups: [
          { id: 'g1', label: 'One', order: 1 },
          { id: 'child', label: 'Child', parent: 'g1' },
          { id: 'adv', label: 'More', order: 2 },
          { id: 'empty', label: 'Empty', order: 3 },
        ],
      },
    );
    expect(
      model.schema.sections.map((section) => [
        section.id,
        section.parent,
        section.depth,
        section.collapsed,
        section.fields.map((field) => field.id),
      ]),
    ).toEqual([
      ['x', undefined, 0, undefined, ['x.d']],
      ['x/g1', undefined, 1, undefined, ['x.b', 'x.a']],
      ['x/child', 'x/g1', 2, undefined, ['x.c']],
      ['x/adv', undefined, 1, true, ['x.e']],
    ]);
    expect(model.pages[0]?.fields).toEqual(['x.d', 'x.b', 'x.a', 'x.c', 'x.e']);
  });

  it('carries unit, bounds, step, placeholder, keywords, editor, the options group and disabled, and hides a deprecated setting at its default', () => {
    const model = one([
      setting('n', 'integer', 'N', '', 5, {
        unit: 's',
        min: 1,
        max: 9,
        step: 2,
        placeholder: 'five',
        keywords: ['count'],
      }),
      setting('s', 'text', 'S', '', 'a', {
        editor: 'plugin:custom',
        options: [
          { value: 'a', label: 'A', group: 'First', disabled: true },
          { value: 'b', label: 'B' },
        ],
      }),
      setting('old', 'toggle', 'Old', '', false, { deprecated: 'Use New.' }),
      {
        ...setting('older', 'toggle', 'Older', '', false, { deprecated: 'Use New.' }),
        value: true,
      },
    ]);
    expect(find(model, 'x.n')).toMatchObject({
      unit: 's',
      placeholder: 'five',
      keywords: ['count'],
      constraints: { integer: true, min: 1, max: 9, step: 2 },
    });
    expect(find(model, 'x.s')).toMatchObject({
      editor: 'plugin:custom',
      options: [{ value: 'a', group: 'First', disabled: true }, { value: 'b' }],
    });
    expect(find(model, 'x.s')?.validate).toBeUndefined();
    expect(find(model, 'x.old')).toBeUndefined();
    expect(model.notDrawn).toContainEqual({ id: 'x.old', reason: 'deprecated' });
    expect(find(model, 'x.older')?.notes).toEqual([
      { when: true, kind: 'warning', text: 'Use New.' },
    ]);
  });

  it('draws every page of a plugin, its child pages by parent, in order', () => {
    const scope = { kind: 'plugin', pluginId: 'p' } as const;
    const on = (id: string) => setting(id, 'toggle', id, '', true);
    const model = modelOf(
      {
        categories: {
          plugin: category('plugin', 'P', '', '', [on('root')], { order: 1 }),
          b: category('b', 'B', '', '', [on('two')], { order: 3, parent: 'plugin' }),
          a: category('a', 'A', '', '', [on('one')], { order: 2, parent: 'plugin' }),
        },
      },
      scope,
    );
    expect(model.pages.map((page) => [page.id, page.parent])).toEqual([
      ['plugin', undefined],
      ['a', 'plugin'],
      ['b', 'plugin'],
    ]);
    expect(model.pages.flatMap((page) => page.fields)).toEqual(['root', 'one', 'two']);
  });
});

describe('restart', () => {
  it("is the plugin's for a plugin setting and the app's for a host setting", () => {
    const one = setting('x', 'text', 'X', '', 'a', { requiresRestart: true });
    const of = (scope?: Parameters<typeof modelOf>[1]) =>
      modelOf({ categories: { c: category('c', 'C', '', '', [one]) } }, scope).schema.sections[0]
        ?.fields[0];
    expect(of({ kind: 'plugin', pluginId: 'acme' })).toMatchObject({ restart: 'plugin' });
    expect(of()).toMatchObject({ restart: true });
  });
});
