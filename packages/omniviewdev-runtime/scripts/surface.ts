/** One contract surface: its items, read from the code that states them, merged with the committed snapshot. */
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import ts from 'typescript';

export interface SurfaceIdentity {
  readonly id: string;
  readonly native: string;
  readonly kind: readonly string[];
  readonly direction: 'provided' | 'produced';
  /**
   * For a produced surface: the types whose values the host supplies, which may gain required members. A type that is
   * not named here is taken to be supplied by a plugin.
   */
  readonly hostSupplied?: readonly string[];
}

/** A snapshot file, with its members in the order `contract.MarshalSnapshot` writes them. */
export interface Snapshot {
  readonly id: string;
  readonly native: string;
  readonly revision: number;
  readonly kind: readonly string[];
  readonly direction: string;
  readonly digest: string;
  readonly items: readonly { readonly key: string; readonly since: number }[];
}

export interface SurfaceItems {
  readonly keys: ReadonlySet<string>;
  /** The keys a producer must supply: members with no `?`, and the schema's `required` names. */
  readonly required: ReadonlySet<string>;
}

/** SHA-256 over each item's key length, key and revision, one per line: `contract.ItemsDigest`. */
export function itemsDigest(items: Snapshot['items']): string {
  const hash = createHash('sha256');
  for (const { key, since } of items) {
    hash.update(`${String(Buffer.byteLength(key))}:${key} ${String(since)}\n`);
  }
  return `sha256:${hash.digest('hex')}`;
}

