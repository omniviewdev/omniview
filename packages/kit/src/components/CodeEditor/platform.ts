import * as monaco from 'monaco-editor/esm/vs/editor/editor.api.js';
import 'monaco-editor/esm/vs/editor/edcore.main.js';
import './selection.css';
import 'monaco-editor/esm/vs/basic-languages/yaml/yaml.contribution.js';
import { jsonDefaults } from 'monaco-editor/esm/vs/language/json/monaco.contribution.js';
import { configureMonacoYaml } from 'monaco-yaml';
import editorWorker from 'monaco-editor/esm/vs/editor/editor.worker.js?worker&url';
import jsonWorker from 'monaco-editor/esm/vs/language/json/json.worker.js?worker&url';
import yamlWorker from 'monaco-yaml/yaml.worker.js?worker&url';
import { THEME_TOKEN_PREFIX } from '../../generated/themePalettes';
import { tokenVar } from '../../theme/tokenVar';
import { createModels } from './models';
import { opaqueTokenColor, themeRulesOf, type SyntaxRule } from './syntax';

// Vite's library build supplies a relative URL for the separate vendor stylesheet. Source-mode
// Vite already loads the CSS imports itself.
declare const OV_EDITOR_CSS_URL: string;
async function loadStylesheet(href: string) {
  const link = document.createElement('link');
  link.rel = 'stylesheet';
  link.href = href;
  // The kit targets ES2023, including WebViews without Promise.withResolvers.
  return new Promise<void>((resolve, reject) => {
    link.onload = () => {
      link.onload = null;
      link.onerror = null;
      resolve();
    };

    link.onerror = () => {
      link.remove();
      reject(new Error('Editor styles could not load.'));
    };

    document.head.appendChild(link);
  });
}

let stylesheet: Promise<void> | undefined;

export async function waitForStyles() {
  if (typeof OV_EDITOR_CSS_URL !== 'undefined') {
    stylesheet ??= loadStylesheet(OV_EDITOR_CSS_URL).catch((error: unknown) => {
      stylesheet = undefined;
      throw error;
    });
    await stylesheet;
  }
}

const environment: monaco.Environment = {
  getWorker(_id, label) {
    const source = label === 'yaml' ? yamlWorker : label === 'json' ? jsonWorker : editorWorker;
    const url = new URL(source, document.baseURI);
    if (url.protocol !== location.protocol || url.host !== location.host) {
      throw new Error('Editor workers must use the current origin.');
    }

    return new Worker(url, { type: 'module', name: `ov-${label}` });
  },
};
(globalThis as typeof globalThis & { MonacoEnvironment?: monaco.Environment }).MonacoEnvironment = environment;

const yaml = configureMonacoYaml(monaco, {
  enableSchemaRequest: false,
  completion: true,
  hover: true,
  hoverSchemaSource: false,
  validate: true,
  yamlVersion: '1.2',
  format: { enable: false },
  schemas: [],
});
const jsonOptions = { validate: true, allowComments: false, enableSchemaRequest: false } as const;
jsonDefaults.setDiagnosticsOptions(jsonOptions);
jsonDefaults.setModeConfiguration({
  ...jsonDefaults.modeConfiguration,
  documentFormattingEdits: false,
  documentRangeFormattingEdits: false,
});

export const models = createModels((language, schemas) => {
  if (language === 'yaml') {
    void yaml.update({ schemas }).catch((error: unknown) => {
      // Revalidation can be superseded by the next batched schema update, which replaces the
      // upstream worker. A failed revalidation never grants permission to submit a document.
      if (!(error instanceof Error) || error.name !== 'Canceled') {
        console.error('YAML editing assistance failed.');
      }
    });
  } else {
    jsonDefaults.setDiagnosticsOptions({ ...jsonOptions, schemas });
  }
});

