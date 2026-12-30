/*
 * Guards for the new trees (`packages/kit/` and `ui-next/`).
 *
 * `no-static-style` is adapted from omniviewdev/ui `scripts/eslint/css-audit-rules.mjs` (`noInlineStyles`) at 65bbefb:
 * the old rule allowed any inline object whose keys were CSS variables, and a public `style` passthrough. Here a `style` is
 * allowed only as a data parameter: an object of custom properties whose values are computed. A static value is a class,
 * and there is no passthrough (strategy R7).
 */

import path from 'node:path';

const MENU_DIRECTORY = path.resolve(import.meta.dirname, '../src/components/Menu');

const STATIC_NODE_TYPES = ['Literal'];

/** True when the expression can be evaluated without running the program: a literal, or an operator over literals. */
function isStatic(node) {
  if (node === undefined || node === null) return true;
  if (STATIC_NODE_TYPES.includes(node.type)) return true;
  if (node.type === 'TemplateLiteral') return node.expressions.length === 0;
  if (node.type === 'UnaryExpression') return isStatic(node.argument);
  if (node.type === 'BinaryExpression' || node.type === 'LogicalExpression')
    return isStatic(node.left) && isStatic(node.right);
  if (
    node.type === 'TSAsExpression' ||
    node.type === 'TSSatisfiesExpression' ||
    node.type === 'TSNonNullExpression'
  ) {
    return isStatic(node.expression);
  }
  return false;
}

function unwrap(node) {
  let current = node;
  while (
    current?.type === 'TSAsExpression' ||
    current?.type === 'TSTypeAssertion' ||
    current?.type === 'TSSatisfiesExpression' ||
    current?.type === 'TSNonNullExpression'
  ) {
    current = current.expression;
  }
  return current;
}

function propertyName(property) {
  if (property.computed) return undefined;
  if (property.key.type === 'Literal') return String(property.key.value);
  if (property.key.type === 'Identifier') return property.key.name;
  return undefined;
}

export const noStaticStyle = {
  meta: {
    type: 'problem',
    docs: {
      description:
        'Allow an inline style only as a data parameter: custom properties with computed values',
    },
    messages: {
      notObject:
        'A style is an inline object of custom properties with computed values (a data parameter). Anything else is a class in a CSS Module.',
      notCustomProperty:
        '"{{name}}" is not a custom property. An inline style carries data parameters only (`--name`); presentation is a CSS Module.',
      staticValue:
        '"{{name}}" has a static value. A value that does not change is a rule in a CSS Module, not an inline style.',
    },
    schema: [],
  },
  create(context) {
    return {
      JSXAttribute(node) {
        if (node.name.type !== 'JSXIdentifier' || node.name.name !== 'style') return;
        const container = node.value;
        if (container?.type !== 'JSXExpressionContainer') {
          context.report({ node, messageId: 'notObject' });
          return;
        }
        const expression = unwrap(container.expression);
        if (expression?.type !== 'ObjectExpression') {
          context.report({ node, messageId: 'notObject' });
          return;
        }
        for (const property of expression.properties) {
          if (property.type !== 'Property') {
            context.report({ node: property, messageId: 'notObject' });
            continue;
          }
          const name = propertyName(property);
          if (name === undefined || !name.startsWith('--')) {
            context.report({
              node: property,
              messageId: 'notCustomProperty',
              data: { name: name ?? '[computed]' },
            });
          } else if (isStatic(unwrap(property.value))) {
            context.report({ node: property, messageId: 'staticValue', data: { name } });
          }
        }
      },
    };
  },
};

const RESTYLE_PROPS = ['className', 'style'];
const ATTRIBUTE_TYPE_PATTERN = /(?:HTML|DOM|SVG|Aria)Attributes|ComponentProps|HTMLProps/;

function heritageName(node) {
  const expression = node.expression ?? node.id;
  if (expression?.type === 'Identifier') return expression.name;
  if (expression?.type === 'TSQualifiedName') return expression.right.name;
  if (expression?.type === 'MemberExpression') return expression.property.name;
  return '';
}