function declarations(report: string, label: string, fileName = 'report.ts'): ts.SourceFile {
  const [start, end, extra] = report.matchAll(/^```(.*)$/gm);
  assert.ok(
    start && (start[1] === 'ts' || start[1] === 'typescript') && end && end[1] === '' && !extra,
    `Expected one fenced TypeScript block in ${label}`,
  );
  // Parse as a module, not an ambient .d.ts where unexported declarations can be implicitly public.
  return ts.createSourceFile(
    fileName,
    report.slice(start.index + start[0].length, end.index),
    ts.ScriptTarget.Latest,
    true,
  );
}

function isPublic(declaration: ts.Declaration, files: ReadonlySet<ts.SourceFile>): boolean {
  if (
    !files.has(declaration.getSourceFile()) ||
    ts.getCombinedModifierFlags(declaration) &
      (ts.ModifierFlags.Private | ts.ModifierFlags.Protected)
  ) {
    return false;
  }
  if (
    ts.isPropertyDeclaration(declaration) ||
    ts.isMethodDeclaration(declaration) ||
    ts.isGetAccessorDeclaration(declaration) ||
    ts.isSetAccessorDeclaration(declaration)
  ) {
    return !ts.isPrivateIdentifier(declaration.name);
  }
  return true;
}

export interface ReportOptions {
  /** The reports of the host's own entries that this one imports from, by specifier: their types decide what a picked or mapped member is. */
  readonly imports?: Readonly<Record<string, string>>;
  /** Also lists the members of each branch of a discriminated union, as `member:<Type>[<field>=<value>].<name>`. */
  readonly branches?: boolean;
}

/** The values that a member of each branch can hold to tell the branches apart, or `undefined` when it cannot. */
function tags(
  checker: ts.TypeChecker,
  parts: readonly ts.Type[],
  name: string,
  at: ts.Node,
): string[] | undefined {
  const values = parts.map((part) => {
    const property = part.getProperty(name);
    const type = property && checker.getTypeOfSymbolAtLocation(property, at);
    return type &&
      type.flags &
        (ts.TypeFlags.StringLiteral | ts.TypeFlags.NumberLiteral | ts.TypeFlags.BooleanLiteral)
      ? encodeURIComponent(checker.typeToString(type).replace(/^"(.*)"$/s, '$1')).replaceAll(
          '.',
          '%2E',
        )
      : undefined;
  });
  return values.every((value) => value !== undefined) && new Set(values).size > 1
    ? values
    : undefined;
}

/**
 * The items of an API report: `export:<name>` for each export, and `member:<Type>.<path>` for every member of every
 * shape that an export reaches: of the exported types, of the types the report declares and does not export, and of the
 * objects written or computed inside them (`(0)` is a function's first parameter, `()` its result).
 */
export function typescriptItems(
  report: string,
  label: string,
  { imports = {}, branches = false }: ReportOptions = {},
): SurfaceItems {
  const file = declarations(report, label);
  // Only the reports and TypeScript's utility types (Pick, Readonly, Record, ...) participate. The installed
  // versions of imported packages must not contribute their members to a snapshot.
  const imported = new Map(
    Object.entries(imports).map(([specifier, text]) => {
      const name = `${specifier.replaceAll(/\W/g, '-')}.ts`;
      return [specifier, declarations(text, specifier, name)] as const;
    }),
  );
  const sources = new Map([file, ...imported.values()].map((source) => [source.fileName, source]));
  const reports = new Set(sources.values());
  const own = new Set([file]);
  const options: ts.CompilerOptions = {
    strict: true,
    types: [],
    lib: ['lib.es5.d.ts'],
    target: ts.ScriptTarget.ESNext,
  };
  const host = ts.createCompilerHost(options);
  const program = ts.createProgram([file.fileName], options, {
    ...host,
    getSourceFile: (name, ...args) => sources.get(name) ?? host.getSourceFile(name, ...args),
    // Nothing else resolves: an import of any other package is `any`.
    resolveModuleNameLiterals: (literals) =>
      literals.map((literal) => {
        const found = imported.get(literal.text);
        return {
          resolvedModule: found && { resolvedFileName: found.fileName, extension: ts.Extension.Ts },
        };
      }),
  });
  const errors = program.getSyntacticDiagnostics(file);
  if (errors.length > 0) {
    throw new Error(ts.formatDiagnostics(errors, host));
  }
  for (const statement of file.statements) {
    if (ts.isExportDeclaration(statement) && !statement.exportClause) {
      throw new Error(`${label} must enumerate exports, not export *`);
    }
    if (
      !ts.isDeclarationStatement(statement) &&
      !ts.isVariableStatement(statement) &&
      !ts.isEmptyStatement(statement)
    ) {
      throw new Error(`Unexpected statement in ${label}: ${statement.getText(file)}`);
    }
  }

  const checker = program.getTypeChecker();
  const entry = checker.getSymbolAtLocation(file);
  assert.ok(entry, `Expected a module in ${label}`);
  const keys = new Set<string>();
  // What the text of a declaration says, and what the resolved type says, which wins: `Partial<{ a: string }>` writes
  // `a` without a `?` and has it optional. A key is required where any of its resolved shapes requires it.
  const written = new Set<string>();
  const resolved = new Map<string, boolean>();

  /** The properties of an object type that are declared in `files`, or have no declaration. */
  const properties = (type: ts.Type, files: ReadonlySet<ts.SourceFile>): ts.Symbol[] =>
    type.flags & (ts.TypeFlags.Object | ts.TypeFlags.Intersection)
      ? checker.getPropertiesOfType(type).filter(
          (property) =>
            // A mapped type such as Record<'a' | 'b', T> can supply named properties without declarations.
            // A unique symbol's name carries a checker-made number; the declaration walk names it by its text.
            !(property.flags & ts.SymbolFlags.Prototype) &&
            !property.getName().startsWith('__@') &&
            (!property.declarations || property.declarations.some((d) => isPublic(d, files))),
        )
      : [];

  function record(key: string, property: ts.Symbol): void {
    keys.add(key);
    resolved.set(key, resolved.get(key) === true || !(property.flags & ts.SymbolFlags.Optional));
  }

  function members(owner: string, type: ts.Type, files: ReadonlySet<ts.SourceFile>): void {
    // A consumer can narrow a union and use a member present on only one branch.
    if (type.isUnion()) {
      for (const part of type.types) {
        members(owner, part, files);
      }
      return;
    }
    for (const property of properties(type, files)) {
      record(`member:${owner}.${property.getName()}`, property);
    }
  }

  /** A member that one branch newly requires is new to that branch even when another branch has its name. */
  function branchMembers(path: string, type: ts.Type): void {
    if (!branches || !type.isUnion()) {
      return;
    }
    const parts = type.types.filter(
      (part) => !(part.flags & (ts.TypeFlags.Undefined | ts.TypeFlags.Null)),
    );
    if (!parts.every((part) => part.flags & (ts.TypeFlags.Object | ts.TypeFlags.Intersection))) {
      return;
    }
    for (const field of parts[0]
      ?.getProperties()
      .map((property) => property.getName())
      .sort() ?? []) {
      const values = tags(checker, parts, field, file);
      if (values) {
        parts.forEach((part, index) => {
          for (const property of checker.getPropertiesOfType(part)) {
            if (
              !property.getName().startsWith('__@') &&
              (!property.declarations || property.declarations.some((d) => isPublic(d, reports)))
            ) {
              record(`member:${path}[${field}=${values[index]}].${property.getName()}`, property);
            }
          }
        });
        return;
      }
    }
  }

  /** Whether a type depends on a type parameter, so that what it keeps is not known here. */
  function generic(node: ts.Node): boolean {
    if (ts.isInferTypeNode(node)) {
      return true;
    }
    if (ts.isTypeReferenceNode(node)) {
      const found = checker.getSymbolAtLocation(node.typeName);
      if (found && found.flags & ts.SymbolFlags.TypeParameter) {
        return true;
      }
    }
    return ts.forEachChild(node, generic) === true;
  }

  /**
   * Whether a type node can drop members of what it is written over (`Pick`, `Omit`, `Record`, an indexed access), so
   * that only the type it computes says what is there. A container of the library, such as an array, is not one.
   */
  function projected(node: ts.Node): ts.Type | undefined {
    if (ts.isMappedTypeNode(node)) {
      // Named keys are members of the result. Open keys (`string`, a type parameter) leave only what the template writes.
      const mapped = checker.getTypeFromTypeNode(node);
      return checker.getPropertiesOfType(mapped).length > 0 &&
        checker.getIndexInfosOfType(mapped).length === 0
        ? mapped
        : undefined;
    }
    const name = ts.isTypeReferenceNode(node)
      ? node.typeName
      : ts.isExpressionWithTypeArguments(node)
        ? node.expression
        : undefined;
    if (name) {
      const found = checker.getSymbolAtLocation(name);
      const symbol = found && resolve(found);
      if (
        !symbol ||
        !(symbol.flags & ts.SymbolFlags.TypeAlias) ||
        !symbol.declarations?.every((d) => !reports.has(d.getSourceFile()))
      ) {
        return undefined;
      }
    } else if (!ts.isIndexedAccessTypeNode(node)) {
      return undefined;
    }
    const depends = generic(node);
    // `{ [K in Keys]: Shape }[Keys]` over a type parameter gives the shape, which is written there.
    if (depends && ts.isIndexedAccessTypeNode(node) && ts.isMappedTypeNode(node.objectType)) {
      return undefined;
    }
    const computed = checker.getTypeFromTypeNode(node as ts.TypeNode);
    // Over a type parameter, what every instance has is what its constraint has.
    const type = (depends ? checker.getBaseConstraintOfType(computed) : undefined) ?? computed;
    // Over an import that does not resolve, or over a bare type parameter, nothing is computed: what is written is
    // what there is.
    const open =
      type.flags & ts.TypeFlags.Any ||
      (depends &&
        !type.isUnion() &&
        checker.getPropertiesOfType(type).length === 0 &&
        checker.getIndexInfosOfType(type).length === 0);
    return open ? undefined : type;
  }

  const projecting = new Set<ts.Type | ts.Node>();

  /** The members a computed type has, and what is inside them. Its operands add nothing: they may hold members it drops. */
  function project(path: string, type: ts.Type): void {
    if (projecting.has(type)) {
      return;
    }
    projecting.add(type);
    if (type.isUnion()) {
      branchMembers(path, type);
      for (const part of type.types) {
        project(path, part);
      }
    } else {
      for (const property of properties(type, reports)) {
        const inner = `${path}.${property.getName()}`;
        record(`member:${inner}`, property);
        inside(inner, property);
      }
      // Only a mapped type's index has no declaration to walk; a written one is walked where it stands.
      for (const info of checker.getIndexInfosOfType(type)) {
        value(path, info.type);
      }
    }
    projecting.delete(type);
  }

  /** What a projected member holds: as its declaration writes it, or as its type says when the projection changed it. */
  function inside(path: string, property: ts.Symbol): void {
    const type = checker.getTypeOfSymbolAtLocation(property, file);
    const declaration = property.declarations?.find((d) => reports.has(d.getSourceFile()));
    const written =
      declaration && (ts.isPropertySignature(declaration) || ts.isPropertyDeclaration(declaration))
        ? declaration.type
        : undefined;
    const node =
      declaration && ts.isFunctionLike(declaration)
        ? declaration
        : written &&
            checker.getNonNullableType(checker.getTypeFromTypeNode(written)) ===
              checker.getNonNullableType(type)
          ? written
          : undefined;
    if (!node) {
      value(path, type);
    } else if (!projecting.has(node)) {
      projecting.add(node);
      walk(node, path);
      projecting.delete(node);
    }
  }

  const valuing = new Set<ts.Type>();

  /** The members inside a type that has no node to walk. A type the reports name is listed under its own name. */
  function value(path: string, type: ts.Type): void {
    if (valuing.has(type)) {
      return;
    }
    valuing.add(type);
    // A type that is new at every step never repeats: a path this long is one, and it is not listed short.
    assert.ok(
      path.split('.').length <= maxMemberDepth,
      `A type of ${label} nests without end at ${path.slice(0, 200)}`,
    );
    valueOf(path, type);
    valuing.delete(type);
  }

  function valueOf(path: string, type: ts.Type): void {
    if (type.isUnion()) {
      branchMembers(path, type);
      for (const part of type.types) {
        value(path, part);
      }
      return;
    }
    const named =
      type.aliasSymbol ??
      (type.symbol && type.symbol.flags & (ts.SymbolFlags.Interface | ts.SymbolFlags.Class)
        ? type.symbol
        : undefined);
    if (named?.declarations?.some((d) => reports.has(d.getSourceFile()))) {
      return;
    }
    if (checker.isArrayType(type) || checker.isTupleType(type)) {
      for (const element of checker.getTypeArguments(type as ts.TypeReference)) {
        value(path, element);
      }
      return;
    }
    for (const signature of type.getCallSignatures()) {
      signature
        .getParameters()
        .forEach((parameter, index) =>
          value(`${path}.(${String(index)})`, checker.getTypeOfSymbolAtLocation(parameter, file)),
        );
      value(`${path}.()`, signature.getReturnType());
    }
    project(path, type);
  }

  const resolve = (symbol: ts.Symbol): ts.Symbol =>
    symbol.flags & ts.SymbolFlags.Alias ? checker.getAliasedSymbol(symbol) : symbol;
  const exports = checker
    .getExportsOfModule(entry)
    .map((exported) => ({ name: exported.getName(), symbol: resolve(exported) }));
  const exported = new Set(exports.map(({ symbol }) => symbol));
  const reached = new Set<ts.Symbol>();
  const queue = [...exports];

  /** Queues the declaration of the report that a name refers to. An exported one is queued already. */
  function reference(name: ts.Node): void {
    const found = checker.getSymbolAtLocation(name);
    if (!found) {
      return;
    }
    const symbol = resolve(found);
    if (
      exported.has(symbol) ||
      reached.has(symbol) ||
      symbol.flags & ts.SymbolFlags.TypeParameter ||
      !symbol.declarations?.some((d) => d.getSourceFile() === file && !ts.isImportSpecifier(d))
    ) {
      return;
    }
    reached.add(symbol);
    queue.push({ name: symbol.getName(), symbol });
  }

  /** Queues every declaration that a type names, and adds no member. */
  function references(node: ts.Node): void {
    if (ts.isTypeReferenceNode(node)) {
      reference(node.typeName);
    } else if (ts.isExpressionWithTypeArguments(node)) {
      reference(node.expression);
    } else if (ts.isTypeQueryNode(node)) {
      reference(node.exprName);
    }
    ts.forEachChild(node, references);
  }

  /** The members of a type, and the declarations it names. `path` is the member path that leads to `node`. */
  function walk(node: ts.Node, path: string): void {
    const projection = projected(node);
    if (projection) {
      project(path, projection);
      references(node);
      return;
    }
    // The keys of a mapped type that is read by its own keys are not members of what is read.
    if (
      ts.isIndexedAccessTypeNode(node) &&
      ts.isMappedTypeNode(node.objectType) &&
      node.objectType.type
    ) {
      references(node);
      walk(node.objectType.type, path);
      return;
    }
    // An intersection drops nothing, and the members of an imported operand are only in its computed type.
    if (ts.isIntersectionTypeNode(node)) {
      members(path, checker.getTypeFromTypeNode(node), reports);
    } else if (ts.isConditionalTypeNode(node)) {
      // The two tested types are not in the result.
      references(node.checkType);
      references(node.extendsType);
      walk(node.trueType, path);
      walk(node.falseType, path);
      return;
    }
    if (ts.isUnionTypeNode(node)) {
      branchMembers(path, checker.getTypeFromTypeNode(node));
    }
    if (ts.isTypeReferenceNode(node)) {
      reference(node.typeName);
    } else if (ts.isExpressionWithTypeArguments(node)) {
      reference(node.expression);
    } else if (ts.isTypeQueryNode(node)) {
      reference(node.exprName);
    } else if (
      ts.isTypeLiteralNode(node) ||
      ts.isInterfaceDeclaration(node) ||
      ts.isClassDeclaration(node)
    ) {
      if (!ts.isTypeLiteralNode(node)) {
        node.typeParameters?.forEach((parameter) => walk(parameter, path));
        node.heritageClauses?.forEach((clause) => walk(clause, path));
      }
      for (const child of node.members) {
        if (
          ts.getCombinedModifierFlags(child) &
            (ts.ModifierFlags.Private | ts.ModifierFlags.Protected) ||
          (child.name && ts.isPrivateIdentifier(child.name))
        ) {
          continue;
        }
        if (!child.name) {
          walk(child, path);
          continue;
        }
        const name =
          ts.isIdentifier(child.name) ||
          ts.isStringLiteral(child.name) ||
          ts.isNumericLiteral(child.name)
            ? child.name.text
            : child.name.getText(file);
        const inner = `${path}.${name}`;
        keys.add(`member:${inner}`);
        if (!('questionToken' in child && child.questionToken !== undefined)) {
          written.add(`member:${inner}`);
        }
        walk(child, inner);
      }
      return;
    } else if (ts.isFunctionLike(node)) {
      node.typeParameters?.forEach((parameter) => walk(parameter, path));
      node.parameters.forEach((parameter, index) => {
        if (parameter.type) {
          walk(parameter.type, `${path}.(${String(index)})`);
        }
      });
      if (node.type) {
        walk(node.type, `${path}.()`);
      }
      return;
    }
    ts.forEachChild(node, (child) => walk(child, path));
  }

  for (const { name } of exports) {
    keys.add(`export:${name}`);
  }
  // The queue grows while it is read: a declaration names others.
  for (const { name, symbol } of queue) {
    if (symbol.flags & ts.SymbolFlags.Type) {
      const declared = checker.getDeclaredTypeOfSymbol(symbol);
      members(name, declared, own);
      branchMembers(name, declared);
    }
    // The value side includes enum members, static class members and exported objects.
    if (symbol.flags & ts.SymbolFlags.Value) {
      members(name, checker.getTypeOfSymbolAtLocation(symbol, file), own);
    }
    if (symbol.flags & ts.SymbolFlags.Namespace) {
      for (const inner of checker.getExportsOfModule(symbol)) {
        const target = resolve(inner);
        if (!exported.has(target) && !reached.has(target)) {
          reached.add(target);
          queue.push({ name: target.getName(), symbol: target });
        }
      }
    }
    for (const declaration of symbol.declarations ?? []) {
      if (
        declaration.getSourceFile() === file &&
        !ts.isImportSpecifier(declaration) &&
        !ts.isSourceFile(declaration) &&
        !ts.isModuleDeclaration(declaration)
      ) {
        walk(declaration, name);
      }
    }
  }
  assert.ok(keys.size > 0, `No exports in ${label}`);
  return {
    keys,
    required: new Set([...keys].filter((key) => resolved.get(key) ?? written.has(key))),
  };
}

const maxSchemaDepth = 32;
const maxMemberDepth = 24;

interface Schema {
  readonly $ref?: string;
  readonly $defs?: Readonly<Record<string, Schema>>;
  readonly properties?: Readonly<Record<string, Schema>>;
  readonly required?: readonly string[];
  readonly items?: Schema;
  readonly additionalProperties?: boolean | Schema;
  readonly anyOf?: readonly Schema[];
  readonly oneOf?: readonly Schema[];
  readonly allOf?: readonly Schema[];
}

/** `key:<path>` for every property a JSON Schema names, as the SDK spells its manifest keys: `key:points[].id`. */
export function schemaItems(text: string): SurfaceItems {
  const root = JSON.parse(text) as Schema;
  const keys = new Set<string>();
  const required = new Set<string>();

  function walk(node: Schema, at: string, depth: number): void {
    assert.ok(depth <= maxSchemaDepth, `The schema nests too deeply at ${at}`);
    if (node.$ref !== undefined) {
      const target = root.$defs?.[node.$ref.replace('#/$defs/', '')];
      assert.ok(
        node.$ref.startsWith('#/$defs/') && target,
        `The schema reference ${node.$ref} is not a definition of it`,
      );
      walk(target, at, depth + 1);
      return;
    }
    for (const [name, child] of Object.entries(node.properties ?? {})) {
      const path = at === '' ? name : `${at}.${name}`;
      keys.add(`key:${path}`);
      if (node.required?.includes(name)) {
        required.add(`key:${path}`);
      }
      walk(child, path, depth + 1);
    }
    if (node.items) {
      walk(node.items, `${at}[]`, depth + 1);
    }
    if (typeof node.additionalProperties === 'object') {
      walk(node.additionalProperties, `${at}{}`, depth + 1);
    }
    for (const branch of [...(node.anyOf ?? []), ...(node.oneOf ?? []), ...(node.allOf ?? [])]) {
      walk(branch, at, depth + 1);
    }
  }

  walk(root, '', 0);
  return { keys, required };
}

/** The names a module serves: its own, and `default`, which is the module itself to an importer. */
export function moduleItems(module: object): SurfaceItems {
  const names = Object.keys(module).filter((name) => name !== '__esModule');
  return {
    keys: new Set([...names, 'default'].map((name) => `export:${name}`)),
    required: new Set(),
  };
}

/**
 * A removal that the owner approved for this major. It permits the listed exports, and the members of those exports,
 * to leave the snapshot once, at `revision`, which is the revision that the removal produces. After that revision
 * the entry stays as the record and permits nothing; it fails if a listed export exists again.
 */
export interface OwnerApprovedRemoval {
  readonly surface: string;
  /**
   * Export names; for a type that is not exported, its name; for a schema surface, the key paths. One member that
   * leaves while its owner stays is named by its path, `Row.label`, or `State[kind=ready].message` for one branch.
   */
  readonly exports: readonly string[];
  readonly pr: number;
  readonly reason: string;
  readonly revision: number;
}

/** Each entry is an owner decision. Any other removal needs a new major. */
export const approvedRemovals: readonly OwnerApprovedRemoval[] = [
  {
    surface: 'host/ui-runtime@2',
    exports: ['useResources', 'UseResourcesOptions', 'AcquiredResourcePage'],
    pr: 1505,
    reason:
      'The owner chose to remove useResources from the plugin entry in place, with no new major (V3 PR 14b).',
    revision: 13,
  },
  {
    surface: 'host/ui-runtime@2',
    exports: [
      'GraphHistoryCause',
      'GraphHistoryChangeKind',
      'GraphHistoryChanges',
      'GraphHistoryCoverage',
      'GraphHistoryCoverageResult',
      'GraphHistoryEdge',
      'GraphHistoryEdgeChange',
      'GraphHistoryEndReason',
      'GraphHistoryGap',
      'GraphHistoryMatch',
      'GraphHistoryMatches',
      'GraphHistoryNeighbourhood',
      'GraphHistoryNode',
      'GraphHistoryNodeChange',
      'GraphHistoryOrigin',
      'GraphHistoryPopulation',
      'GraphHistoryPopulationCoverage',
      'GraphHistoryResource',
      'GraphHistorySense',
      'GraphHistoryTruncation',
      'GraphHistoryUnit',
      'GraphHistoryUnread',
      'GraphHistoryUnreadReason',
      'GraphHistoryVersion',
      'GraphHistoryVersions',
      'GraphHistoryVia',
      'HistoryChangeV1',
      'HistoryChangesRequestV1',
      'HistoryCoverageRequestV1',
      'HistoryDouble',
      'HistoryDoubleRead',
      'HistoryFindRequestV1',
      'History' + 'HostV1',
      'HistoryInfoV1',
      'HistoryNeighbourhoodRequestV1',
      'HistoryOperation',
      'HistoryOperations',
      'HistoryReadOptionsV1',
      'HistoryShowRequestV1',
      'HistoryShowResultV1',
      'HistoryVersionsRequestV1',
      'createHistoryDouble',
      // Types the removed handle named without exporting them.
      'GraphHistoryAttributeCount',
      'GraphHistoryChangeRun',
      'GraphHistoryCount',
      'GraphHistoryCountRow',
      'GraphHistoryCounts',
      'GraphHistoryDangling',
      'GraphHistoryIndexing',
      'GraphHistoryKeysLeft',
      'GraphHistoryLeftOut',
      'GraphHistoryLinkCut',
      'GraphHistoryRelationshipCount',
      'GraphHistorySkipped',
      'GraphHistoryStub',
      'GraphHistoryViaKey',
    ],
    pr: 1645,
    reason:
      'The owner chose to replace the history handle of a page by `ctx.graph` in place, with no new major (G8 PR 5b).',
    revision: 24,
  },
  {
    surface: 'host/ui-contribution@1',
    exports: ['ContextV1.history', 'CustomPageContextV1.history', 'SidebarContextV1.history'],
    pr: 1645,
    reason:
      'The owner chose to replace the history handle of a page by `ctx.graph` in place, with no new major (G8 PR 5b).',
    revision: 1,
  },
  {
    surface: 'host/ui-runtime@2',
    exports: ['Binding.first', 'ResourcesBinding.first'],
    pr: 1761,
    reason:
      'A list has one way to show its rows while it loads, so the option goes in place, with no new major (DQ13).',
    revision: 33,
  },
  {
    surface: 'host/ui-runtime@2',
    exports: ['GraphChangeRun.paramsHash', 'GraphWatchRunChange.paramsHash'],
    pr: 1846,
    reason:
      'The owner dropped the parameter digest of a run, so the member goes in place, with no new major (P10).',
    revision: 36,
  },
  {
    surface: 'host/ui-extensions@2',
    exports: ['GraphChangeRun.paramsHash', 'GraphWatchRunChange.paramsHash'],
    pr: 1846,
    reason:
      'The owner dropped the parameter digest of a run, so the member goes in place, with no new major (P10).',
    revision: 6,
  },
  {
    surface: 'host/kit@0',
    exports: ['PageHeaderProps.layout'],
    pr: 2132,
    reason:
      "The owner approved removing the header's layout slot: the Data sources page, its only user, has the switch in its tabs' row.",
    revision: 39,
  },
  {
    surface: 'host/ui-runtime@2',
    exports: [
      'useMetricObservation',
      'useTableMetricObservation',
      'useMetricCatalog',
      'useGraphSignalDemand',
      'GraphSignalDemand',
      'GraphSignalSubject',
      'MetricCatalog',
      'MetricDescriptor',
      'MetricObservation',
      'MetricSource',
      'MetricTarget',
      'MetricTargetReference',
      'PreparedMetricPoint',
      'PreparedMetricReference',
      'PreparedMetricResult',
      'PreparedMetricUnit',
      'TableMetricObservation',
      'UseMetricCatalogOptions',
      'UseMetricObservationOptions',
      'UseTableMetricObservationOptions',
    ],
    pr: 2501,
    reason:
      'The owner approved on 27 December 2026 that the finite metric hooks and their types leave the plugin entry before 0.37, with no new major. No plugin calls them.',
    revision: 66,
  },
  {
    surface: 'host/ui-contribution@1',
    exports: [
      'ListQuickFilter',
      'ListQuickFilters',
      'ListPageDefinition.quickFilters',
      'ListFilterDefinition.quickFilters',
      'ListFilterCatalog.legacy',
    ],
    pr: 2506,
    reason:
      'The owner approved on 27 December 2026 that quick filters and the legacy filter map of list pages leave before 0.37, with no new major.',
    revision: 27,
  },
  {
    surface: 'host/ui-extensions@2',
    exports: [
      'defineViewOffer',
      'defineMenuOffer',
      'defineItemOffer',
      'defineCellOffer',
      'ColumnOfferV1',
      'CellWhenV1',
      // Types the removed builders named without exporting them, and members the one builder has no more.
      'CellOffer',
      'CellPoint',
      'CellTest',
      'CheckHost',
      'CheckItem',
      'CheckLinked',
      'CheckOptions',
      'CheckedAction.point',
      'CheckedTarget',
      'CheckedTargets',
      'HostBuilder',
      'HostOffer',
      'HostOptions',
      'ItemOffer',
      'ItemOptions',
      'KindBuilder',
      'Match',
      'OfferBuilder',
      'OneToFour',
      'Options',
      'PanelOptions',
      'PluginOffers.action',
      'PluginOffers.fields',
      'PluginOffers.id',
      'PluginOffers.kind',
      'PluginOffers.label',
      'PluginOffers.opens',
      'PluginOffers.optional',
      'PluginOffers.protocol',
      'PluginOffers.published',
      'PluginOffers.requests',
      'PluginOffers.schema',
      'PluginOffers.targets',
      'Target',
      'AnyFieldTest',
      'CheckFacts',
      'FactBuilder',
      'FactOptions',
      'ResourcePointOf',
    ],
    pr: 2397,
    reason:
      'The owner approved on 27 December 2026, for 0.37: defineViewOffer, defineMenuOffer, defineItemOffer and defineCellOffer go ("The new form replaces them"). The other names are types used only by them.',
    revision: 16,
  },
  {
    surface: 'host/ui-extensions@2',
    exports: ['FilledFactV1', 'MenuActionItemV1.fill', 'CheckedAction.fill', 'MenuAction.fill'],
    pr: 2397,
    reason:
      'The owner approved on 27 December 2026, for 0.37: `fill` on a menu action goes ("The new form replaces them"). The other names are types used only by it.',
    revision: 16,
  },
  {
    surface: 'host/extension-manifest@2',
    exports: ['offers[].action.fill'],
    pr: 2397,
    reason:
      'The owner approved on 27 December 2026, for 0.37: `fill` on a menu action goes ("The new form replaces them"). This is its member of the packed manifest.',
    revision: 8,
  },
  {
    surface: 'host/ui-runtime@2',
    exports: ['LentBinding'],
    pr: 2397,
    reason:
      'The owner approved on 27 December 2026, for 0.37: `of` on a lent binding goes ("The new form replaces them"). LentBinding is the type used only by it.',
    revision: 66,
  },
  {
    surface: 'host/ui-runtime@2',
    exports: [
      'openLogSession',
      'LogSessionOpenRequest',
      'LogSessionOrigin',
      'LogSessionSnapshot.endMessage',
    ],
    // The number of the pull request that lands it.
    pr: 2804,
    reason:
      'The owner said on 1 January 2027: "I want all the old paths gone so it\'s all using the proper signals sdk". `openSignalLogs` is the one way to a log. The other names are types used only by openLogSession, and a member that nothing else sets.',
    revision: 71,
  },
  {
    surface: 'host/kit@0',
    exports: [
      'LogFeedBatch.droppedBySource',
      'LogFeedLine.replay',
      'LogSourceCounts.exact',
      'LogViewControls.showAsWritten',
      'LogViewState.asWritten',
    ],
    // The number of the pull request that lands it.
    pr: 1,
    reason:
      'The owner said on 1 January 2027: "I want all the old paths gone so it\'s all using the proper signals sdk". The host orders and colors the lines of a log now, and each of these served the copy of that work in the view.',
    revision: 89,
  },
  {
    surface: 'host/ui-runtime@2',
    exports: [
      'LogBatch',
      'LogSessionContinuation',
      'LogLine.replay',
      'LogSession.continuation',
      'LogSessionBatch.droppedBySource',
      'LogSessionOpenOptions.maxBufferedChars',
      'LogSessionOpenOptions.maxBufferedLines',
      'SignalLogRequest.opening',
    ],
    // The number of the pull request that lands it.
    pr: 1,
    reason:
      'The owner said on 1 January 2027: "I want all the old paths gone so it\'s all using the proper signals sdk". The host holds the lines of a log now, and each of these served the copy of them in the window.',
    revision: 72,
  },
];

/** An item's path: `export:Row` and `member:Row.label` are `Row` and `Row.label`. */
const itemPath = (key: string): string => key.slice(key.indexOf(':') + 1);
const branchTags = /\[[^\]]*=[^\]]*\]/g;

/** Whether an approved name permits an item to leave: the item itself or what is inside it, in any branch or in the one it names. */
function covers(name: string, key: string): boolean {
  const path = itemPath(key);
  return [path, path.replace(branchTags, '')].some(
    (candidate) =>
      candidate === name ||
      (!key.startsWith('key:') &&
        (candidate.startsWith(`${name}.`) || candidate.startsWith(`${name}[`))),
  );
}

/** The names whose removal is permitted now, after every entry has been checked against the source and the snapshot. */
function permittedRemovals(
  surface: string,
  removals: readonly OwnerApprovedRemoval[],
  keys: ReadonlySet<string>,
  history: ReadonlyMap<string, number>,
  last: number,
): Set<string> {
  const permitted = new Set<string>();
  const current = [...keys];
  const known = [...history.keys()];
  for (const entry of removals.filter((candidate) => candidate.surface === surface)) {
    assert.ok(
      entry.exports.length > 0 && entry.exports.every((name) => /^\S+$/.test(name)),
      'An approved removal must list exports',
    );
    assert.ok(
      Number.isSafeInteger(entry.pr) && entry.pr > 0 && entry.reason.length > 0,
      'An approved removal needs a pull request and a reason',
    );
    assert.ok(
      Number.isSafeInteger(entry.revision) && entry.revision > 0,
      'An approved removal needs the revision that it produces',
    );
    for (const name of entry.exports) {
      assert.ok(
        !current.some((key) => itemPath(key) === name),
        `Approved removal of ${name} from ${surface} names an export that still exists`,
      );
    }
    if (last >= entry.revision) {
      continue;
    }
    assert.equal(
      entry.revision,
      last + 1,
      `An approved removal for revision ${String(entry.revision)} cannot apply to revision ${String(last)}`,
    );
    for (const name of entry.exports) {
      assert.ok(
        known.some((key) => covers(name, key)),
        `Approved removal of ${name} from ${surface} names an export that the snapshot never had`,
      );
      permitted.add(name);
    }
  }
  return permitted;
}

/** Whether the committed snapshot had the type, or the object, that holds `key`. */
function containerExisted(key: string, history: ReadonlyMap<string, number>): boolean {
  const colon = key.indexOf(':');
  const dot = key.lastIndexOf('.');
  if (dot < 0) {
    return true; // A root key of a schema.
  }
  const container = key.slice(colon + 1, dot).replace(/(\[\]|\{\})+$/, '');
  if (key.startsWith('key:')) {
    return history.has(`key:${container}`);
  }
  return (
    history.has(`export:${container}`) ||
    history.has(`member:${container}`) ||
    [...history.keys()].some((known) => known.startsWith(`member:${container}.`))
  );
}

/**
 * Whether only branches that the union did not have require this member of the union as a whole. A plugin built before
 * builds none of them. A branch that the union had is held to its own item, `State[kind=ready].message`, and a type that
 * had no branches by the same field was one shape, which such a plugin still builds.
 */
function onlyInNewBranches(
  key: string,
  required: ReadonlySet<string>,
  history: ReadonlyMap<string, number>,
): boolean {
  const inBranches = [...required].filter(
    (other) => other !== key && other.replace(branchTags, '') === key,
  );
  const known = [...history.keys()];
  return (
    inBranches.length > 0 &&
    inBranches.every(
      (other) =>
        !history.has(other) &&
        !containerExisted(other, history) &&
        known.some((item) => item.startsWith(other.slice(0, other.lastIndexOf('=') + 1))),
    )
  );
}

/**
 * Whether a plugin is who supplies a new member. A type the host supplies turns round at each function parameter (`(0)`):
 * what a plugin passes to a host function is the plugin's to supply, and what the host passes to a callback is not.
 */
function pluginSupplies(key: string, hostSupplied: readonly string[]): boolean {
  const segments = itemPath(key).split('.');
  const host = hostSupplied.includes((segments[0] as string).replace(branchTags, ''));
  return host === (segments.filter((segment) => /^\(\d+\)/.test(segment)).length % 2 === 1);
}

const itemKey = /^(?:export|member|key|token|layer|import|negotiated):[\x21-\x7e]+$/;

const maxKeyBytes = 512;

/**
 * Preserves the first revision of every item. Only a new major may discard one, or an owner-approved removal. A surface
 * that plugins produce also refuses a new required member of a type that it already had.
 */
export function contractSurface(
  identity: SurfaceIdentity,
  current: SurfaceItems,
  previous?: Snapshot,
  removals: readonly OwnerApprovedRemoval[] = approvedRemovals,
): Snapshot {
  const { id, native, kind, direction, hostSupplied = [] } = identity;
  const { keys, required } = current;
  for (const name of hostSupplied) {
    assert.ok(
      [...keys].some((key) => key.startsWith(`member:${name}.`)),
      `${name} is marked as host-supplied in ${id}, which has no such type`,
    );
  }
  const history = new Map<string, number>();
  let revision = 0;
  if (previous !== undefined) {
    const { items, revision: last } = previous;
    assert.equal(previous.id, id, `Expected a ${id} snapshot`);
    assert.ok(Number.isSafeInteger(last) && last >= 0, 'Invalid snapshot revision');
    assert.ok(Array.isArray(items) && items.length > 0, 'Expected snapshot items');
    for (const item of items) {
      const { key, since } = item;
      assert.ok(
        Object.keys(item).length === 2 && typeof key === 'string' && itemKey.test(key),
        'Invalid snapshot item',
      );
      assert.ok(
        Number.isSafeInteger(since) && since >= 0 && since <= last,
        `Invalid since revision for ${key}`,
      );
      assert.ok(!history.has(key), `Duplicate snapshot item: ${key}`);
      history.set(key, since);
    }
    const permitted = permittedRemovals(id, removals, keys, history, last);
    for (const key of history.keys()) {
      assert.ok(
        keys.has(key) || [...permitted].some((name) => covers(name, key)),
        `Removed ${key} from ${id}; a removal requires a new major`,
      );
    }
    if (direction === 'produced') {
      for (const key of required) {
        assert.ok(
          history.has(key) ||
            !containerExisted(key, history) ||
            !pluginSupplies(key, hostSupplied) ||
            onlyInNewBranches(key, required, history),
          `New required member ${key} in ${id}; a plugin built before it does not supply it`,
        );
      }
    }
    const changed =
      [...history.keys()].some((key) => !keys.has(key)) ||
      [...keys].some((key) => !history.has(key));
    revision = changed ? last + 1 : last;
    assert.ok(Number.isSafeInteger(revision), 'Snapshot revision overflow');
  }
  const items = [...keys].sort().map((key) => {
    assert.ok(itemKey.test(key) && key.length <= maxKeyBytes, `Invalid contract item key: ${key}`);
    return { key, since: history.get(key) ?? revision };
  });
  return { id, native, revision, kind, direction, digest: itemsDigest(items), items };
}