type FontOptions = Pick<monaco.editor.IEditorOptions, 'fontFamily' | 'fontSize' | 'lineHeight' | 'suggestFontSize' | 'suggestLineHeight'>;
const colors = {
  'editor.background': tokenVar('--ov-bg-editor'),
  'editor.foreground': tokenVar('--ov-fg-editor'),
  'editorLineNumber.foreground': tokenVar('--ov-fg-muted'),
  'editorLineNumber.activeForeground': tokenVar('--ov-fg'),
  'editorCursor.foreground': tokenVar('--ov-fg-editor'),
  'editor.selectionBackground': tokenVar('--ov-selection-active'),
  'editor.inactiveSelectionBackground': tokenVar('--ov-selection-inactive'),
  'editorWidget.background': tokenVar('--ov-bg-popup'),
  'editorWidget.foreground': tokenVar('--ov-fg'),
  'editorWidget.border': tokenVar('--ov-border-popup'),
  'editorSuggestWidget.background': tokenVar('--ov-bg-popup'),
  'editorSuggestWidget.foreground': tokenVar('--ov-fg'),
  'editorSuggestWidget.border': tokenVar('--ov-border-popup'),
  'editorSuggestWidget.selectedBackground': tokenVar('--ov-selection-active'),
  'editorSuggestWidget.selectedForeground': tokenVar('--ov-fg'),
  'editorHoverWidget.background': tokenVar('--ov-bg-popup'),
  'editorHoverWidget.foreground': tokenVar('--ov-fg'),
  'editorHoverWidget.border': tokenVar('--ov-border-popup'),
  'editorError.foreground': tokenVar('--ov-error-fg'),
  'editorWarning.foreground': tokenVar('--ov-warning-fg'),
  'editorInfo.foreground': tokenVar('--ov-link'),
  'diffEditor.insertedTextBackground': tokenVar('--ov-diff-added-bg'),
  'diffEditor.removedTextBackground': tokenVar('--ov-diff-removed-bg'),
  'focusBorder': tokenVar('--ov-focus-ring'),
};
const syntax: readonly SyntaxRule[] = [
  { token: 'keyword', role: 'keyword' },
  { token: 'string', role: 'string' },
  { token: 'number', role: 'number' },
  { token: 'comment', role: 'comment' },
  { token: 'type', role: 'type' },
  { token: 'identifier', role: 'variable' },
  { token: 'key', role: 'key' },
  { token: 'attribute.name', role: 'key' },
  { token: 'delimiter', role: 'operator' },
  { token: 'annotation', role: 'annotation' },
  { token: 'function', role: 'function' },
];

const fontUsers = new Set<(font: FontOptions) => void>();
let observer: MutationObserver | undefined;
let theme: string | null | undefined;
let themeRevision: string | null | undefined;
let textSize: string | null | undefined;
let font: FontOptions = {};
/** The tokens of the languages that callers defined, each with the role of its colour: the theme draws them beside the kit's own. */
const languageRules: SyntaxRule[] = [];

const readToken = (computed: CSSStyleDeclaration) => (reference: string) => computed.getPropertyValue(reference.slice(4, -1)).trim();

