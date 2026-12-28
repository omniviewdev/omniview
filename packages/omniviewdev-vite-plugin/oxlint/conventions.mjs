/*
 * Naming and member order, as an Oxlint JS plugin: Oxlint has neither rule natively. Each rule holds what this repository
 * configured, with no options: names are judged one file at a time, without type information.
 */

// Names that are not plain identifiers have their shape set by something else: HTTP headers (`Retry-After`), Monaco theme
// tokens (`editor.foreground`), resource keys (`core::v1::Pod`), OTel attributes (`service.name`). They are not judged.
const NOT_AN_IDENTIFIER = /[^A-Za-z0-9_$]|^[0-9]/;

/** Upper case starts every hump and no two humps touch: `MyThing`, not `MYThing`. */
function isStrictPascalCase(name) {
  let upper = true;
  if (name === '') return true;
  if (name[0] !== name[0].toUpperCase() || name[0] === '_') return false;
  for (let index = 1; index < name.length; index += 1) {
    const char = name[index];
    if (char === '_') return false;
    const isUpper = char === char.toUpperCase() && char !== char.toLowerCase();
    if (upper !== isUpper) upper = !upper;
    else if (upper) return false;
  }
  return true;
}

/** No leading, trailing or doubled underscore. */
const underscoresSeparate = (name) =>
  !name.startsWith('_') && !name.endsWith('_') && !name.includes('__');

const isCamelCase = (name) =>
  name === '' || (name[0] === name[0].toLowerCase() && !name.includes('_'));
const isUpperCase = (name) =>
  name === '' || (name === name.toUpperCase() && underscoresSeparate(name));
const isSnakeCase = (name) =>
  name === '' || (name === name.toLowerCase() && underscoresSeparate(name));

/** A value name: one leading `_` or `__` (GraphQL type names, React internals) and one trailing `_` are set aside first. */
function trimmed(name) {
  const start = name.startsWith('__') ? name.slice(2) : name.startsWith('_') ? name.slice(1) : name;
  return start.endsWith('_') ? start.slice(0, -1) : start;
}

const isValueName = (name) => isCamelCase(name) || isUpperCase(name) || isStrictPascalCase(name);

/** The identifiers a binding pattern declares. */
function* bound(pattern) {
  if (!pattern) return;
  if (pattern.type === 'Identifier') yield pattern;
  else if (pattern.type === 'AssignmentPattern') yield* bound(pattern.left);
  else if (pattern.type === 'RestElement') yield* bound(pattern.argument);
  else if (pattern.type === 'ArrayPattern')
    for (const element of pattern.elements) yield* bound(element);
  else if (pattern.type === 'ObjectPattern') {
    for (const property of pattern.properties)
      yield* bound(property.type === 'RestElement' ? property.argument : property.value);
  }
}

const isFunctionValue = (node) =>
  node?.type === 'ArrowFunctionExpression' ||
  node?.type === 'FunctionExpression' ||
  node?.type === 'TSEmptyBodyFunctionExpression';

export const namingConvention = {
  meta: {
    type: 'suggestion',
    schema: [],
    messages: {
      value: '"{{name}}" must be camelCase, UPPER_CASE or PascalCase.',
      wireKey: '"{{name}}" must be camelCase, UPPER_CASE, PascalCase or snake_case.',
      type: 'Type name "{{name}}" must be PascalCase.',
    },
  },
  create(context) {
    /** `node` is an identifier, a private identifier or a literal key. */
    function value(node, wireKey = false) {
      if (!node) return;
      const name =
        node.type === 'Identifier' || node.type === 'PrivateIdentifier'
          ? node.name
          : String(node.value);
      if (NOT_AN_IDENTIFIER.test(name)) return;
      const rest = trimmed(name);
      // A payload for the Go backend has snake_case JSON fields (`resource_key`, `tail_lines`).
      if (isValueName(rest) || (wireKey && isSnakeCase(rest))) return;
      context.report({ node, messageId: wireKey ? 'wireKey' : 'value', data: { name } });
    }

    function type(node) {
      if (node && !isStrictPascalCase(node.name))
        context.report({ node, messageId: 'type', data: { name: node.name } });
    }

    const member = (node) => {
      if (!node.computed) value(node.key);
    };
    const declared = (node) => value(node.id);
    const named = (node) => type(node.id);

    return {
      FunctionDeclaration: declared,
      TSDeclareFunction: declared,
      FunctionExpression: declared,
      VariableDeclarator(node) {
        for (const id of bound(node.id)) value(id);
      },
      PropertyDefinition: member,
      TSAbstractPropertyDefinition: member,
      AccessorProperty: member,
      TSAbstractAccessorProperty: member,
      // A constructor's key is `constructor`, which passes.
      MethodDefinition: member,
      TSAbstractMethodDefinition: member,
      TSMethodSignature: member,
      TSPropertySignature(node) {
        // A property typed as a function is a method of the type; any other property is wire or prop shape.
        if (node.typeAnnotation?.typeAnnotation.type === 'TSFunctionType') member(node);
      },
      TSParameterProperty(node) {
        for (const id of bound(node.parameter)) value(id);
      },
      Property(node) {
        if (node.computed || node.parent.type === 'ObjectPattern') return;
        value(node.key, node.kind === 'init' && !isFunctionValue(node.value));
      },
      ClassDeclaration: named,
      ClassExpression: named,
      TSInterfaceDeclaration: named,
      TSTypeAliasDeclaration: named,
      TSEnumDeclaration: named,
      TSTypeParameter(node) {
        // `T`, `K` and a descriptive `TValue` pass on the same test as any type; a mapped type's key is not a declaration.
        if (
          node.parent.type === 'TSTypeParameterDeclaration' &&
          !/^T$|^[A-Z][a-zA-Z]+$/.test(node.name.name)
        )
          type(node.name);
      },
    };
  },
};

