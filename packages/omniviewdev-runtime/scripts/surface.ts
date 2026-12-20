/** The provided TypeScript surface of the runtime's published ui/v2 entry. */
import assert from 'node:assert/strict';
import ts from 'typescript';

const surface = {
  id: 'host/ui-runtime@2',
  native: '@omniviewdev/runtime/ui/v2',
  direction: 'provided',
  kind: ['ts'],
} as const;

export type RuntimeSurface = typeof surface & {
  readonly revision: number;
  readonly items: readonly { readonly key: string; readonly since: number }[];
};

function declarations(report: string): ts.SourceFile {
  const [start, end, extra] = report.matchAll(/^```(.*)$/gm);
  assert.ok(start && (start[1] === 'ts' || start[1] === 'typescript') && end && end[1] === '' && !extra,
    'Expected one fenced TypeScript block in the ui/v2 API report');
  // Parse as a module, not an ambient .d.ts where unexported declarations can be implicitly public.
  return ts.createSourceFile('ui-v2.ts', report.slice(start.index + start[0].length, end.index), ts.ScriptTarget.Latest, true);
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

function reportKeys(report: string): Set<string> {
  const file = declarations(report);
  // Only the report and TypeScript's utility types (Pick, Readonly, Record, ...) participate. The installed
  // versions of imported packages must not contribute their members to the runtime snapshot.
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
      throw new Error('The ui/v2 API report must enumerate exports, not export *');
    }
    if (!ts.isDeclarationStatement(statement) && !ts.isVariableStatement(statement) && !ts.isEmptyStatement(statement)) {
      throw new Error(`Unexpected statement in ui/v2 API report: ${statement.getText(file)}`);
    }
  }

  const checker = program.getTypeChecker();
  const entry = checker.getSymbolAtLocation(file);
  assert.ok(entry, 'Expected a module in the ui/v2 API report');
  const keys = new Set<string>();

  function members(owner: string, type: ts.Type): void {
    // A consumer can narrow a union and use a member present on only one branch.
    if (type.isUnionOrIntersection()) {
      for (const part of type.types) {
        members(owner, part);
      }
    } else if (type.flags & ts.TypeFlags.Object) {
      for (const member of checker.getPropertiesOfType(type)) {
        // A mapped type such as Record<'a' | 'b', T> can supply named properties without declarations.
        if (member.flags & ts.SymbolFlags.Prototype || (member.declarations && !member.declarations.some((d) => isPublic(d, file)))) {
          continue;
        }
        keys.add(`member:${owner}.${member.getName()}`);
      }
    }
  }

  for (const exported of checker.getExportsOfModule(entry)) {
    const name = exported.getName();
    keys.add(`export:${name}`);
    const symbol = exported.flags & ts.SymbolFlags.Alias ? checker.getAliasedSymbol(exported) : exported;
    if (symbol.flags & ts.SymbolFlags.Type) {
      members(name, checker.getDeclaredTypeOfSymbol(symbol));
    }
    // The value side includes enum members, static class members and exported objects.
    if (symbol.flags & ts.SymbolFlags.Value) {
      members(name, checker.getTypeOfSymbolAtLocation(symbol, file));
    }
  }
  assert.ok(keys.size > 0, 'No exports in the ui/v2 API report');
  return keys;
}

const itemKey = /^(?:export:\S+|member:\S+\.\S+)$/;

/** Preserve the first revision of every item. Only a new major may discard one. */
export function runtimeSurface(report: string, previous?: RuntimeSurface): RuntimeSurface {
  const keys = reportKeys(report);
  const history = new Map<string, number>();
  let revision = 0;
  if (previous !== undefined) {
    const { items, revision: last, ...identity } = previous;
    assert.deepEqual(identity, surface, 'Expected a host/ui-runtime@2 snapshot');
    assert.ok(Number.isSafeInteger(last) && last >= 0, 'Invalid snapshot revision');
    assert.ok(Array.isArray(items) && items.length > 0, 'Expected snapshot items');
    for (const item of items) {
      const { key, since } = item;
      assert.ok(Object.keys(item).length === 2 && typeof key === 'string' && itemKey.test(key), 'Invalid snapshot item');
      assert.ok(Number.isSafeInteger(since) && since >= 0 && since <= last, `Invalid since revision for ${key}`);
      assert.ok(!history.has(key), `Duplicate snapshot item: ${key}`);
      assert.ok(keys.has(key), `Removed ${key} from ${surface.id}; a removal requires a new major`);
      history.set(key, since);
    }
    revision = keys.size === history.size ? last : last + 1;
    assert.ok(Number.isSafeInteger(revision), 'Snapshot revision overflow');
  }
  const items = [...keys].sort().map((key) => {
    assert.ok(itemKey.test(key), `Invalid contract item key: ${key}`);
    return { key, since: history.get(key) ?? revision };
  });
  return { ...surface, revision, items };
}