/** Defines the editor's theme from the tokens of the theme that is on, and sets it. Nothing is defined while the theme has no tokens. */
function defineTheme(computed: CSSStyleDeclaration) {
  const read = readToken(computed);
  if (!read(colors['editor.foreground'])) {
    return;
  }

  // Monaco also uses editor colors as token defaults, which require full hex.
  const color = (reference: string) => read(reference).replace(/^#[0-9a-f]{3,4}$/i, (short) =>
    `#${short.slice(1).replace(/./g, '$&$&')}`);
  const editorBackground = opaqueTokenColor(color(colors['editor.background']), color(tokenVar('--ov-bg-window')));
  const tokenColor = (reference: string) => opaqueTokenColor(color(reference), editorBackground);
  const root = document.documentElement;
  const themeBase = root.getAttribute('data-ov-theme-base') ?? theme;
  const contrast = root.getAttribute('data-ov-theme-contrast');
  const high = contrast === 'high' || (contrast === null && (themeBase === 'high-contrast-light' || themeBase === 'high-contrast-dark'));
  const base = computed.colorScheme === 'light' ? (high ? 'hc-light' : 'vs') : (high ? 'hc-black' : 'vs-dark');
  const tokenStyle = (role: SyntaxRule['role']) => computed.getPropertyValue(`${THEME_TOKEN_PREFIX}syntax-${role}-style`).trim();
  const editorColors = Object.fromEntries(Object.entries(colors).map(([name, token]) =>
    [name, name === 'editor.foreground' ? tokenColor(token) : color(token)]));
  // Monaco's HC defaults force black or white selected glyphs regardless of the author's fill.
  // Use the same editor-backdrop composite as the high-contrast selection audit.
  if (high) {
    editorColors['editor.selectionForeground'] = editorColors['editor.foreground']!;
  }

  monaco.editor.defineTheme('ov-editor', {
    base, inherit: true,
    colors: editorColors,
    rules: [...themeRulesOf(syntax, tokenColor, tokenStyle), ...themeRulesOf(languageRules, tokenColor, tokenStyle)],
  });
  monaco.editor.setTheme('ov-editor');
}

/** Colours the tokens of a language a caller defined, in the theme that is on now and in each one that follows. */
export function addSyntax(rules: readonly SyntaxRule[]) {
  languageRules.push(...rules);
  if (theme !== undefined) {
    defineTheme(getComputedStyle(document.documentElement));
  }
}

function syncAppearance() {
  const root = document.documentElement;
  const nextTheme = root.getAttribute('data-ov-theme');
  const nextSize = root.getAttribute('data-ov-text-size');
  const nextRevision = root.getAttribute('data-ov-theme-revision');
  const themeChanged = theme !== nextTheme || themeRevision !== nextRevision;
  if (!themeChanged && textSize === nextSize) {
    return;
  }

  const computed = getComputedStyle(root);
  const read = readToken(computed);
  if (themeChanged) {
    theme = nextTheme;
    themeRevision = nextRevision;
    defineTheme(computed);
  }

  if (textSize === nextSize) {
    return;
  }

  textSize = nextSize;
  const scale = nextSize === null ? 1 : Number(nextSize) / 100;
  font = {
    fontFamily: read(tokenVar('--ov-font-code')) || 'monospace',
    fontSize: 13 * scale, lineHeight: Math.round(18 * scale),
    suggestFontSize: 13 * scale, suggestLineHeight: Math.round(24 * scale),
  };
  for (const update of fontUsers) {
    update(font);
  }
}

export function mountAppearance(update: (options: FontOptions) => void) {
  if (!observer) {
    syncAppearance();
    observer = new MutationObserver(syncAppearance);
    observer.observe(document.documentElement, { attributes: true, attributeFilter: ['data-ov-theme', 'data-ov-theme-revision', 'data-ov-text-size'] });
    void document.fonts.ready.then(() => {
      monaco.editor.remeasureFonts(); 
    });
  }

  fontUsers.add(update);
  update(font);
  return () => {
    fontUsers.delete(update);
    if (!fontUsers.size) {
      observer?.disconnect();
      observer = undefined;
    }
  };
}

export const sharedOptions = {
  accessibilitySupport: 'auto',
  autoDetectHighContrast: false,
  automaticLayout: true,
  // Overflow widgets measure themselves before they settle. Keep that measurement out of the host scrollport.
  fixedOverflowWidgets: true,
  folding: true,
  fontLigatures: false,
  links: false,
  minimap: { enabled: false },
  occurrencesHighlight: 'off',
  padding: { top: 8, bottom: 8 },
  quickSuggestions: false,
  renderValidationDecorations: 'off',
  scrollBeyondLastLine: false,
  stickyScroll: { enabled: false },
  tabCompletion: 'off',
  wordBasedSuggestions: 'off',
} as const satisfies monaco.editor.IStandaloneEditorConstructionOptions;
