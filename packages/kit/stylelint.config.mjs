// Closed scales for every stylesheet of the new trees: `packages/kit/src` and `ui-next`. Each allow-list is built from the token
// manifest, so a step added to a scale is allowed here by the same commit that generates its token. Built-in rules only.
import {
  FONT_SIZES,
  LEAVING,
  LINE_HEIGHTS,
  NESTED_RADII,
  RADII,
  SPACING,
} from './tokens/manifest.ts';
import {
  ACCENTS,
  CLOSED_LINES,
  HEIGHTS_BY_HAND,
  LANE_OWNERS,
  SMALL_AND_MUTED,
} from './stylelint/known.mjs';

// Depth math: a calc() that multiplies by a literal pixel length (`calc(var(--_depth) * 16px)`). Unit casts (`* 1px`) are not depth.
const DEPTH_MATH =
  '/calc\\((?![^;]*--ov-text-scale)[^;]*(?:\\*\\s*(?!1px\\b)\\d*\\.?\\d+px|(?<![\\w.])(?!1px\\b)\\d*\\.?\\d+px\\s*\\*)/i';
const FIELD_LITERALS = { width: ['/^(?:112|280|320)px$/'] };

const alternatives = (values) => values.join('|');

// A `:not(:focus-within)` that a rule reaches a child or a descendant through: WebKit restyles the whole page at every move of the focus for one. A sibling, and the element the rule is for, cost nothing.
const NEGATED_FOCUS_ABOVE = String.raw`/:not\([^()]*:focus-within[^()]*\)(?:\[[^\]]*\]|:[a-z-]+\([^()]*\)|[.#:][\w-]+)*\s*(?:>|\s(?![\s+~,{]))/`;

// Names that leave with the plugins that still read them (`LEAVING` in the manifest, each with what to read instead). No style here reads one.
const LEAVING_USE = `/var\\(--ov-(?:${alternatives(Object.keys(LEAVING))})\\)/`;
const leavingMessage = (property, value) => {
  const name = new RegExp(LEAVING_USE.slice(1, -1).replace('(?:', '(')).exec(value)?.[1];
  return name === undefined
    ? `Unexpected value "${value}" for property "${property}"`
    : `var(--ov-${name}) in ${property} names how something looks, not what it is, and leaves: read ${LEAVING[name]}. The area an element declares (data-ov-area) gives it its value.`;
};
const disallowedValues = (entries) => [entries, { message: leavingMessage }];

// What a window is made of is the theme's to know. A part reads the names of the area it stands in, and asks for no material, no theme and no state of the window.
const WINDOW_QUESTION =
  '/\\[data-(?:ov-(?:area|glass|joins|material|chooser|theme(?:-base|-contrast)?)|window-inactive)(?![\\w-])/';
const spacing = `var\\(--ov-spacing-(?:${alternatives(SPACING)})\\)`;
// The layout tokens (the indentation scale and the page padding) and calc() of them and of a part's private depth, with unitless numbers only: no literal length gets in.
const layoutName =
  'var\\(--ov-(?:indent-step|indent-gap|row-inset|page-pad|view-inset|view-inset-end|scroll-lane|scroll-lane-narrow|disclosure-size|glyph-size)\\)';
const layoutCalc = `calc\\((?:${layoutName}|var\\(--_depth\\)|[\\d.\\s*+/-])+\\)`;
const layout = `(?:${layoutName}|${layoutCalc})`;
// A negative step of the scale: a part bleeds past its container's edge, or takes its focus gutter back from the layout around it.
const bleed = `calc\\(-1 \\* ${spacing}\\)`;
// What fills a view reaches into its right inset with the lane of its scrollbar; the frame says how far.
const laneBleed = `calc\\(-1 \\* (?:${spacing} - )?var\\(--_ov-scroll-bleed, 0px\\)\\)`;
const radius = `var\\(--ov-radius-(?:${alternatives([...Object.keys(RADII.default), ...NESTED_RADII])})\\)`;
// One to four values of a shorthand, each a step of the scale (or one of the extras).
// Any white space between two values: the formatter wraps a long shorthand onto a second line.
const sides = (value) => `/^${value}(?:\\s+${value}){0,3}$/`;
const colour = `(?:var\\(--ov-[a-z0-9-]+\\)|var\\(--_[a-z0-9-]+\\)|transparent|currentcolor|inherit|none)`;
const colourFunctions = [
  'rgb',
  'rgba',
  'hsl',
  'hsla',
  'hwb',
  'lab',
  'lch',
  'oklab',
  'oklch',
  'color',
  'color-mix',
];

