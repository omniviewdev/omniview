// Layout and focus-ring rules for the kit's and the host's stylesheets.
// A focus ring is drawn on controls and rows only, with the ring tokens and one of the allowed offsets; a scroll region draws none.
// A ring may stand up to 4 px outside its control (2 px wide, offset at most 2 px). The layout parts keep that 4 px focus gutter;
// whether a box cuts a ring is judged at run time (packages/kit/probes/ring-clip-probe.mjs), which CSS alone cannot decide.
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
const RING = '2px solid var(--ov-focus-ring)';
// The ring is the focus token, or the private `--_ring` a form control sets to it (or to its error colour). A transparent ring is the menus' forced-colours outline.
const RINGS = new Set([RING, '2px solid var(--_ring)', '2px solid transparent', '0', 'none']);
const RING_COLOURS = new Set([
  'var(--ov-focus-ring)',
  'var(--_ring)',
  'var(--ov-error-control)',
  'var(--ov-warning-control)',
  'currentcolor',
  'transparent',
]);
const OFFSETS = new Set(['-2px', '0', '1px', '2px']);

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

// (iii) A focus ring is the ring token at one of the allowed offsets.
const ringName = 'ov/focus-ring';
const ringMessages = ruleMessages(ringName, {
  outline: (value) =>
    `A focus ring is \`outline: ${RING}\` (or 0/none to draw none; a form control's \`var(--_ring)\`), not \`${value}\`.`,
  offset: (value) =>
    `outline-offset ${value} is not a ring offset. Use -2px (inside the control) or 0, 1px, 2px (outside it, within the 4 px focus gutter).`,
});
const ring = (primary) => (root, result) => {
  if (!validateOptions(result, ringName, { actual: primary })) {
    return;
  }

  root.walkRules((rule) => {
    if (forcedColours(rule) || !rule.selectors.some((selector) => FOCUS.test(selector))) {
      return;
    }

    rule.each((decl) => {
      if (decl.type !== 'decl') {
        return;
      }

      const value = decl.value.trim();
      if (decl.prop === 'outline' && !RINGS.has(value)) {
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

export default [
  createPlugin(noRingName, noRing),
  createPlugin(pageName, page),
  createPlugin(ringName, ring),
  createPlugin(layerName, layer),
];