// Signatures, then static members, then fields, then the constructor, then methods; within each, public before protected before private.
const ORDER = [
  'signature',
  ...['static-field', 'static-method'].flatMap((kind) =>
    ['public', 'protected', 'private'].map((access) => `${access}-${kind}`),
  ),
  'static-field',
  'static-method',
  ...['public', 'protected'].flatMap((access) =>
    ['decorated', 'instance', 'abstract', undefined].map((scope) =>
      [access, scope, 'field'].filter(Boolean).join('-'),
    ),
  ),
  'private-decorated-field',
  'private-instance-field',
  'private-field',
  'instance-field',
  'abstract-field',
  'decorated-field',
  'field',
  'public-constructor',
  'protected-constructor',
  'private-constructor',
  'constructor',
  ...['public', 'protected'].flatMap((access) =>
    ['decorated', 'instance', 'abstract', undefined].map((scope) =>
      [access, scope, 'method'].filter(Boolean).join('-'),
    ),
  ),
  'private-decorated-method',
  'private-instance-method',
  'private-method',
  'instance-method',
  'abstract-method',
  'decorated-method',
  'method',
];
const RANK = new Map(ORDER.map((name, index) => [name, index]));

/** The group of a member as `typescript-eslint` names it, or undefined for one the order does not list (accessors, call signatures, static blocks). */
function memberKind(node) {
  switch (node.type) {
    case 'MethodDefinition':
    case 'TSAbstractMethodDefinition':
    case 'TSMethodSignature':
      return node.kind === 'method' || node.kind === 'constructor' ? node.kind : undefined;
    case 'TSConstructSignatureDeclaration':
      return 'constructor';
    case 'TSPropertySignature':
    case 'TSAbstractPropertyDefinition':
      return 'field';
    case 'PropertyDefinition':
      return node.value?.type === 'FunctionExpression' ||
        node.value?.type === 'ArrowFunctionExpression'
        ? 'method'
        : 'field';
    case 'TSIndexSignature':
      return 'signature';
    default:
      return undefined;
  }
}

/** The place of a member in ORDER. Only a class member has an access and a scope. */
function rankOf(node, inClass) {
  // An overload without a body says nothing about order.
  if (node.type === 'MethodDefinition' && node.value.type === 'TSEmptyBodyFunctionExpression')
    return undefined;
  const kind = memberKind(node);
  if (kind === undefined) return undefined;
  const groups = [];
  if (inClass && kind !== 'signature') {
    const access =
      node.accessibility ?? (node.key?.type === 'PrivateIdentifier' ? '#private' : 'public');
    if (node.decorators?.length > 0 && kind !== 'constructor')
      groups.push(`${access}-decorated-${kind}`, `decorated-${kind}`);
    if (kind !== 'constructor') {
      const scope = node.static
        ? 'static'
        : node.type.startsWith('TSAbstract')
          ? 'abstract'
          : 'instance';
      groups.push(`${access}-${scope}-${kind}`, `${scope}-${kind}`);
    }
    groups.push(`${access}-${kind}`);
  }
  groups.push(kind);
  for (const group of groups) {
    const rank = RANK.get(group);
    if (rank !== undefined) return rank;
  }
  return undefined;
}

export const memberOrdering = {
  meta: {
    type: 'suggestion',
    schema: [],
    messages: { order: 'Member "{{name}}" must be declared before all {{group}} members.' },
  },
  create(context) {
    function check(members, inClass) {
      let highest = -1;
      for (const member of members) {
        const rank = rankOf(member, inClass);
        if (rank === undefined) continue;
        if (rank < highest) {
          const name = member.key?.name ?? member.key?.value ?? memberKind(member);
          context.report({
            node: member,
            messageId: 'order',
            data: { name: String(name), group: ORDER[highest].replaceAll('-', ' ') },
          });
        } else {
          highest = rank;
        }
      }
    }
    return {
      ClassBody: (node) => check(node.body, true),
      TSInterfaceBody: (node) => check(node.body, false),
      TSTypeLiteral: (node) => check(node.members, false),
    };
  },
};

export default {
  meta: { name: 'conventions' },
  rules: { 'naming-convention': namingConvention, 'member-ordering': memberOrdering },
};
