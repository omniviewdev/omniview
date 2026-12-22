// Closed scales for every stylesheet of the new trees: `packages/kit/src` and `ui-next`. Each allow-list is built from the token
// manifest, so a step added to a scale is allowed here by the same commit that generates its token. Built-in rules only.
import { FONT_SIZES, LINE_HEIGHTS, RADII, SPACING } from './tokens/manifest.ts';

// Depth math: a calc() that multiplies by a literal pixel length (`calc(var(--_depth) * 16px)`). Unit casts (`* 1px`) are not depth.
const DEPTH_MATH = '/calc\\((?![^;]*--ov-text-scale)[^;]*(?:\\*\\s*(?!1px\\b)\\d*\\.?\\d+px|(?<![\\w.])(?!1px\\b)\\d*\\.?\\d+px\\s*\\*)/i';
const FIELD_LITERALS = { width: ['/^(?:112|280|320)px$/'] };

const alternatives = (values) => values.join('|');
const spacing = `var\\(--ov-spacing-(?:${alternatives(SPACING)})\\)`;
// The layout tokens (the indentation scale and the page padding) and calc() of them and of a part's private depth, with unitless numbers only: no literal length gets in.
const layoutName = 'var\\(--ov-(?:indent-step|indent-gap|row-inset|page-pad|disclosure-size|glyph-size)\\)';
const layoutCalc = `calc\\((?:${layoutName}|var\\(--_depth\\)|[\\d.\\s*+/-])+\\)`;
const layout = `(?:${layoutName}|${layoutCalc})`;
// A negative step of the scale: a part bleeds past its container's edge, or takes its focus gutter back from the layout around it (docs/ui-next/status/ux-layout.md).
const bleed = `calc\\(-1 \\* ${spacing}\\)`;
const radius = `var\\(--ov-radius-(?:${alternatives(Object.keys(RADII))})\\)`;
// One to four values of a shorthand, each a step of the scale (or one of the extras).
const sides = (value) => `/^${value}(?: ${value}){0,3}$/`;
const colour = `(?:var\\(--ov-[a-z0-9-]+\\)|var\\(--_[a-z0-9-]+\\)|transparent|currentcolor|inherit|none)`;
const colourFunctions = ['rgb', 'rgba', 'hsl', 'hsla', 'hwb', 'lab', 'lch', 'oklab', 'oklch', 'color', 'color-mix'];

// The properties the kit refuses, each with what to do instead; `property-disallowed-list` has one message for the rule, so it is a function of the property.
const SELECTION_MESSAGE = 'Text is not selectable by default (styles/base.css). To make content selectable put data-ov-selectable on it (Text: selectable).';
const refusals = [
  { pattern: /^(?:backdrop-filter|text-shadow)$/, message: 'The kit paints no backdrop filter and no text shadow.' },
  { pattern: /^--(?!_)/, message: 'Declare only private custom properties here: --_name. Tokens are generated.' },
  { pattern: /^(?:-webkit-)?user-select$/, message: SELECTION_MESSAGE },
];
const refuse = (entries) => [
  entries.map(({ pattern }) => pattern),
  { message: (property) => entries.find(({ pattern }) => pattern.test(property))?.message },
];

const spacingProperties = (kind) =>
  `/^(?:${kind}(?:-(?:block|inline)(?:-(?:start|end))?|-(?:top|right|bottom|left))?)$/`;

// The layout and focus-ring rules (stylelint/layout.mjs). Warnings while the inventory (docs/ui-next/status/ux-layout-inventory.json) is burned down;
// phase 2 makes them errors at zero violations.
const BURN_DOWN = [true, { severity: 'warning' }];

