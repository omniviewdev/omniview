import path from 'node:path';
import ts from 'typescript';

/*
 * The `member:` items of the contribution: the type of what the page exports as `contributionV1`, walked beside the declared `ContributionV1`. A member is one that the author wrote, so an optional member of a type is never one, and a
 * value typed `any` says nothing. The keys are spelled as the runtime's `surface.ts` spells them, and more than one spelling is offered where it has more than one: the snapshot keeps the one it has. Type errors are not read: they
 * are not this build's to fail on.
 */

const declaredModule = '@omniviewdev/runtime/ui/pages/v1';
const exported = 'contributionV1';
/** A contribution is written, so it is shallow; this is what stops a type that refers to itself. */
const maxDepth = 16;

type Tag = string | undefined;

export function writtenMembers(root: string, entry: string): ReadonlySet<string> {
  const config = ts.findConfigFile(root, ts.sys.fileExists);
  const parsed = config === undefined ? undefined : ts.getParsedCommandLineOfConfigFile(config, {}, { ...ts.sys, onUnRecoverableConfigFileDiagnostic: () => undefined });
  const options: ts.CompilerOptions = {
    ...parsed?.options,
    allowJs: true,
    // A project that says nothing of JSX, such as one with no tsconfig of its own, still has files of it to read.
    jsx: parsed?.options.jsx ?? ts.JsxEmit.Preserve,
    module: ts.ModuleKind.ESNext,
    moduleResolution: ts.ModuleResolutionKind.Bundler,
    noEmit: true,
    skipLibCheck: true,
    strictNullChecks: true,
    types: [],
  };
  const declarations = ts.resolveModuleName(declaredModule, path.resolve(entry), options, ts.sys).resolvedModule?.resolvedFileName;
  if (declarations === undefined) {
    return new Set();
  }

  const program = ts.createProgram([path.resolve(entry), declarations], options);
  const checker = program.getTypeChecker();
  const exportOf = (file: string, name: string): ts.Symbol | undefined => {
    const source = program.getSourceFile(file);
    const module = source && checker.getSymbolAtLocation(source);
    const found = module && checker.getExportsOfModule(module).find(symbol => symbol.name === name);
    return found && found.flags & ts.SymbolFlags.Alias ? checker.getAliasedSymbol(found) : found;
  };

  const written = exportOf(path.resolve(entry), exported);
  const contract = exportOf(declarations, 'ContributionV1');
  if (written?.valueDeclaration === undefined || contract === undefined) {
    return new Set();
  }

  // The type of the expression, not of the name: an annotation would give every member of the contract.
  const declaration = written.valueDeclaration;
  const value = ts.isVariableDeclaration(declaration) && declaration.initializer
    ? checker.getTypeAtLocation(declaration.initializer)
    : checker.getTypeOfSymbolAtLocation(written, declaration);

  const keys = new Set<string>();
  walk(checker, keys, value, checker.getDeclaredTypeOfSymbol(contract), ['ContributionV1'], 0);
  return keys;
}

const isList = (checker: ts.TypeChecker, type: ts.Type): type is ts.TypeReference => checker.isArrayType(type) || checker.isTupleType(type);

/** Whether a type is that of an object or a list that is written: its symbol says so also after the type of a variable was widened. */
const isWritten = (checker: ts.TypeChecker, type: ts.Type): boolean => isList(checker, type) || ((type.symbol?.flags ?? 0) & ts.SymbolFlags.ObjectLiteral) !== 0;

function literalOf(type: ts.Type): Tag {
  if (type.isStringLiteral()) {
    return type.value;
  }

  return type.flags & ts.TypeFlags.BooleanLiteral ? (type as ts.Type & { intrinsicName: string }).intrinsicName : undefined;
}

/** The literal members of a branch of a union, which tell it apart. */
function tagsOf(checker: ts.TypeChecker, branch: ts.Type): Array<readonly [field: string, value: string]> {
  return checker.getPropertiesOfType(branch).flatMap(property => {
    const value = literalOf(checker.getTypeOfSymbol(property));
    return value === undefined ? [] : [[property.name, value] as const];
  });
}

