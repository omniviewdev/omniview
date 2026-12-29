// Tab stops on elements that are not controls. A scroll region is the one non-control that may be a Tab stop, and it says so with
// `data-ov-scroll-region` (the kit's contract: keyboard-scrollable, no ring). Keep these syntactic.

// Elements a browser already makes focusable and operable.
const INTERACTIVE_ELEMENTS = new Set([
  'a',
  'button',
  'input',
  'select',
  'textarea',
  'summary',
  'iframe',
  'audio',
  'video',
  'option',
]);
// Roles of a widget: an element with one of them is a control (or the container of a composite that manages focus).
const WIDGET_ROLES = new Set([
  'button',
  'checkbox',
  'combobox',
  'grid',
  'gridcell',
  'link',
  'listbox',
  'menu',
  'menubar',
  'menuitem',
  'menuitemcheckbox',
  'menuitemradio',
  'option',
  'radio',
  'radiogroup',
  'row',
  'scrollbar',
  'searchbox',
  'separator',
  'slider',
  'spinbutton',
  'switch',
  'tab',
  'tablist',
  'textbox',
  'toolbar',
  'tree',
  'treegrid',
  'treeitem',
  'application',
  'dialog',
  'alertdialog',
]);
const REGION_ROLES = new Set(['region', 'tabpanel']);

const attribute = (node, name) =>
  node.attributes.find((a) => a.type === 'JSXAttribute' && a.name?.name === name);

// The literal values an attribute can take: a string, a number, or the branches of a conditional or a logical expression. Anything else is unknown (undefined).
function literals(value) {
  if (value == null) {
    return undefined;
  }

  if (value.type === 'Literal') {
    return [value.value];
  }

  if (value.type === 'JSXExpressionContainer') {
    return literals(value.expression);
  }

  if (
    value.type === 'UnaryExpression' &&
    value.operator === '-' &&
    value.argument.type === 'Literal'
  ) {
    return [-value.argument.value];
  }

  if (value.type === 'ConditionalExpression') {
    const both = [literals(value.consequent), literals(value.alternate)];
    return both.some((side) => side === undefined)
      ? both.flat().filter((v) => v !== undefined)
      : both.flat();
  }

  if (value.type === 'LogicalExpression') {
    return literals(value.right);
  }

  if (value.type === 'Identifier' && value.name === 'undefined') {
    return [undefined];
  }

  return undefined;
}

// A tab stop: some branch of tabIndex is a number >= 0. A tabIndex that is a variable is unknown and not reported.
function tabStop(node) {
  const tab = attribute(node, 'tabIndex');
  const values = tab === undefined ? undefined : literals(tab.value);
  return values?.some((v) => typeof v === 'number' && v >= 0) ? tab : undefined;
}

function hostOf(node) {
  return node.name.type === 'JSXIdentifier' && /^[a-z]/.test(node.name.name)
    ? node.name.name
    : undefined;
}

const isScrollRegion = (node) => attribute(node, 'data-ov-scroll-region') !== undefined;

// The kit's focusable tooltip target: text or a mark that is a Tab stop only so that the keyboard reads its tip (`data-ov-tip-target`). It must carry the tip.
const isTipTarget = (node) =>
  attribute(node, 'data-ov-tip-target') !== undefined &&
  (attribute(node, 'data-ov-tip') !== undefined ||
    node.attributes.some((a) => a.type === 'JSXSpreadAttribute'));

// A widget ARIA has no role for: a named kind of group that handles its own keys.
const isCustomWidget = (node, roles) =>
  roles.includes('group') &&
  attribute(node, 'aria-roledescription') !== undefined &&
  attribute(node, 'onKeyDown') !== undefined;