function importsMenuTrigger(callee, context) {
  for (let scope = context.sourceCode.getScope(callee); scope !== null; scope = scope.upper) {
    const binding = scope.set.get(callee.name);
    if (binding === undefined) continue;
    const definition = binding.defs[0];
    if (
      binding.defs.length !== 1 ||
      definition?.type !== 'ImportBinding' ||
      definition.node.type !== 'ImportSpecifier'
    )
      return false;
    if (definition.node.imported.name !== 'menuTrigger') return false;
    const source = definition.parent.source.value;
    return (
      source === '@omniviewdev/kit' ||
      (source.startsWith('.') &&
        path.resolve(path.dirname(context.physicalFilename), source) === MENU_DIRECTORY)
    );
  }
  return false;
}

/** In the kit: a part's props are closed. No `className`, no `style`, no HTML attribute types, no spread of unknown props onto the DOM. */
export const closedProps = {
  meta: {
    type: 'problem',
    docs: {
      description:
        'Kit parts have closed props: no className, no style, no HTML attributes, no spread onto the DOM',
    },
    messages: {
      restyleProp:
        '"{{name}}" must not be a prop of a kit part. Parts are closed (strategy R7): a variant or a typed layout prop, or the plugin\'s own CSS Module.',
      attributeTypes:
        'A kit part must not take {{name}}: props are closed. Declare each prop; `data-*` passes through `dataAttributes()`.',
      spread:
        'Spreading props lets a caller restyle the part. Only `dataAttributes(...)` and the kit’s `menuTrigger(...)` may be spread.',
    },
    schema: [],
  },
  create(context) {
    return {
      TSPropertySignature(node) {
        const name = propertyName(node);
        if (name !== undefined && RESTYLE_PROPS.includes(name))
          context.report({ node, messageId: 'restyleProp', data: { name } });
      },
      ObjectPattern(node) {
        for (const property of node.properties) {
          if (property.type !== 'Property') continue;
          const name = propertyName(property);
          if (name !== undefined && RESTYLE_PROPS.includes(name)) {
            context.report({ node: property, messageId: 'restyleProp', data: { name } });
          }
        }
      },
      TSInterfaceHeritage(node) {
        const name = heritageName(node);
        if (ATTRIBUTE_TYPE_PATTERN.test(name))
          context.report({ node, messageId: 'attributeTypes', data: { name } });
      },
      TSExpressionWithTypeArguments(node) {
        const name = heritageName(node);
        if (ATTRIBUTE_TYPE_PATTERN.test(name))
          context.report({ node, messageId: 'attributeTypes', data: { name } });
      },
      TSTypeReference(node) {
        const name =
          node.typeName.type === 'Identifier'
            ? node.typeName.name
            : (node.typeName.right?.name ?? '');
        if (ATTRIBUTE_TYPE_PATTERN.test(name))
          context.report({ node, messageId: 'attributeTypes', data: { name } });
      },
      JSXSpreadAttribute(node) {
        const argument = unwrap(node.argument);
        const sanctioned =
          argument?.type === 'CallExpression' &&
          argument.callee.type === 'Identifier' &&
          (argument.callee.name === 'dataAttributes' ||
            importsMenuTrigger(argument.callee, context));
        if (!sanctioned) context.report({ node, messageId: 'spread' });
      },
    };
  },
};

/** In a consumer: a part imported from the kit takes no `className` and no `style`. The types already say so; this says why, and holds for `any`. */
export const noRestyle = {
  meta: {
    type: 'problem',
    docs: {
      description: 'Do not pass className or style to a component imported from @omniviewdev/kit',
    },
    messages: {
      restyle:
        '"{{name}}" cannot be passed to <{{component}}>: kit parts are closed (strategy R7). Use its variants and layout props, or put your own element and CSS Module around it.',
    },
    schema: [],
  },
  create(context) {
    const kitComponents = new Set();
    return {
      ImportDeclaration(node) {
        if (node.source.value !== '@omniviewdev/kit') return;
        for (const specifier of node.specifiers) {
          if (specifier.type === 'ImportSpecifier') kitComponents.add(specifier.local.name);
        }
      },
      JSXOpeningElement(node) {
        if (node.name.type !== 'JSXIdentifier' || !kitComponents.has(node.name.name)) return;
        for (const attribute of node.attributes) {
          if (attribute.type !== 'JSXAttribute' || attribute.name.type !== 'JSXIdentifier')
            continue;
          if (RESTYLE_PROPS.includes(attribute.name.name)) {
            context.report({
              node: attribute,
              messageId: 'restyle',
              data: { name: attribute.name.name, component: node.name.name },
            });
          }
        }
      },
    };
  },
};

