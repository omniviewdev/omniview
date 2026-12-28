const tanstackHooks = new Map([
  ['useQuery', null],
  ['useInfiniteQuery', null],
  ['useSuspenseQuery', null],
  ['useSuspenseInfiniteQuery', null],
]);

// These runtime hooks expose queries under a named field. The resolved-target
// hook is deliberately absent: it withholds stale authority during a fetch.
const runtimeHooks = new Map([
  ['useConnections', 'connections'],
  ['useResourceTypes', 'resourceTypes'],
]);
const queryModules = new Map([
  ['@tanstack/react-query', tanstackHooks],
  [
    '@omniviewdev/runtime',
    new Map([...runtimeHooks, ['useResources', 'resources'], ['useResource', 'resource']]),
  ],
  ['@omniviewdev/runtime/ui/v2', runtimeHooks],
]);

const busyFields = new Set(['isFetching', 'isRefetching']);
const unreadableFields = new Set([
  'isPending',
  'isLoading',
  'isInitialLoading',
  'isPlaceholderData',
]);
const equality = new Set(['===', '!==', '==', '!=']);
const transparent = new Set([
  'ChainExpression',
  'TSAsExpression',
  'TSNonNullExpression',
  'TSSatisfiesExpression',
  'TSTypeAssertion',
]);
const fallbackName =
  /(?:Skeleton(?:Body|Page|Table|Rows|View)?|Loading(?:Body|Page|State|View|Screen|Content|Fallback|Placeholder)?|PendingBody)$/;
const indicatorRoles = new Set(['status', 'progressbar', 'meter']);
const indicatorName = /(?:Spinner|Indicator|Progress(?:Bar|Ring)?|Badge|Icon|Status)$/;
const rendersContent = (kind) => kind === 'content';
const replacesContent = (kind) => kind === 'empty' || kind === 'fallback' || kind === 'indicator';

// Initializers form a graph, not a tree. Stop matching rather than expanding
// repeated aliases indefinitely or treating an unexamined guard as absent.
const candidateBudget = 128;

function unwrap(node) {
  while (transparent.has(node?.type)) node = node.expression;
  return node;
}

function propertyName(node, computed = false) {
  if (node?.type === 'Identifier' && !computed) return node.name;
  if (node?.type === 'Literal' && typeof node.value === 'string') return node.value;
}

function importsFrom(node) {
  const hooks = queryModules.get(node.parent.source?.value);
  if (!hooks || node.parent.importKind === 'type' || node.importKind === 'type') return;
  if (node.type === 'ImportNamespaceSpecifier') return { hooks };
  if (node.type !== 'ImportSpecifier') return;
  const name = propertyName(node.imported);
  if (hooks.has(name)) return { resultField: hooks.get(name) };
}

function memberOf(value, name) {
  if (!value || name === undefined) return;
  if (value.hooks?.has(name)) return { resultField: value.hooks.get(name) };
  if (!value.query) return;
  if (value.wrapper === name) return { query: value.query };
  if (!value.wrapper && !value.field) return { query: value.query, field: name };
}

function destructuredSource(node, pattern, source) {
  if (node === pattern) return source;
  const property = node.parent;
  if (
    property?.type !== 'Property' ||
    property.value !== node ||
    property.parent.type !== 'ObjectPattern'
  )
    return;
  return memberOf(
    destructuredSource(property.parent, pattern, source),
    propertyName(property.key, property.computed),
  );
}