// The properties the kit refuses, each with what to do instead; `property-disallowed-list` has one message for the rule, so it is a function of the property.
const SELECTION_MESSAGE =
  'Text is not selectable by default (styles/base.css). To make content selectable put data-ov-selectable on it (Text: selectable).';
const refusals = [
  {
    pattern: /^(?:backdrop-filter|text-shadow)$/,
    message: 'The kit paints no backdrop filter and no text shadow.',
  },
  {
    pattern: /^--(?!_)/,
    message: 'Declare only private custom properties here: --_name. Tokens are generated.',
  },
  { pattern: /^(?:-webkit-)?user-select$/, message: SELECTION_MESSAGE },
];
const refuse = (entries) => [
  entries.map(({ pattern }) => pattern),
  { message: (property) => entries.find(({ pattern }) => pattern.test(property))?.message },
];

const spacingProperties = (kind) =>
  `/^(?:${kind}(?:-(?:block|inline)(?:-(?:start|end))?|-(?:top|right|bottom|left))?)$/`;

const UI_FACE = '/^var\\(--ov-font-ui\\)$/';
const CODE_FACE = '/^var\\(--ov-font-code\\)$/';
const ALLOWED_VALUES = {
  // The font shorthand would set size, weight and line height outside the lists below, and reset font-feature-settings.
  font: ['inherit'],
  'font-size': [`/^var\\(--ov-fs-(?:${alternatives(FONT_SIZES)})\\)$/`, 'inherit'],
  'font-weight': ['400', '600', 'inherit'],
  'line-height': [`/^var\\(--ov-lh-(?:${alternatives(LINE_HEIGHTS)})\\)$/`, 'inherit'],
  'letter-spacing': ['normal'],
  'font-family': [UI_FACE, 'inherit'],
  '/^(?:gap|row-gap|column-gap)$/': [sides(`(?:${spacing}|${layout}|0)`)],
  [spacingProperties('padding')]: [sides(`(?:${spacing}|${layout}|0)`)],
  [spacingProperties('margin')]: [sides(`(?:${spacing}|${layout}|${bleed}|${laneBleed}|0|auto)`)],
  '/^border(?:-(?:top|bottom)-(?:left|right)|-(?:start|end)-(?:start|end))?-radius$/': [
    sides(`(?:${radius}|50%|0)`),
    // The shape of an area that joins its sheet (`data-ov-joins`), where a part has given the element corners of its own.
    'revert-layer',
  ],
  '/^(?:color|background-color|border-color|outline-color|fill|stroke|caret-color|accent-color)$/':
    [`/^${colour}$/`],
};