/** A glyph has no box at rest: `ghost`, the part's default, or the one accented command of a view (`primary`). */
export const noBoxedIconButton = {
  meta: {
    type: 'problem',
    docs: { description: 'Do not give an IconButton the box of a push button' },
    messages: {
      boxed:
        'An IconButton has no box: leave `variant` out. A command that needs a box to be seen has a word (Button).',
    },
    schema: [],
  },
  create(context) {
    return {
      JSXOpeningElement(node) {
        if (node.name.type !== 'JSXIdentifier' || node.name.name !== 'IconButton') return;
        for (const attribute of node.attributes) {
          if (
            attribute.type === 'JSXAttribute' &&
            attribute.name.name === 'variant' &&
            attribute.value?.value === 'secondary'
          ) {
            context.report({ node: attribute, messageId: 'boxed' });
          }
        }
      },
    };
  },
};

const WRITE_MESSAGE =
  'Do not write custom properties at run time (strategy R6): flip an attribute, or bind a value on one leaf with an inline `style` of custom properties.';

/**
 * Custom properties are never written at run time (strategy R6): theme, density and text size flip by attribute, and a
 * per-instance value goes through one leaf's inline `style` (see no-static-style), never through the root.
 */
export const noRuntimeStyleWrite = {
  meta: {
    type: 'problem',
    docs: {
      description: 'No custom property writes, document root or body style, or cssText at run time',
    },
    messages: {
      setProperty: WRITE_MESSAGE,
      root: 'Do not touch the document root or body style: the theme is data-ov-* attributes on <html> and static CSS.',
      cssText: 'Do not assign cssText: an inline style is a data parameter on one leaf.',
    },
    schema: [],
  },
  create(context) {
    return {
      CallExpression(node) {
        if (
          node.callee.type === 'MemberExpression' &&
          node.callee.property.name === 'setProperty'
        ) {
          context.report({ node, messageId: 'setProperty' });
        }
      },
      MemberExpression(node) {
        const { object, property } = node;
        if (
          property.name === 'style' &&
          object.type === 'MemberExpression' &&
          ['documentElement', 'body'].includes(object.property.name)
        ) {
          context.report({ node, messageId: 'root' });
        }
      },
      AssignmentExpression(node) {
        if (node.left.type === 'MemberExpression' && node.left.property.name === 'cssText')
          context.report({ node, messageId: 'cssText' });
      },
    };
  },
};

const TOKEN_NAME = /--ov-/;

/** TypeScript refers to a token through tokenVar(), which is checked against the generated names. A raw string is not checked. */
export const noRawTokenString = {
  meta: {
    type: 'problem',
    docs: { description: 'Name a token through tokenVar(), never as a raw string' },
    messages: {
      raw: 'Refer to a token with tokenVar("--ov-…"): a misspelled raw string is not checked.',
    },
    schema: [],
  },
  create(context) {
    return {
      Literal(node) {
        if (typeof node.value !== 'string' || !TOKEN_NAME.test(node.value)) return;
        // The one place a literal name belongs is the argument of tokenVar().
        if (node.parent.type === 'CallExpression' && node.parent.callee.name === 'tokenVar') return;
        context.report({ node, messageId: 'raw' });
      },
      TemplateElement(node) {
        if (TOKEN_NAME.test(node.value.raw)) context.report({ node, messageId: 'raw' });
      },
    };
  },
};

/** A key of the visual store, and not a sentence that begins with the word. */
const CONNECTION_KEY = /^conn:(?!\s)/;
/** What draws a connection in another way than by its identity: kept for the plugins that use it, and for no new code. */
const DEPRECATED = new Set([
  'connectionVisualKey',
  'avatarColorOf',
  'AvatarShape',
  'TabTooltipConnection',
]);
/** Where the kit's `Avatar` comes from: the package, and inside it the part's own folder. */
const KIT = /^@omniviewdev\/kit$|(?:^|\/)Avatar$/;