export const noBackgroundFetchContentReset = {
  meta: {
    type: 'problem',
    schema: [],
    messages: {
      contentReset:
        'A background fetch can hide readable content. Keep it mounted; guard the initial load or show a refresh indicator instead.',
    },
  },
  create(context) {
    const { sourceCode } = context;
    const origins = new WeakMap();
    const blockReturns = new WeakMap();
    const earlyReturns = [];
    let hasQueryImports = false;
    let work = 0;

    function startCandidate() {
      if (!hasQueryImports) return false;
      work = candidateBudget;
      return true;
    }

    function definition(node) {
      for (let scope = sourceCode.getScope(node); scope; scope = scope.upper) {
        const variable = scope.set.get(node.name);
        if (variable) return variable.defs.length === 1 ? variable.defs[0] : undefined;
      }
    }

    function declaration(def, reference) {
      // Only follow immutable, earlier initializers. This also rules out alias cycles.
      if (
        def?.type === 'Variable' &&
        def.parent.kind === 'const' &&
        def.node.init?.range[1] <= reference.range[0]
      ) {
        return def.node;
      }
    }

    function initializer(node) {
      if (node.type !== 'Identifier') return;
      const def = definition(node);
      const declared = declaration(def, node);
      if (declared && declared.id === def.name) return declared.init;
    }

    function origin(input) {
      if (work-- <= 0) return;
      const node = unwrap(input);
      if (!node) return;
      if (origins.has(node)) return origins.get(node);
      let result;
      if (node.type === 'Identifier') {
        const def = definition(node);
        const declared = declaration(def, node);
        if (def?.type === 'ImportBinding') result = importsFrom(def.node);
        else if (declared)
          result = destructuredSource(def.name, declared.id, origin(declared.init));
      } else if (node.type === 'MemberExpression') {
        result = memberOf(origin(node.object), propertyName(node.property, node.computed));
      } else if (node.type === 'CallExpression') {
        const field = origin(node.callee)?.resultField;
        if (field !== undefined) result = { query: node, wrapper: field };
      }
      if (work >= 0) origins.set(node, result);
      return result;
    }

    function comparison(node, truth) {
      if (node.type !== 'BinaryExpression' || !equality.has(node.operator)) return;
      const left = unwrap(node.left);
      const right = unwrap(node.right);
      const eq = truth === node.operator.startsWith('=');
      if (left.type === 'Literal' || (left.type === 'Identifier' && left.name === 'undefined'))
        return { subject: right, value: left, eq };
      return { subject: left, value: right, eq };
    }

    function requiresUnreadable(input, truth, query) {
      if (work-- <= 0) return false;
      const test = unwrap(input);
      const init = initializer(test);
      if (init) return requiresUnreadable(init, truth, query);
      if (test.type === 'UnaryExpression' && test.operator === '!')
        return requiresUnreadable(test.argument, !truth, query);
      if (test.type === 'LogicalExpression' && (test.operator === '&&' || test.operator === '||')) {
        const left = requiresUnreadable(test.left, truth, query);
        return (test.operator === '&&') === truth
          ? left || requiresUnreadable(test.right, truth, query)
          : left && requiresUnreadable(test.right, truth, query);
      }
      const check = comparison(test, truth);
      if (check) {
        const { subject, value, eq } = check;
        if (typeof value.value === 'boolean' && origin(subject)?.field !== 'data') {
          return requiresUnreadable(subject, eq === value.value, query);
        }
        if (!eq) return false;
        const read = origin(subject);
        if (read?.query !== query) return false;
        if (read.field === 'status') return value.value === 'pending';
        return (
          read.field === 'data' &&
          ((value.type === 'Literal' && value.value === null) ||
            (value.type === 'Identifier' && value.name === 'undefined' && !definition(value)) ||
            (value.type === 'UnaryExpression' && value.operator === 'void'))
        );
      }
      const read = origin(test);
      return (
        read?.query === query && (truth ? unreadableFields.has(read.field) : read.field === 'data')
      );
    }

    function protectedRead(node, query) {
      for (let child = node, parent = node.parent; parent; child = parent, parent = parent.parent) {
        if (parent.type === 'IfStatement' || parent.type === 'ConditionalExpression') {
          if (
            child !== parent.test &&
            requiresUnreadable(parent.test, child === parent.consequent, query)
          )
            return true;
        } else if (
          parent.type === 'LogicalExpression' &&
          child === parent.right &&
          parent.operator !== '??'
        ) {
          if (requiresUnreadable(parent.left, parent.operator === '&&', query)) return true;
        } else if (
          parent.type === 'ArrowFunctionExpression' ||
          parent.type === 'FunctionDeclaration' ||
          parent.type === 'FunctionExpression'
        ) {
          break;
        }
      }
      return false;
    }

    function resets(input, truth, branch, guards) {
      if (work-- <= 0) return false;
      const test = unwrap(input);
      const init = initializer(test);
      if (init) return resets(init, truth, branch, guards);
      if (test.type === 'UnaryExpression' && test.operator === '!')
        return resets(test.argument, !truth, branch, guards);
      if (test.type === 'LogicalExpression' && (test.operator === '&&' || test.operator === '||')) {
        // When both sides are required, either can protect the other's fetch flag.
        if ((test.operator === '&&') === truth) {
          return (
            resets(test.left, truth, branch, { test: test.right, truth, guards }) ||
            resets(test.right, truth, branch, { test: test.left, truth, guards })
          );
        }
        return (
          resets(test.left, truth, branch, guards) || resets(test.right, truth, branch, guards)
        );
      }
      const check = comparison(test, truth);
      if (check && typeof check.value.value === 'boolean')
        return resets(check.subject, check.eq === check.value.value, branch, guards);
      if (!truth) return false;
      const read = origin(test);
      if (!busyFields.has(read?.field)) return false;
      for (let guard = guards; guard; guard = guard.guards) {
        if (requiresUnreadable(guard.test, guard.truth, read.query)) return false;
      }
      return !protectedRead(branch, read.query);
    }

    function canReset(test, truth, branch) {
      return resets(test, truth, branch) && work >= 0;
    }

    function renderKind(input) {
      if (work-- <= 0) return;
      const node = unwrap(input);
      if (!node) return 'empty';
      if (node.type === 'JSXElement') {
        let tag = node.openingElement.name;
        if (
          tag.name === 'progress' ||
          tag.name === 'meter' ||
          node.openingElement.attributes.some(
            (attribute) =>
              attribute.type === 'JSXAttribute' &&
              attribute.name.name === 'role' &&
              indicatorRoles.has(attribute.value?.value),
          )
        )
          return 'indicator';
        if (tag.type === 'JSXMemberExpression') tag = tag.property;
        if (fallbackName.test(tag.name)) return 'fallback';
        if (indicatorName.test(tag.name)) return 'indicator';
        return 'content';
      }
      if (node.type === 'JSXFragment') return node.children.length ? 'content' : 'empty';
      if (
        node.type === 'Literal' &&
        (node.value === null || node.value === '' || typeof node.value === 'boolean')
      )
        return 'empty';
      if (node.type === 'Identifier' && node.name === 'undefined' && !definition(node))
        return 'empty';
      const init = initializer(node);
      if (init) return renderKind(init);
      if (node.type === 'ConditionalExpression') {
        if (
          rendersContent(renderKind(node.consequent)) ||
          rendersContent(renderKind(node.alternate))
        )
          return 'content';
      }
      if (node.type === 'LogicalExpression' && rendersContent(renderKind(node.right)))
        return 'content';
    }

    function report(node) {
      context.report({ node: node.test ?? node.left, messageId: 'contentReset' });
    }

    function reportSwap(node, onTrue, onFalse) {
      if (rendersContent(onFalse) && replacesContent(onTrue) && canReset(node.test, true, node))
        report(node);
      if (rendersContent(onTrue) && replacesContent(onFalse) && canReset(node.test, false, node))
        report(node);
    }

    function directReturn(node) {
      if (node?.type === 'BlockStatement') node = node.body.at(-1);
      return node?.type === 'ReturnStatement' ? node : undefined;
    }

    return {
      Program(node) {
        // Use the parser's module bindings, including imports below a view.
        const scope = sourceCode.scopeManager.acquire(node, true);
        hasQueryImports = scope?.variables.some(({ defs }) => {
          const def = defs[0];
          return def?.type === 'ImportBinding' && importsFrom(def.node) !== undefined;
        });
      },
      ConditionalExpression(node) {
        if (!startCandidate()) return;
        reportSwap(node, renderKind(node.consequent), renderKind(node.alternate));
      },
      LogicalExpression(node) {
        if (
          node.operator !== '??' &&
          startCandidate() &&
          rendersContent(renderKind(node.right)) &&
          canReset(node.left, node.operator === '||', node)
        )
          report(node);
      },
      IfStatement(node) {
        if (!startCandidate()) return;
        const consequent = directReturn(node.consequent);
        if (!consequent) return;
        const onTrue = renderKind(consequent.argument);
        const alternate = directReturn(node.alternate);
        if (alternate) {
          reportSwap(node, onTrue, renderKind(alternate.argument));
        } else if (
          !node.alternate &&
          node.parent.type === 'BlockStatement' &&
          (rendersContent(onTrue) || replacesContent(onTrue)) &&
          canReset(node.test, !rendersContent(onTrue), node)
        ) {
          earlyReturns.push({ node, needs: rendersContent(onTrue) ? 'fallback' : 'content' });
        }
      },
      ReturnStatement(node) {
        const { parent } = node;
        if (parent.type !== 'BlockStatement' || !startCandidate()) return;
        const kind = renderKind(node.argument);
        if (!kind || work < 0) return;
        let returns = blockReturns.get(parent);
        if (!returns) blockReturns.set(parent, (returns = {}));
        returns[rendersContent(kind) ? 'content' : 'fallback'] = node.range[0];
      },
      'Program:exit'() {
        for (const { node, needs } of earlyReturns) {
          if (blockReturns.get(node.parent)?.[needs] >= node.range[1]) report(node);
        }
      },
    };
  },
};