/** Whether what was written can be this branch: no literal that it writes is another than the branch's. */
function fits(checker: ts.TypeChecker, branch: ts.Type, written: ts.Type): boolean {
  return tagsOf(checker, branch).every(([field, value]) => {
    const own = checker.getPropertyOfType(written, field);
    const literal = own && literalOf(checker.getTypeOfSymbol(own));
    return literal === undefined || literal === value;
  });
}

/** The names under which the snapshot lists the members of a type that has a name of its own. */
function namesOf(type: ts.Type): string[] {
  const own = type.symbol && type.symbol.flags & (ts.SymbolFlags.Interface | ts.SymbolFlags.Class) ? type.symbol.name : undefined;
  return [type.aliasSymbol?.name, own].filter(name => name !== undefined);
}

function walk(checker: ts.TypeChecker, keys: Set<string>, written: ts.Type, declared: ts.Type, paths: readonly string[], depth: number): void {
  if (depth > maxDepth || written.flags & (ts.TypeFlags.Any | ts.TypeFlags.Unknown | ts.TypeFlags.Never)) {
    return;
  }

  if (written.isUnion()) {
    // Branches that are all written, such as the elements of a list, are each walked. Of a union that a declaration gives, no branch is proven.
    const parts = written.types.filter(part => !(part.flags & (ts.TypeFlags.Undefined | ts.TypeFlags.Null)));
    if (parts.length === 1 || parts.every(part => isWritten(checker, part))) {
      for (const part of parts) {
        walk(checker, keys, part, declared, paths, depth);
      }
    }

    return;
  }

  const contract = checker.getNonNullableType(declared);
  const branches = contract.isUnion() ? contract.types : [contract];
  if (isList(checker, written)) {
    for (const branch of branches.filter(type => isList(checker, type))) {
      const element = checker.getTypeArguments(branch)[0];
      if (!element) {
        continue;
      }

      for (const item of checker.getTypeArguments(written)) {
        walk(checker, keys, item, element, paths, depth + 1);
      }
    }

    return;
  }

  const [signature] = written.getCallSignatures();
  if (signature) {
    for (const branch of branches) {
      for (const wanted of branch.getCallSignatures()) {
        walk(checker, keys, signature.getReturnType(), wanted.getReturnType(), paths.map(at => `${at}.()`), depth + 1);
      }
    }

    return;
  }

  // The members of an object that is not written here, such as what a call of the host gives, are not the author's.
  if (!isWritten(checker, written)) {
    return;
  }

  const objects = branches.filter(type => type.flags & (ts.TypeFlags.Object | ts.TypeFlags.Intersection) && !isList(checker, type));
  for (const property of checker.getPropertiesOfType(written)) {
    // An optional member of the written type is one that the type has and the author may not have written.
    if (property.flags & ts.SymbolFlags.Optional) {
      continue;
    }

    const value = checker.getTypeOfSymbol(property);
    for (const branch of objects.filter(type => fits(checker, type, written))) {
      const wanted = checker.getPropertyOfType(branch, property.name);
      if (!wanted) {
        // A record of the contract: its keys are the author's own names, and its values are walked where it stands.
        const index = checker.getIndexTypeOfType(branch, ts.IndexKind.String);
        if (index) {
          walk(checker, keys, value, index, paths, depth + 1);
        }

        continue;
      }

      const bases = [...new Set([...paths, ...namesOf(branch), ...namesOf(contract)])];
      const tags = objects.length > 1 ? tagsOf(checker, branch).map(([field, literal]) => `[${field}=${literal}]`) : [];
      for (const base of bases) {
        for (const tag of ['', ...tags]) {
          keys.add(`member:${base}${tag}.${property.name}`);
        }
      }

      walk(checker, keys, value, checker.getTypeOfSymbol(wanted), bases.map(base => `${base}.${property.name}`), depth + 1);
    }
  }
}