/** What stands for a connection is made in one place, `connectionIdentity`, so that every surface asks the visual store for the same tile. */
export const noHandMadeIdentity = {
  meta: {
    type: 'problem',
    docs: { description: 'Make the identity of a connection with connectionIdentity()' },
    messages: {
      handMade:
        'Use connectionIdentity({ plugin, key, name }) and hand it to the part as `identity`: a key made here can differ from the one the host keeps. An avatar of a person takes `person`.',
    },
    schema: [],
  },
  create(context) {
    /** What this file calls the kit's `Avatar`, and the kit as a whole. */
    const avatars = new Set();
    const kits = new Set();
    const report = (node) => context.report({ node, messageId: 'handMade' });
    const isAvatar = (name) =>
      name.type === 'JSXIdentifier'
        ? avatars.has(name.name)
        : name.type === 'JSXMemberExpression' &&
          name.object.type === 'JSXIdentifier' &&
          kits.has(name.object.name) &&
          name.property.name === 'Avatar';
    /** `{ visual, name }`, also as one side of a choice. */
    const isMade = (node) =>
      node?.type === 'ConditionalExpression'
        ? isMade(node.consequent) || isMade(node.alternate)
        : node?.type === 'ObjectExpression' &&
          ['visual', 'name'].every((key) =>
            node.properties.some((one) => one.type === 'Property' && one.key.name === key),
          );
    return {
      JSXAttribute(node) {
        if (node.name.name === 'identity' && isMade(node.value?.expression)) report(node);
      },
      Property(node) {
        if (node.key.name === 'identity' && isMade(node.value)) report(node);
      },
      ImportDeclaration(node) {
        if (!KIT.test(node.source.value)) return;
        for (const one of node.specifiers) {
          if (one.type === 'ImportNamespaceSpecifier') kits.add(one.local.name);
          if (one.type === 'ImportSpecifier' && one.imported.name === 'Avatar')
            avatars.add(one.local.name);
        }
      },
      ImportSpecifier(node) {
        if (DEPRECATED.has(node.imported.name)) report(node);
      },
      MemberExpression(node) {
        const { property, computed } = node;
        if (DEPRECATED.has(computed ? property.value : property.name)) report(node);
      },
      Literal(node) {
        if (typeof node.value === 'string' && CONNECTION_KEY.test(node.value)) report(node);
      },
      TemplateLiteral(node) {
        if (CONNECTION_KEY.test(node.quasis[0].value.raw)) report(node);
      },
      JSXOpeningElement(node) {
        if (!isAvatar(node.name)) return;
        // What a spread holds is not known here.
        const isKnown = node.attributes.every((one) => one.type === 'JSXAttribute');
        const isWhole = node.attributes.some(
          (one) =>
            one.type === 'JSXAttribute' &&
            (one.name.name === 'identity' || one.name.name === 'person'),
        );
        if (isKnown && !isWhole) report(node);
      },
    };
  },
};

