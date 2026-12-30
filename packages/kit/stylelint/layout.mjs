// Layout and focus-ring rules for the kit's and the host's stylesheets.
// A focus ring is drawn on controls and rows only, with the ring tokens and one of the allowed offsets; a scroll region draws none.
// A ring stands around its control (3 px, offset 0). The layout parts keep a 4 px focus gutter for it;
// whether a box cuts a ring is judged at run time (packages/kit/probes/ring-clip-probe.mjs), which CSS alone cannot decide.
import { readFileSync } from 'node:fs';
import stylelint from 'stylelint';

const {
  createPlugin,
  utils: { report, ruleMessages, validateOptions },
} = stylelint;

const FOCUS = /:focus(?:-visible|-within)?(?![\w-])/;
const SCROLL_ROLE = /\[(?:role=['"]?(?:region|tabpanel)['"]?|data-ov-scroll-region(?:=[^\]]*)?)\]/;
// A control that scrolls its own content (a read-only textbox with a long value) is no scroll region and keeps its ring.
const CONTROL_ROLE = /\[role=['"]?textbox['"]?\]/;
const OVERFLOW = /^overflow(?:-x|-y|-inline|-block)?$/;
const SCROLLS = /\b(?:auto|scroll)\b/;
// The ring itself is one rule (styles/base.css). A part writes it only for an element that shows the focus of another.
const RING = 'var(--ov-focus-ring-width) solid var(--ov-focus-ring)';
// A transparent ring is the menus' forced-colours outline.
const RINGS = new Set([RING, '2px solid transparent', '0', 'none']);
const RING_COLOURS = new Set([
  'var(--ov-focus-ring)',
  'var(--ov-error-control)',
  'var(--ov-warning-control)',
  'currentcolor',
  'transparent',
]);
const INSIDE = 'calc(-1 * var(--ov-focus-ring-width))';
const OFFSETS = new Set([INSIDE, '0']);

// The compounds of a selector, split at its combinators but not inside a pseudo-class's parentheses.
function compounds(selector) {
  const parts = [''];
  let depth = 0;
  for (const char of selector) {
    depth += char === '(' ? 1 : char === ')' ? -1 : 0;
    if (depth === 0 && /[\s>+~]/.test(char)) {
      if (parts[parts.length - 1] !== '') {
        parts.push('');
      }
    } else {
      parts[parts.length - 1] += char;
    }
  }

  return parts.filter((part) => part !== '');
}

// The subject of a focus rule: its last compound, when that compound is the focused element (not a descendant of it, and not an element a :has() looks for).
function focusedSubject(selector) {
  const subject = compounds(selector).pop() ?? '';
  return FOCUS.test(subject.replace(/:has\([^)]*\)/g, '')) ? subject : undefined;
}

// Rules for forced colours paint the system's own outline: not the ring contract's.
const forcedColours = (node) => {
  for (let parent = node.parent; parent; parent = parent.parent) {
    if (
      parent.type === 'atrule' &&
      parent.name === 'media' &&
      /forced-colors/.test(parent.params)
    ) {
      return true;
    }
  }

  return false;
};

// The class names of every rule in this file that scrolls: a focus rule on one of them is a ring around a scroll region.
function scrollingClasses(root) {
  const classes = new Set();
  root.walkDecls(OVERFLOW, (decl) => {
    if (!SCROLLS.test(decl.value) || decl.parent?.type !== 'rule') {
      return;
    }

    for (const selector of decl.parent.selectors) {
      const last = compounds(selector).pop() ?? '';
      for (const name of last.match(/\.[\w-]+/g) ?? []) {
        classes.add(name);
      }
    }
  });
  return classes;
}

const drawsRing = (decl) =>
  /^outline(?:-width|-style|-color)?$/.test(decl.prop) && !/^(?:0|none)$/.test(decl.value.trim());

// (i) No ring on a scroll region.
const noRingName = 'ov/scroll-region-no-ring';
const noRingMessages = ruleMessages(noRingName, {
  rejected: (selector) =>
    `${selector} draws a focus ring around a scroll region. A scroll region stays a Tab stop and draws no ring (data-ov-scroll-region, kit base.css); rings are for controls and rows.`,
});
const noRing = (primary) => (root, result) => {
  if (!validateOptions(result, noRingName, { actual: primary })) {
    return;
  }

  const scrollers = scrollingClasses(root);
  root.walkRules((rule) => {
    if (forcedColours(rule)) {
      return;
    }

    const hit = rule.selectors.find((selector) => {
      const subject = focusedSubject(selector);
      return (
        subject !== undefined &&
        !CONTROL_ROLE.test(subject) &&
        (SCROLL_ROLE.test(subject) ||
          (subject.match(/\.[\w-]+/g) ?? []).some((name) => scrollers.has(name)))
      );
    });
    if (hit === undefined) {
      return;
    }

    rule.walkDecls((decl) => {
      if (drawsRing(decl)) {
        report({ ruleName: noRingName, result, node: decl, message: noRingMessages.rejected(hit) });
      }
    });
  });
};
noRing.ruleName = noRingName;
noRing.messages = noRingMessages;

// A text box that ends in an ellipsis or a clamp, and the visually hidden box, clip text, never a control.
const clipsText = (rule) =>
  rule.some(
    (node) =>
      node.type === 'decl' &&
      ((node.prop === 'text-overflow' && node.value.trim() === 'ellipsis') ||
        /^(?:-webkit-)?line-clamp$/.test(node.prop) ||
        (node.prop === 'clip-path' && node.value.trim() === 'inset(50%)') ||
        (node.prop === 'clip' && /^rect\(0(?:px)?[ ,]/.test(node.value.trim()))),
  );

// A kit part's own element is reached by its hook, and its grid rows are the part's: a consumer that sets them breaks when the part places its lanes (a DataView
// table stood at the bottom of its panel). A compound with a class is the author's own element, which the author may lay out: a kit class cannot be named from outside.
const PART_HOOK = /\[data-ov-(?:part|state|view|footless|block)(?![\w-])/;
const ROW_LANES =
  /^(?:grid|grid-template|grid-template-rows|grid-template-areas|grid-area|grid-row|grid-row-start|grid-row-end|grid-auto-rows|grid-auto-flow)$/;

const selectsPart = (selector) => {
  const subject = (compounds(selector).pop() ?? '').replace(/:(?:has|not)\([^)]*\)/g, '');
  return PART_HOOK.test(subject) && !/\.[A-Za-z_-]/.test(subject.replace(/\[[^\]]*\]/g, ''));
};

// The rule a declaration styles: its parent, or the rule around the at-rules it is nested in.
const ruleOf = (decl) => {
  let node = decl.parent;
  while (node && node.type !== 'rule') {
    node = node.parent;
  }

  return node;
};

// (ii) A page places its content with layout parts: no negative margin, no `calc(100% - Npx)`, no literal padding, no grid rows on a part's element.
const pageName = 'ov/page-layout';
const pageMessages = ruleMessages(pageName, {
  negativeMargin: (value) =>
    `Negative margin (${value}). Place content with a layout part (Stack, ViewFrame, DataView) instead of pulling it out of its box; rows whose own padding carries the content edge go in <Stack bleed>.`,
  subtractedSize: (value) =>
    `${value} sizes a box by subtracting another's inset. Let the layout part own the inset (a padding in the part, a flex or grid track).`,
  literalPadding: (value) =>
    `Literal padding (${value}). Use a spacing token, or a layout part's pad.`,
  partRows: (prop, selector) =>
    `${prop} on ${selector} sets the grid rows of a kit part. DataView and ViewFrame own their lanes: remove the declaration and pass content through their props. An element of your own is selected by its class.`,
});
const page = (primary) => (root, result) => {
  if (!validateOptions(result, pageName, { actual: primary })) {
    return;
  }

  root.walkDecls((decl) => {
    const value = decl.value.trim();
    if (decl.parent?.type === 'rule' && clipsText(decl.parent) && /^margin/.test(decl.prop)) {
      return;
    }

    const part = ROW_LANES.test(decl.prop) ? ruleOf(decl)?.selectors.find(selectsPart) : undefined;
    if (part !== undefined) {
      report({
        ruleName: pageName,
        result,
        node: decl,
        message: pageMessages.partRows(decl.prop, part),
      });
    } else if (
      /^margin/.test(decl.prop) &&
      /(?:^|[\s(])-(?:\d|\.\d|1\s*\*|var\()|calc\(\s*-/.test(value)
    ) {
      report({
        ruleName: pageName,
        result,
        node: decl,
        message: pageMessages.negativeMargin(value),
      });
    } else if (
      /^(?:(?:min-|max-)?(?:width|height|inline-size|block-size))$/.test(decl.prop) &&
      /calc\(\s*100%\s*-/.test(value)
    ) {
      report({
        ruleName: pageName,
        result,
        node: decl,
        message: pageMessages.subtractedSize(value),
      });
    } else if (/^padding/.test(decl.prop) && /(?:^|[\s(])\d*\.?\d+px\b/.test(value)) {
      report({
        ruleName: pageName,
        result,
        node: decl,
        message: pageMessages.literalPadding(value),
      });
    }
  });
};
page.ruleName = pageName;
page.messages = pageMessages;

// The element a selector styles is the one with the keyboard's focus, and not one that stands for it.
const hasTheFocus = (selector) => {
  const subject = (compounds(selector).pop() ?? '').replace(/:has\([^)]*\)/g, '');
  return /:focus-visible(?![\w-])/.test(subject) && !subject.includes('::');
};

// (iii) A focus ring is the ring token at one of the allowed offsets.
const ringName = 'ov/focus-ring';
const ringMessages = ruleMessages(ringName, {
  outline: (value) =>
    `A focus ring is \`outline: ${RING}\` (or 0/none to draw none), not \`${value}\`.`,
  offset: (value) =>
    `outline-offset ${value} is not a ring offset. A ring is around its control (0), or inside it where a box cuts it (${INSIDE}).`,
  copy: "The ring of an element that has the focus is one rule, in styles/base.css: remove this one. Only its offset is a part's own.",
});
const ring = (primary) => (root, result) => {
  if (!validateOptions(result, ringName, { actual: primary })) {
    return;
  }

  root.walkRules((rule) => {
    // `:not(:focus-visible)` is what the element is without the ring.
    if (
      forcedColours(rule) ||
      !rule.selectors.some((selector) => FOCUS.test(selector.replace(/:not\([^)]*\)/g, '')))
    ) {
      return;
    }

    rule.each((decl) => {
      if (decl.type !== 'decl') {
        return;
      }

      const value = decl.value.trim();
      if (decl.prop === 'outline' && value === RING && rule.selectors.every(hasTheFocus)) {
        report({ ruleName: ringName, result, node: decl, message: ringMessages.copy });
      } else if (decl.prop === 'outline' && !RINGS.has(value)) {
        report({ ruleName: ringName, result, node: decl, message: ringMessages.outline(value) });
      } else if (
        decl.prop === 'outline-color'
          ? !RING_COLOURS.has(value)
          : /^outline-(?:width|style)$/.test(decl.prop)
      ) {
        report({
          ruleName: ringName,
          result,
          node: decl,
          message: ringMessages.outline(`${decl.prop}: ${value}`),
        });
      } else if (decl.prop === 'outline-offset' && !OFFSETS.has(value)) {
        report({ ruleName: ringName, result, node: decl, message: ringMessages.offset(value) });
      }
    });
  });
};
ring.ruleName = ringName;
ring.messages = ringMessages;

// (iv) A part's stylesheet writes into the components layer only: an unlayered rule would win over every plugin and shell rule.
const layerName = 'ov/components-layer';
const layerMessages = ruleMessages(layerName, {
  rejected: (node) =>
    `${node} is outside @layer ov.components. A kit part's stylesheet writes into that layer only (keyframes aside).`,
});
const layer = (primary) => (root, result) => {
  if (!validateOptions(result, layerName, { actual: primary })) {
    return;
  }

  root.each((node) => {
    const inLayer =
      node.type === 'atrule' &&
      node.name === 'layer' &&
      node.params === 'ov.components' &&
      node.nodes;
    if (
      node.type === 'comment' ||
      inLayer ||
      (node.type === 'atrule' && node.name === 'keyframes')
    ) {
      return;
    }

    const written = node.type === 'atrule' ? `@${node.name} ${node.params}`.trim() : node.selector;
    report({ ruleName: layerName, result, node, message: layerMessages.rejected(written) });
  });
};
layer.ruleName = layerName;
layer.messages = layerMessages;

/*
 * The rules of the look. Each says how one thing is drawn, so that a change of the look is a change of the theme. `known` names the files that still break a rule and how often: a number may
 * only go down, and a file that no longer needs its number loses it.
 */
const lookRule = (ruleName, explain, breaks) => {
  const messages = ruleMessages(ruleName, {
    rejected: (written) => `${written}: ${explain}`,
    fewer: (file, found, listed) =>
      `${file} breaks this rule ${found} times and is listed with ${listed}: lower its number in stylelint/known.mjs.`,
  });
  const rule =
    (primary, { known = {} } = {}) =>
    (root, result) => {
      if (!validateOptions(result, ruleName, { actual: primary })) {
        return;
      }

      const path = (root.source?.input.file ?? '').replaceAll('\\', '/');
      const file = Object.keys(known).find((name) => path.endsWith(`/${name}`));
      const listed = file === undefined ? 0 : known[file];
      const found = [];
      root.walkDecls((decl) => {
        if (!forcedColours(decl) && breaks(decl, root)) {
          found.push(decl);
        }
      });
      if (found.length > listed) {
        for (const node of found) {
          report({
            ruleName,
            result,
            node,
            message: messages.rejected(`${node.prop}: ${node.value}`),
          });
        }
      } else if (found.length < listed) {
        report({
          ruleName,
          result,
          node: root,
          message: messages.fewer(file, found.length, listed),
        });
      }
    };
  rule.ruleName = ruleName;
  rule.messages = messages;
  return createPlugin(ruleName, rule);
};

const selectorsOf = (decl) => ruleOf(decl)?.selectors ?? [];
const LINE = /^(?:\d*\.?\d+px|var\(--_[\w-]+\)) (?:solid|dashed|dotted)\b/;
const INSET_LINE = /(?:^|,\s*)(?:inset )?0 0 0 \d*\.?\d+px /;
const declares = (root, name, value) => {
  let found = false;
  root.walkDecls(name, (decl) => {
    found ||= decl.value.includes(value);
  });
  return found;
};

// (v) A box is told by its fill. A closed line belongs to what floats, to what the theme draws in high contrast (`--ov-edge`) and to the mark of a control.
const closedLine = lookRule(
  'ov/closed-line',
  'a card, a bar, a pane, a button, a field, a chip and a badge have no outline. Tell the thing by its fill and write `1px solid var(--ov-edge)`, which high contrast draws; between two things put a line on one side.',
  (decl, root) => {
    const value = decl.value.trim().replace(/\s+/g, ' ');
    if (
      /\btransparent$/.test(value) ||
      selectorsOf(decl).some((selector) => FOCUS.test(selector))
    ) {
      return false;
    }

    if (decl.prop === 'border') {
      const color = /var\((--[\w-]+)\)$/.exec(value)?.[1];
      return (
        LINE.test(value) &&
        color !== '--ov-edge' &&
        !(
          color === '--ov-border-popup' &&
          decl.parent.some((node) => /^var\(--ov-shadow-/.test(node.value ?? ''))
        ) &&
        !(color?.startsWith('--_') && declares(root, color, 'var(--ov-edge)'))
      );
    }

    return (
      !/var\(--ov-(?:tile-)?edge\)/.test(value) &&
      ((decl.prop === 'box-shadow' && INSET_LINE.test(value)) ||
        (decl.prop === 'outline' && LINE.test(value)))
    );
  },
);

// (vi) Hover and pressed say what the pointer does: nothing at rest has their fill.
const STATES = /var\(--ov-(?:hover|pressed)\)/;
const WHILE =
  /:hover|:active|\[aria-expanded|\[data-highlighted|\[data-(?:ov-)?(?:sortable-)?(?:drag|over|drop)/;
const stateFill = lookRule(
  'ov/state-fill',
  'hover and pressed are what the pointer does. At rest a part has --ov-fill-quiet, or --ov-selection-quiet when it is chosen.',
  (decl) =>
    /^background(?:-color|-image)?$/.test(decl.prop) &&
    STATES.test(decl.value) &&
    !selectorsOf(decl).some((selector) => WHILE.test(selector)),
);

// (vii) The accent has few addresses: the primary command, a checked control, a link of progress, a chart.
const accentPlace = lookRule(
  'ov/accent-place',
  'the accent is for the primary command, a checked control and a bar of progress. What is chosen paints --ov-chosen-fill or --ov-selection-quiet.',
  (decl) => /var\(--ov-accent(?:-fill)?\)/.test(decl.value),
);

// (viii) Controls and bars take their height from one scale. A square is a picture or a target, which has a size and no height.
const isSquare = (decl) => {
  const side = /^(\d+)px$/.exec(decl.value.trim())?.[1];
  return (
    side !== undefined &&
    decl.parent.some(
      (node) =>
        /^(?:width|inline-size)$/.test(node.prop ?? '') && node.value.trim() === `${side}px`,
    )
  );
};

const heightScale = lookRule(
  'ov/height-scale',
  'a control or a bar is as high as a step of the scale: var(--ov-height-24), 28, 32 or 40.',
  (decl) =>
    /^(?:min-|max-)?(?:height|block-size)$/.test(decl.prop) &&
    !isSquare(decl) &&
    [...decl.value.matchAll(/(?<![\w.-])(\d+)px/g)].some(([, size]) => size >= 22 && size <= 44),
);

const smallMuted = lookRule(
  'ov/small-muted',
  'text is small or muted, not both. A head, a count or a note is <Text variant="caption" tone="muted">; a label or a value is 13 px.',
  (decl) =>
    decl.prop === 'color' &&
    /var\(--ov-fg-(?:muted|faint)\)/.test(decl.value) &&
    decl.parent.nodes.some(
      ({ prop, value }) => prop === 'font-size' && value === 'var(--ov-fs-12)',
    ),
);

const BIG_CORNER = /var\(--ov-radius-(?:control|row|group|floating|sheet)\)/;
const lowerThan = (decl, limit) =>
  decl.parent.nodes.some(
    ({ prop, value }) =>
      /^(?:height|block-size)$/.test(prop ?? '') &&
      /^\d+px$/.test(value) &&
      parseInt(value) <= limit,
  );
const smallCorner = lookRule(
  'ov/small-corner',
  'the corner of a button makes a box of 20 px or less nearly round: use var(--ov-radius-small), or -mark, -tile, -pill for what they name.',
  (decl) => /radius$/.test(decl.prop) && BIG_CORNER.test(decl.value) && lowerThan(decl, 20),
);

const singleCorner = lookRule(
  'ov/single-corner',
  'joined parts are one well, and what fills a round box is clipped by it: no corner is set alone.',
  (decl) => /^border-(?:start|end|top|bottom)-(?:start|end|left|right)-radius$/.test(decl.prop),
);

// (xi) A private name is inherited by everything below, so a name of the theme's own that a part declares changes the theme for all parts inside it.
const THEME_NAMES = new Set(
  readFileSync(new URL('../src/generated/tokens.css', import.meta.url), 'utf8').match(
    /--_[\w-]+(?=:)/g,
  ),
);
const themeNames = lookRule(
  'ov/theme-names',
  "this private name is the theme's (src/generated/tokens.css), and everything inside this element would read yours. Take another name.",
  (decl) => THEME_NAMES.has(decl.prop),
);

// (xiii) The inset of a view and the lane of its scrollbar have one owner: the frame of the view, and the few parts that fill one.
const LANE_NAME = /var\(--(?:ov-scroll-lane|ov-view-inset-end|_ov-scroll-)/;
const scrollLane = lookRule(
  'ov/scroll-lane',
  "the frame of a view keeps the lane of its scrollbar within the view's right inset (ViewFrame, the page host): say what your part is with `data-ov-scrolls` (styles/base.css), and write no gutter, width or inset for a scrollbar of your own. (`scrollbar-width: none` is for a strip that shows none.)",
  (decl) =>
    decl.prop === 'scrollbar-gutter' ||
    (decl.prop === 'scrollbar-width' && decl.value.trim() !== 'none') ||
    (OVERFLOW.test(decl.prop) && /\bscroll\b/.test(decl.value)) ||
    decl.prop.startsWith('--_ov-scroll-') ||
    LANE_NAME.test(decl.value),
);

export default [
  createPlugin(noRingName, noRing),
  createPlugin(pageName, page),
  createPlugin(ringName, ring),
  createPlugin(layerName, layer),
  closedLine,
  stateFill,
  accentPlace,
  heightScale,
  smallMuted,
  smallCorner,
  singleCorner,
  themeNames,
  scrollLane,
];