export default {
  // A var() of a custom property that is declared nowhere is an error; the generated stylesheet is the reference.
  referenceFiles: ['src/generated/tokens.css'],
  plugins: ['./stylelint/layout.mjs'],
  rules: {
    'ov/scroll-region-no-ring': BURN_DOWN,
    'ov/focus-ring': BURN_DOWN,
    'no-unknown-custom-properties': true,
    // A fallback would hide a misspelled token (the old library read 84 undefined names, most of them with a fallback).
    // A field width is a step of one scale: name the token, so that two fields that name one width are one width and a column lines up without the view
    // counting the buttons a field carries (docs/ui-next/status/field-column-align.md). A literal of the scale is how a part came to size its inner field
    // instead of its box. `min-` and `max-` sizes and a size in a function are a place's own, not the scale's.
    'declaration-property-value-disallowed-list': { '/.*/': ['/var\\(--ov-[^)]*,/', DEPTH_MATH], ...FIELD_LITERALS },
    'declaration-no-important': true,
    'at-rule-disallowed-list': ['import'],
    // The kit and the host define no token of their own: a custom property declared here is private to its file and starts
    // with an underscore (--_name). Tokens are defined in the generated stylesheet only.
    'property-disallowed-list': refuse(refusals),
    'color-no-hex': true,
    'color-named': 'never',
    'function-disallowed-list': colourFunctions,
    // The kit writes no rule for html, body or *; the host's reset is the one exception (see overrides).
    'selector-disallowed-list': [['/^\\*/', '/^(?:html|body)(?![\\w-])/'], { message: 'Style your own element. Document-level rules belong to the host entry.' }],
    'declaration-property-value-allowed-list': {
      // The font shorthand would set size, weight and line height outside the lists below, and reset font-feature-settings.
      font: ['inherit'],
      'font-size': [`/^var\\(--ov-fs-(?:${alternatives(FONT_SIZES)})\\)$/`, 'inherit'],
      'font-weight': ['400', '600', 'inherit'],
      'line-height': [`/^var\\(--ov-lh-(?:${alternatives(LINE_HEIGHTS)})\\)$/`, 'inherit'],
      'letter-spacing': ['normal'],
      'font-family': ['/^var\\(--ov-font-(?:ui|code)\\)$/', 'inherit'],
      '/^(?:gap|row-gap|column-gap)$/': [sides(`(?:${spacing}|${layout}|0)`)],
      [spacingProperties('padding')]: [sides(`(?:${spacing}|${layout}|0)`)],
      [spacingProperties('margin')]: [sides(`(?:${spacing}|${layout}|${bleed}|0|auto)`)],
      '/^border(?:-(?:top|bottom)-(?:left|right)|-(?:start|end)-(?:start|end))?-radius$/': [sides(`(?:${radius}|50%|0)`)],
      '/^(?:color|background-color|border-color|outline-color|fill|stroke|caret-color|accent-color)$/': [`/^${colour}$/`],
    },
  },
  overrides: [
    {
      // A host page places its content with layout parts: no negative margin, no subtracted size, no literal padding.
      files: ['../../ui-next/**/*.css'],
      rules: { 'ov/page-layout': BURN_DOWN },
    },
    {
      // The one stylesheet that declares user-select: the selection policy of the window (see its comment).
      files: ['src/styles/base.css'],
      rules: { 'property-disallowed-list': refuse(refusals.filter(({ message }) => message !== SELECTION_MESSAGE)) },
    },

    {
      // An example stage is a box a part is shown in, not a field: it may be any width.
      files: ['src/**/*.examples.module.css'],
      rules: { 'declaration-property-value-disallowed-list': { '/.*/': ['/var\\(--ov-[^)]*,/', DEPTH_MATH] } },
    },

    {
      // The tree internals own the depth math that derives from the tokens.
      files: ['src/components/Tree/**/*.css'],
      rules: { 'declaration-property-value-disallowed-list': { '/.*/': ['/var\\(--ov-[^)]*,/'], ...FIELD_LITERALS } },
    },

    {
      // The generated stylesheet is where tokens, hex and colour functions are defined.
      files: ['src/generated/**/*.css'],
      rules: {
        'color-no-hex': null,
        'function-disallowed-list': colourFunctions.filter((fn) => fn !== 'rgb' && fn !== 'color-mix'),
        // Only generated shadow tokens may mix their theme's shadow color with transparency.
        'declaration-property-value-disallowed-list': {
          '/.*/': ['/var\\(--ov-[^)]*,/'],
          '/^(?!--ov-shadow-(?:popup|tooltip)$)/': ['/color-mix\\(/i'],
          '/^--ov-shadow-(?:popup|tooltip)$/': ['/color-mix\\((?!in srgb, var\\(--ov-shadow-color\\) [\\d.]+%, transparent\\))/i'],
        },
        'property-disallowed-list': null,
        'declaration-property-value-allowed-list': null,
        'no-unknown-custom-properties': null,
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
        'declaration-property-value-allowed-list': { 'font-family': ["/^'Int UI (?:Inter|Mono)'$/"], 'font-weight': ['400', '600'] },
      },
    },
  ],
};