// A closed model (pure TypeScript under ui-next/shell) names every module it may take. `no-restricted-imports` cannot say "nothing but these": it lists what is refused, and does not see
// `import()` or `require()`. A specifier that starts `./` is a sibling. `names` lets a module in for those names only. Test support is for `testing.ts`.
export const closedImports = {
  meta: {
    type: 'problem',
    docs: { description: 'Import only siblings and the listed modules' },
    messages: {
      foreign: '"{{specifier}}" is not on this folder\'s list of imports (.oxlintrc.json).',
      testing: '"{{specifier}}" is test support, which only testing.ts imports.',
    },
    schema: [{ type: 'object' }],
  },
  create(context) {
    const { allow = [], names = {} } = context.options[0] ?? {};
    const isTestSupport = path.basename(context.filename) === 'testing.ts';

    const check = (node, source, members) => {
      const specifier =
        source?.type === 'Literal'
          ? String(source.value)
          : source?.type === 'TemplateLiteral' && source.expressions.length === 0
            ? source.quasis[0].value.cooked
            : undefined;
      // A specifier that is computed names no module to check, so it is refused.
      if (specifier === undefined) {
        context.report({ node, messageId: 'foreign', data: { specifier: 'a computed path' } });
        return;
      }
      if (!isTestSupport && specifier.includes('testing')) {
        context.report({ node, messageId: 'testing', data: { specifier } });
      }
      if (specifier.startsWith('./') || allow.includes(specifier)) return;
      if (members?.length && members.every((member) => names[specifier]?.includes(member))) return;
      context.report({ node, messageId: 'foreign', data: { specifier } });
    };
    const imported = (node) =>
      node.specifiers.map((one) =>
        one.type === 'ImportSpecifier' ? (one.imported.name ?? one.imported.value) : undefined,
      );

    return {
      ImportDeclaration: (node) => check(node, node.source, imported(node)),
      ExportNamedDeclaration: (node) => {
        if (node.source) check(node, node.source);
      },
      ExportAllDeclaration: (node) => check(node, node.source),
      ImportExpression: (node) => check(node, node.source),
      TSImportType: (node) => check(node, node.source ?? node.argument?.literal ?? node.argument),
      CallExpression: (node) => {
        if (node.callee.type === 'Identifier' && node.callee.name === 'require')
          check(node, node.arguments[0]);
      },
    };
  },
};

// The models know no plugin: the words of the fixture plugins stand nowhere in them but in comments.
export const noPluginNames = {
  meta: {
    type: 'problem',
    docs: { description: 'Name no plugin in the code of a model' },
    messages: { plugin: '"{{word}}" is a plugin\'s name: the model knows no plugin.' },
    schema: [{ type: 'array', items: { type: 'string' } }],
  },
  create(context) {
    const words = new RegExp(context.options[0].join('|'), 'gi');
    return {
      Program(node) {
        const source = context.sourceCode;
        let code = source.text;
        for (const { range } of source.getAllComments()) {
          code = code.slice(0, range[0]) + ' '.repeat(range[1] - range[0]) + code.slice(range[1]);
        }
        for (const found of code.matchAll(words)) {
          const loc = {
            start: source.getLocFromIndex(found.index),
            end: source.getLocFromIndex(found.index + found[0].length),
          };
          context.report({ node, loc, messageId: 'plugin', data: { word: found[0] } });
        }
      },
    };
  },
};

/** What writes a date or a clock in a form of its own. `toLocaleString` is also a number's, so it is refused only of a `new Date(…)`. */
const CLOCKS = new Set(['toLocaleDateString', 'toLocaleTimeString', 'toTimeString']);

/** `Intl.DateTimeFormat().resolvedOptions()` writes nothing: it asks for the zone. */
const asksZone = (node) => node.parent.parent?.property?.name === 'resolvedOptions';

/** A time is said by one part, in the zone and the form of the person's system, so that no two clocks of a page differ. */
export const oneClock = {
  meta: {
    type: 'problem',
    docs: { description: 'Say a time with timeText()' },
    messages: {
      clock:
        "Say a time with timeText(at, style) of the kit: it is in the zone, the order and the hours of the person's system, as every other time in the window.",
    },
    schema: [],
  },
  create(context) {
    const report = (node) => context.report({ node, messageId: 'clock' });
    return {
      MemberExpression(node) {
        const name = node.property.type === 'Identifier' ? node.property.name : undefined;
        if (
          CLOCKS.has(name) ||
          (name === 'DateTimeFormat' && node.object.name === 'Intl' && !asksZone(node)) ||
          (name === 'toLocaleString' &&
            node.object.type === 'NewExpression' &&
            node.object.callee.name === 'Date')
        ) {
          report(node);
        }
      },
    };
  },
};

export default {
  meta: { name: 'kit' },
  rules: {
    'no-static-style': noStaticStyle,
    'closed-props': closedProps,
    'no-restyle': noRestyle,
    'no-boxed-icon-button': noBoxedIconButton,
    'no-runtime-style-write': noRuntimeStyleWrite,
    'no-raw-token-string': noRawTokenString,
    'no-hand-made-identity': noHandMadeIdentity,
    'closed-imports': closedImports,
    'no-plugin-names': noPluginNames,
    'one-clock': oneClock,
  },
};
