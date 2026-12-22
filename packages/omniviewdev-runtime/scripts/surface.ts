/** One contract surface: its items, read from the code that states them, merged with the committed snapshot. */
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import ts from 'typescript';

export interface SurfaceIdentity {
  readonly id: string;
  readonly native: string;
  readonly kind: readonly string[];
  readonly direction: 'provided' | 'produced';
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

function declarations(report: string, label: string): ts.SourceFile {
  const [start, end, extra] = report.matchAll(/^```(.*)$/gm);
  assert.ok(start && (start[1] === 'ts' || start[1] === 'typescript') && end && end[1] === '' && !extra,
    `Expected one fenced TypeScript block in ${label}`);
  // Parse as a module, not an ambient .d.ts where unexported declarations can be implicitly public.
  return ts.createSourceFile('report.ts', report.slice(start.index + start[0].length, end.index), ts.ScriptTarget.Latest, true);
}

function isPublic(declaration: ts.Declaration, file: ts.SourceFile): boolean {
  if (declaration.getSourceFile() !== file || (ts.getCombinedModifierFlags(declaration) & (ts.ModifierFlags.Private | ts.ModifierFlags.Protected))) {
    return false;
  }
  if (ts.isPropertyDeclaration(declaration) || ts.isMethodDeclaration(declaration) || ts.isGetAccessorDeclaration(declaration) || ts.isSetAccessorDeclaration(declaration)) {
    return !ts.isPrivateIdentifier(declaration.name);
  }
  return true;
}

/**
 * The items of an API report: `export:<name>` for each export, and `member:<Type>.<path>` for every member of every
 * shape that an export reaches: of the exported types, of the types the report declares and does not export, and of the
 * objects written inside them (`(0)` is a function's first parameter, `()` its result).
 */
export function typescriptItems(report: string, label: string): SurfaceItems {
  const file = declarations(report, label);
  // Only the report and TypeScript's utility types (Pick, Readonly, Record, ...) participate. The installed
  // versions of imported packages must not contribute their members to a snapshot.
  const options: ts.CompilerOptions = { strict: true, noResolve: true, types: [], lib: ['lib.es5.d.ts'], target: ts.ScriptTarget.ESNext };
  const host = ts.createCompilerHost(options);
  const program = ts.createProgram([file.fileName], options, {
    ...host,
    getSourceFile: (name, ...args) => name === file.fileName ? file : host.getSourceFile(name, ...args),
  });
  const errors = program.getSyntacticDiagnostics(file);
  if (errors.length > 0) {
    throw new Error(ts.formatDiagnostics(errors, host));
  }
  for (const statement of file.statements) {
    if (ts.isExportDeclaration(statement) && !statement.exportClause) {
      throw new Error(`${label} must enumerate exports, not export *`);
    }
    if (!ts.isDeclarationStatement(statement) && !ts.isVariableStatement(statement) && !ts.isEmptyStatement(statement)) {
      throw new Error(`Unexpected statement in ${label}: ${statement.getText(file)}`);
    }
  }

  const checker = program.getTypeChecker();
  const entry = checker.getSymbolAtLocation(file);
  assert.ok(entry, `Expected a module in ${label}`);
  const keys = new Set<string>();
  const required = new Set<string>();

  function member(key: string, optional: boolean): void {
    keys.add(key);
    if (!optional) {
      required.add(key);
    }
  }

  function members(owner: string, type: ts.Type): void {
    // A consumer can narrow a union and use a member present on only one branch.
    if (type.isUnionOrIntersection()) {
      for (const part of type.types) {
        members(owner, part);
      }
    } else if (type.flags & ts.TypeFlags.Object) {
      for (const property of checker.getPropertiesOfType(type)) {
        // A mapped type such as Record<'a' | 'b', T> can supply named properties without declarations.
        // A unique symbol's name carries a checker-made number; the declaration walk names it by its text.
        if (property.flags & ts.SymbolFlags.Prototype || property.getName().startsWith('__@')
          || (property.declarations && !property.declarations.some((d) => isPublic(d, file)))) {
          continue;
        }
        member(`member:${owner}.${property.getName()}`, Boolean(property.flags & ts.SymbolFlags.Optional));
      }
    }
  }

  const resolve = (symbol: ts.Symbol): ts.Symbol =>
    symbol.flags & ts.SymbolFlags.Alias ? checker.getAliasedSymbol(symbol) : symbol;
  const exports = checker.getExportsOfModule(entry).map((exported) => ({ name: exported.getName(), symbol: resolve(exported) }));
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
    if (exported.has(symbol) || reached.has(symbol) || symbol.flags & ts.SymbolFlags.TypeParameter
      || !symbol.declarations?.some((d) => d.getSourceFile() === file && !ts.isImportSpecifier(d))) {
      return;
    }
    reached.add(symbol);
    queue.push({ name: symbol.getName(), symbol });
  }

  /** The members written in a type, and the declarations it names. `path` is the member path that leads to `node`. */
  function walk(node: ts.Node, path: string): void {
    if (ts.isTypeReferenceNode(node)) {
      reference(node.typeName);
    } else if (ts.isExpressionWithTypeArguments(node)) {
      reference(node.expression);
    } else if (ts.isTypeQueryNode(node)) {
      reference(node.exprName);
    } else if (ts.isTypeLiteralNode(node) || ts.isInterfaceDeclaration(node) || ts.isClassDeclaration(node)) {
      if (!ts.isTypeLiteralNode(node)) {
        node.typeParameters?.forEach((parameter) => walk(parameter, path));
        node.heritageClauses?.forEach((clause) => walk(clause, path));
      }
      for (const child of node.members) {
        if ((ts.getCombinedModifierFlags(child) & (ts.ModifierFlags.Private | ts.ModifierFlags.Protected))
          || (child.name && ts.isPrivateIdentifier(child.name))) {
          continue;
        }
        if (!child.name) {
          walk(child, path);
          continue;
        }
        const name = ts.isIdentifier(child.name) || ts.isStringLiteral(child.name) || ts.isNumericLiteral(child.name)
          ? child.name.text : child.name.getText(file);
        const inner = `${path}.${name}`;
        member(`member:${inner}`, 'questionToken' in child && child.questionToken !== undefined);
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
      members(name, checker.getDeclaredTypeOfSymbol(symbol));
    }
    // The value side includes enum members, static class members and exported objects.
    if (symbol.flags & ts.SymbolFlags.Value) {
      members(name, checker.getTypeOfSymbolAtLocation(symbol, file));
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
      if (declaration.getSourceFile() === file && !ts.isImportSpecifier(declaration) && !ts.isSourceFile(declaration)
        && !ts.isModuleDeclaration(declaration)) {
        walk(declaration, name);
      }
    }
  }
  assert.ok(keys.size > 0, `No exports in ${label}`);
  return { keys, required };
}

const maxSchemaDepth = 32;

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
      assert.ok(node.$ref.startsWith('#/$defs/') && target, `The schema reference ${node.$ref} is not a definition of it`);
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
    for (const branch of [...node.anyOf ?? [], ...node.oneOf ?? [], ...node.allOf ?? []]) {
      walk(branch, at, depth + 1);
    }
  }

  walk(root, '', 0);
  return { keys, required };
}

/** The names a module serves: its own, and `default`, which is the module itself to an importer. */
export function moduleItems(module: object): SurfaceItems {
  const names = Object.keys(module).filter((name) => name !== '__esModule');
  return { keys: new Set([...names, 'default'].map((name) => `export:${name}`)), required: new Set() };
}

/**
 * A removal that the owner approved for this major. It permits the listed exports, and the members of those exports,
 * to leave the snapshot once, at `revision`, which is the revision that the removal produces. After that revision
 * the entry stays as the record and permits nothing; it fails if a listed export exists again.
 */
export interface OwnerApprovedRemoval {
  readonly surface: string;
  /** Export names; for a type that is not exported, its name; for a schema surface, the key paths. */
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
    reason: 'The owner chose to remove useResources from the plugin entry in place, with no new major (V3 PR 14b).',
    revision: 13,
  },
];

/** The name that owns an item: `export:Name` and `member:Name.field` share it; a schema key owns itself. */
function owner(key: string): string {
  const name = key.slice(key.indexOf(':') + 1);
  return key.startsWith('member:') ? name.slice(0, name.indexOf('.')) : name;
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
  const current = new Set([...keys].map(owner));
  const known = new Set([...history.keys()].map(owner));
  for (const entry of removals.filter((candidate) => candidate.surface === surface)) {
    assert.ok(entry.exports.length > 0 && entry.exports.every((name) => /^[\w$.[\]{}]+$/.test(name)), 'An approved removal must list exports');
    assert.ok(Number.isSafeInteger(entry.pr) && entry.pr > 0 && entry.reason.length > 0, 'An approved removal needs a pull request and a reason');
    assert.ok(Number.isSafeInteger(entry.revision) && entry.revision > 0, 'An approved removal needs the revision that it produces');
    for (const name of entry.exports) {
      assert.ok(!current.has(name), `Approved removal of ${name} from ${surface} names an export that still exists`);
    }
    if (last >= entry.revision) {
      continue;
    }
    assert.equal(entry.revision, last + 1, `An approved removal for revision ${String(entry.revision)} cannot apply to revision ${String(last)}`);
    for (const name of entry.exports) {
      assert.ok(known.has(name), `Approved removal of ${name} from ${surface} names an export that the snapshot never had`);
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
  return history.has(`export:${container}`) || history.has(`member:${container}`)
    || [...history.keys()].some((known) => known.startsWith(`member:${container}.`));
}

const itemKey = /^(?:export|member|key):[\x21-\x7e]+$/;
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
  const { id, native, kind, direction } = identity;
  const { keys, required } = current;
  const history = new Map<string, number>();
  let revision = 0;
  if (previous !== undefined) {
    const { items, revision: last } = previous;
    assert.equal(previous.id, id, `Expected a ${id} snapshot`);
    assert.ok(Number.isSafeInteger(last) && last >= 0, 'Invalid snapshot revision');
    assert.ok(Array.isArray(items) && items.length > 0, 'Expected snapshot items');
    for (const item of items) {
      const { key, since } = item;
      assert.ok(Object.keys(item).length === 2 && typeof key === 'string' && itemKey.test(key), 'Invalid snapshot item');
      assert.ok(Number.isSafeInteger(since) && since >= 0 && since <= last, `Invalid since revision for ${key}`);
      assert.ok(!history.has(key), `Duplicate snapshot item: ${key}`);
      history.set(key, since);
    }
    const permitted = permittedRemovals(id, removals, keys, history, last);
    for (const key of history.keys()) {
      assert.ok(keys.has(key) || permitted.has(owner(key)), `Removed ${key} from ${id}; a removal requires a new major`);
    }
    if (direction === 'produced') {
      for (const key of required) {
        assert.ok(history.has(key) || !containerExisted(key, history),
          `New required member ${key} in ${id}; a plugin built before it does not supply it`);
      }
    }
    const changed = [...history.keys()].some((key) => !keys.has(key)) || [...keys].some((key) => !history.has(key));
    revision = changed ? last + 1 : last;
    assert.ok(Number.isSafeInteger(revision), 'Snapshot revision overflow');
  }
  const items = [...keys].sort().map((key) => {
    assert.ok(itemKey.test(key) && key.length <= maxKeyBytes, `Invalid contract item key: ${key}`);
    return { key, since: history.get(key) ?? revision };
  });
  return { id, native, revision, kind, direction, digest: itemsDigest(items), items };
}