// The code face is for what a person reads as code or compares letter by letter: a log, a terminal, an editor, a command, an expression, a hash. A name, a number, an address, a port and a version are in the
// interface face. These are the stylesheets that draw code. The list only shrinks: a page says `code` on the part that shows the value.
const CODE_FACE_FILES = [
  '../../ui-next/consent/ActionConfirm.module.css',
  '../../ui-next/page/probes/fixture.module.css',
  '../../ui-next/page/sectionCells.module.css',
  '../../ui-next/plugins/fixture/src/fixture.module.css',
  '../../ui-next/plugins/host/actions/ActionDialogs.module.css',
  '../../ui-next/plugins/host/actions/ActionPreview.module.css',
  '../../ui-next/plugins/host/extensions/SlotOverlay.module.css',
  '../../ui-next/plugins/host/resource-visuals-page/ResourceVisualsPage.module.css',
  '../../ui-next/plugins/host/schemaPages/edit.module.css',
  '../../ui-next/shell/activity/run/RunView.module.css',
  '../../ui-next/shell/panel/terminal/PastePrompt.module.css',
  '../../ui-next/shell/panel/terminal/TerminalBody.module.css',
  '../../ui-next/shell/panel/terminal/accessible/AccessibleView.module.css',
  '../../ui-next/shell/panel/terminal/gutter/GutterTip.module.css',
  '../../ui-next/shell/plugins-page/Detail.module.css',
  '../../ui-next/shell/plugins-page/SharedAccount.module.css',
  '../../ui-next/shell/report/view/Report.module.css',
  '../../ui-next/shell/settings/themes/CustomizeThemes.module.css',
  '../../ui-next/shell/settings/view/AgentAccess.module.css',
  '../../ui-next/shell/settings/view/SentLedger.module.css',
  '../../ui-next/shell/settings/view/SettingRow.module.css',
  '../../ui-next/shell/whats-new/whatsNew.module.css',
  'src/components/CellView/CellView.module.css',
  'src/components/CodeEditor/Editor.module.css',
  'src/components/DiffView/DiffView.module.css',
  'src/components/FieldPath/FieldPath.module.css',
  'src/components/FormControl/control.module.css',
  'src/components/KeyValue/KeyValue.module.css',
  'src/components/LogView/LogView.module.css',
  'src/components/Markdown/Markdown.module.css',
  'src/components/ObjectTree/ObjectTree.module.css',
  'src/components/PageHeader/PageHeader.module.css',
  'src/components/SensitiveValue/SensitiveValue.module.css',
  'src/components/ThemeGallery/ThemeGallery.module.css',
  'src/components/ValueChange/ValueChange.module.css',
  // An example shows a part with whatever a consumer would put in it.
  'src/**/*.examples.module.css',
];