const focusableHost = {
  create(context) {
    return {
      JSXOpeningElement(node) {
        const host = hostOf(node);
        if (
          host === undefined ||
          INTERACTIVE_ELEMENTS.has(host) ||
          isScrollRegion(node) ||
          isTipTarget(node)
        ) {
          return;
        }

        const tab = tabStop(node);
        if (tab === undefined) {
          return;
        }

        const role = attribute(node, 'role');
        const roles = role === undefined ? [] : literals(role.value);
        // A role the rule cannot read, a widget role or a region (the next rule's) is not this rule's.
        if (
          roles === undefined ||
          roles.some((r) => WIDGET_ROLES.has(r) || REGION_ROLES.has(r)) ||
          isCustomWidget(node, roles)
        ) {
          return;
        }

        context.report({
          node: tab,
          message: `<${host}> is a Tab stop but not a control. Make it a control (a native button or a widget role), or, if it is a scroll region, give it the kit's contract (data-ov-scroll-region, role="region" and a label); if it is focusable only for its tooltip, mark it data-ov-tip-target.`,
        });
      },
    };
  },
};

const regionTabStop = {
  create(context) {
    return {
      JSXOpeningElement(node) {
        if (hostOf(node) === undefined || isScrollRegion(node)) {
          return;
        }

        const role = attribute(node, 'role');
        const roles = role === undefined ? undefined : literals(role.value);
        const tab = roles?.some((r) => REGION_ROLES.has(r)) ? tabStop(node) : undefined;
        if (tab !== undefined) {
          context.report({
            node: tab,
            message:
              'A region or tabpanel that is a Tab stop is a scroll region: mark it data-ov-scroll-region so it is keyboard-scrollable and draws no ring (a ring around a whole region does not match the window geometry).',
          });
        }
      },
    };
  },
};

// The call `set.name(value)`, or undefined.
const setCall = (node, name) =>
  node?.type === 'CallExpression' &&
  node.callee.type === 'MemberExpression' &&
  node.callee.property.name === name &&
  node.arguments.length === 1
    ? node
    : undefined;

// What a removal function does, when it does only one thing.
function onlyExpression(body) {
  const only = body.type === 'BlockStatement' && body.body.length === 1 ? body.body[0] : undefined;
  let expression = only?.type === 'ExpressionStatement' ? only.expression : body;
  if (expression.type === 'UnaryExpression' && expression.operator === 'void') {
    expression = expression.argument;
  }

  // `set?.delete(x)`
  return expression.type === 'ChainExpression' ? expression.expression : expression;
}

// `set.add(x); return () => { set.delete(x) }`: a subscription written by hand. A removal that does more (stops work when the set empties) is not reported.
// The helper is not for every such pair: it takes a `Set` (not a `WeakSet`), its removal returns nothing (not `delete`'s boolean), and it keeps the set it was
// given (not a field that is replaced later, where the hand-written removal reads the new one). A place that needs one of these disables the rule on its line and says why.
const handWrittenListener = {
  create(context) {
    const text = (node) => context.sourceCode.getText(node);
    return {
      BlockStatement(node) {
        const [added, returned] = node.body.slice(-2);
        const add = added?.type === 'ExpressionStatement' && setCall(added.expression, 'add');
        const remove = returned?.type === 'ReturnStatement' ? returned.argument : undefined;
        if (
          !add ||
          (remove?.type !== 'ArrowFunctionExpression' && remove?.type !== 'FunctionExpression') ||
          remove.params.length > 0
        ) {
          return;
        }

        const taken = setCall(onlyExpression(remove.body), 'delete');
        if (
          taken !== undefined &&
          text(taken.callee.object) === text(add.callee.object) &&
          text(taken.arguments[0]) === text(add.arguments[0])
        ) {
          context.report({
            node: added,
            message:
              "A subscription written by hand: return addListener(set, listener) from this tree's listen module.",
          });
        }
      },
    };
  },
};

export default {
  meta: { name: 'layout' },
  rules: {
    'focusable-host': focusableHost,
    'region-tab-stop': regionTabStop,
    'hand-written-listener': handWrittenListener,
  },
};