export default {
  // A var() of a custom property that is declared nowhere is an error; the generated stylesheet is the reference.
  referenceFiles: ['src/generated/tokens.css'],
  plugins: ['./stylelint/layout.mjs'],
  rules: {
    // The layout and focus-ring rules (stylelint/layout.mjs).
    'ov/scroll-region-no-ring': true,
    'ov/focus-ring': true,
    'ov/closed-line': [true, { known: CLOSED_LINES }],
    'ov/state-fill': true,
    'ov/accent-place': [true, { known: ACCENTS }],
    'ov/height-scale': [true, { known: HEIGHTS_BY_HAND }],
    'ov/scroll-lane': [true, { known: LANE_OWNERS }],
    'ov/small-muted': [true, { known: SMALL_AND_MUTED }],
    'ov/small-corner': true,
    'ov/single-corner': true,
    'ov/theme-names': true,
    'no-unknown-custom-properties': true,
    // A fallback would hide a misspelled token (the old library read 84 undefined names, most of them with a fallback).
    // A field width is a step of one scale: name the token, so that two fields that name one width are one width and a column lines up without the view
    // counting the buttons a field carries. A literal of the scale is how a part came to size its inner field
    // instead of its box. `min-` and `max-` sizes and a size in a function are a place's own, not the scale's.
    'declaration-property-value-disallowed-list': disallowedValues({
      '/.*/': ['/var\\(--ov-[^)]*,/', DEPTH_MATH, LEAVING_USE],
      ...FIELD_LITERALS,
    }),
    'declaration-no-important': true,
    'at-rule-disallowed-list': ['import'],
    // The kit and the host define no token of their own: a custom property declared here is private to its file and starts
    // with an underscore (--_name). Tokens are defined in the generated stylesheet only.
    'property-disallowed-list': refuse(refusals),
    'color-no-hex': true,
    'color-named': 'never',
    'function-disallowed-list': colourFunctions,
    // The kit writes no rule for html, body or *; the host's reset is the one exception (see overrides).
    'selector-disallowed-list': [
      ['/^\\*/', '/^(?:html|body)(?![\\w-])/', NEGATED_FOCUS_ABOVE, WINDOW_QUESTION],
      {
        message: (selector) =>
          new RegExp(WINDOW_QUESTION.slice(1, -1)).test(selector)
            ? `${selector}: the theme decides what a place, a material or an inactive window changes. Read the names of the area (tokens/manifest.ts, AREAS).`
            : selector.includes(':focus-within')
              ? `${selector}: ask the focus of the element the rule is for and hand the answer down in a custom property. Through :not(:focus-within) to a child, WebKit restyles the whole page at every move of the focus.`
              : 'Style your own element. Document-level rules belong to the host entry.',
      },
    ],
    'declaration-property-value-allowed-list': ALLOWED_VALUES,
  },
  overrides: [
    {
      files: CODE_FACE_FILES,
      rules: {
        'declaration-property-value-allowed-list': {
          ...ALLOWED_VALUES,
          'font-family': [UI_FACE, CODE_FACE, 'inherit'],
        },
      },
    },
    {
      // A host page places its content with layout parts: no negative margin, no subtracted size, no literal padding.
      files: ['../../ui-next/**/*.css'],
      rules: { 'ov/page-layout': true },
    },
    {
      // Every stylesheet of a part writes into the components layer (the examples below write into the plugin layer).
      files: ['src/**/*.module.css', 'src/components/**/*.css'],
      rules: { 'ov/components-layer': true },
    },
    {
      // The one stylesheet that declares user-select: the selection policy of the window (see its comment).
      files: ['src/styles/base.css'],
      rules: {
        // The one focus ring is written here.
        'ov/focus-ring': null,
        // And the one scrollbar.
        'ov/scroll-lane': null,
        // It paints the areas, for every part.
        'selector-disallowed-list': [['/^\\*/', '/^(?:html|body)(?![\\w-])/']],
        'property-disallowed-list': refuse(
          refusals.filter(({ message }) => message !== SELECTION_MESSAGE),
        ),
      },
    },

    {
      // An example stage is a box a part is shown in, not a field: it may be any width.
      files: ['src/**/*.examples.module.css'],
      rules: {
        'ov/components-layer': null,
        'ov/closed-line': null,
        'ov/small-muted': null,
        'declaration-property-value-disallowed-list': disallowedValues({
          '/.*/': ['/var\\(--ov-[^)]*,/', DEPTH_MATH],
        }),
      },
    },

    {
      // The tree internals own the depth math that derives from the tokens.
      files: ['src/components/Tree/**/*.css'],
      rules: {
        'declaration-property-value-disallowed-list': disallowedValues({
          '/.*/': ['/var\\(--ov-[^)]*,/', LEAVING_USE],
          ...FIELD_LITERALS,
        }),
      },
    },

    {
      // The generated stylesheet is where tokens, hex and colour functions are defined.
      files: ['src/generated/**/*.css'],
      rules: {
        'ov/theme-names': null,
        'ov/scroll-lane': null,
        'color-no-hex': null,
        'function-disallowed-list': colourFunctions.filter(
          (fn) => fn !== 'rgb' && fn !== 'color-mix',
        ),
        // Only generated shadow tokens may mix their theme's shadow color with transparency.
        'declaration-property-value-disallowed-list': {
          '/.*/': ['/var\\(--ov-[^)]*,/'],
          '/^(?!--ov-shadow-(?:popup|tooltip)$)/': ['/color-mix\\(/i'],
          '/^--ov-shadow-(?:popup|tooltip)$/': [
            '/color-mix\\((?!in srgb, var\\(--ov-shadow-color\\) [\\d.]+%, transparent\\))/i',
          ],
        },
        'property-disallowed-list': null,
        'declaration-property-value-allowed-list': null,
        'no-unknown-custom-properties': null,
        'selector-disallowed-list': null,
      },
    },
    {
      // The host entry's own document reset: the one place a rule for html, body or * is allowed, inside ov.reset.
      files: ['../../ui-next/global.css'],
      rules: { 'selector-disallowed-list': null },
    },
    {
      // The font faces are declared by their descriptors in one stylesheet: the two families the type tokens name, the two weights.
      files: ['src/styles/fonts.css'],
      rules: {
        'declaration-property-value-allowed-list': {
          'font-family': ["/^'Int UI (?:Inter|Mono)'$/"],
          'font-weight': ['400', '600'],
        },
      },
    },
  ],
};
