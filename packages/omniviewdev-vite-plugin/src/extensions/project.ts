import { existsSync, realpathSync } from 'node:fs';
import path from 'node:path';
import ts from 'typescript';
import { inNodeModules, samePath, slashed } from '../paths';
import { fail, inside, SDK, type Data, type LiteralExport, type Role, type Watch } from './data';

const CHECKS_FILE = '__omniview_extensions_v1_checks__.ts';

function diagnostic(d: ts.Diagnostic): never {
  const position =
    d.file && d.start !== undefined ? d.file.getLineAndCharacterOfPosition(d.start) : undefined;
  const where =
    d.file && position ? `${d.file.fileName}:${position.line + 1}:${position.character + 1}: ` : '';
  // A line of the generated check names nothing an author wrote: what it holds is said in its comment.
  const said =
    d.file && position && d.file.fileName.endsWith(`/${CHECKS_FILE}`)
      ? d.file.text.split('\n')[position.line]?.split(' // ')[1]
      : undefined;
  return fail(
    `${said ? `${said} ` : where}TS${d.code}: ${ts.flattenDiagnosticMessageText(d.messageText, '\n')}`,
  );
}

/** Solution-style tsconfigs are common. Use the actual project containing the descriptor. */
export function authorConfig(root: string, descriptor: string, watch: Watch): ts.ParsedCommandLine {
  const seen = new Set<string>();
  function visit(file: string): ts.ParsedCommandLine | undefined {
    if (seen.has(file)) {
      return;
    }

    seen.add(file);
    const config = ts.getParsedCommandLineOfConfigFile(
      file,
      {},
      {
        ...ts.sys,
        onUnRecoverableConfigFileDiagnostic: diagnostic,
        readFile(name) {
          watch(name);
          return ts.sys.readFile(name);
        },
      },
    );
    if (!config) {
      fail('expected a readable UI TypeScript project');
    }

    if (config.errors.length) {
      diagnostic(config.errors[0]);
    }

    if (config.fileNames.some((name) => samePath(name, descriptor))) {
      return config;
    }

    for (const ref of config.projectReferences ?? []) {
      const project = visit(ts.resolveProjectReferencePath(ref));
      if (project) {
        return project;
      }
    }
  }

  const project = visit(path.join(root, 'tsconfig.json'));
  if (!project) {
    fail('tsconfig.json: src/extension.ts must be included in the checked project');
  }

  const options = project.options;
  if (
    !options.strict ||
    options.strictNullChecks === false ||
    options.strictFunctionTypes === false ||
    options.noImplicitAny === false ||
    !options.exactOptionalPropertyTypes ||
    options.noCheck === true ||
    (options.noEmit !== true && options.noEmitOnError !== true)
  ) {
    fail(
      'tsconfig.json: require strict, strictNullChecks, strictFunctionTypes, noImplicitAny, exactOptionalPropertyTypes and checked emit (noEmit or noEmitOnError)',
    );
  }

  return project;
}

/** A declared type is not proof of a value. Check that it describes precisely the independently collected literal. */
function literalType(
  checker: ts.TypeChecker,
  type: ts.Type,
  value: Data,
  anchor: ts.Node,
  field: string,
): void {
  const mismatch = () =>
    fail(
      `${field}: expected an exact literal declaration matching the JavaScript value: a value declared apart from the offer that takes it needs \`as const\``,
    );
  if (typeof value === 'string' || typeof value === 'number') {
    if (!(type.isStringLiteral() || type.isNumberLiteral()) || type.value !== value) {
      mismatch();
    }

    return;
  }

  if (typeof value === 'boolean') {
    if (
      !(type.flags & ts.TypeFlags.BooleanLiteral) ||
      checker.typeToString(type) !== String(value)
    ) {
      mismatch();
    }

    return;
  }

  if (Array.isArray(value)) {
    if (!checker.isTupleType(type)) {
      return mismatch();
    }

    const tuple = type as ts.TupleTypeReference;
    const members = checker.getTypeArguments(tuple);
    if (
      members.length !== value.length ||
      tuple.target.elementFlags.some((flag) => flag !== ts.ElementFlags.Required)
    ) {
      mismatch();
    }

    members.forEach((member, i) => {
      literalType(checker, member, value[i], anchor, `${field}[${i}]`);
    });
    return;
  }

  if (
    !(type.flags & (ts.TypeFlags.Object | ts.TypeFlags.Intersection)) ||
    checker.getIndexInfosOfType(type).length ||
    type.getCallSignatures().length ||
    type.getConstructSignatures().length
  ) {
    mismatch();
  }

  const props = checker.getPropertiesOfType(type);
  if (props.length !== Object.keys(value).length) {
    mismatch();
  }

  for (const prop of props) {
    if (
      prop.flags & (ts.SymbolFlags.Optional | ts.SymbolFlags.Accessor) ||
      !Object.hasOwn(value, prop.name)
    ) {
      mismatch();
    }

    literalType(
      checker,
      checker.getTypeOfSymbolAtLocation(prop, anchor),
      value[prop.name],
      anchor,
      `${field}.${prop.name}`,
    );
  }
}

function signatureChecks(roles: readonly Role[]): string {
  if (!roles.length) {
    return 'export {};';
  }

  const lines = [
    "import type descriptor from './extension.js';",
    'type Fits<T extends true> = T;',
    'type IsAny<T> = 0 extends 1 & T ? true : false;',
  ];
  let i = 0;
  for (const role of roles) {
    const view = role.source === 'views.tsx';
    if (view) {
      lines.push(
        "import type * as views from './views.js';",
        `import type {ViewProps} from '${SDK}';`,
        "import type {ReactElement} from 'react';",
      );
    } else {
      lines.push(
        "import type * as features from './features.js';",
        `import type {CommandContextV1, CommandResultV1, ItemCommandV1, ItemWatchV1, LinkedV2, OfferInput, OfferResult} from '${SDK}';`,
        'type ExactResult<R, E> = R extends unknown ? Exclude<keyof R, E extends unknown ? keyof E : never> extends never ? true : false : never;',
      );
    }

    for (const { name, offer: id } of role.exports) {
      const offer = `O${i}`,
        impl = `F${i}`,
        result = `R${i}`,
        handler = `H${i}`;
      // An item's command is a second export of its offer, under a name of its own: it is the command of a menu offer, which an item's own export (its watch) is not.
      const command = name !== id;
      lines.push(
        `type ${offer} = typeof descriptor.offers[${JSON.stringify(id)}];`,
        `type ${impl} = typeof ${view ? 'views' : 'features'}[${JSON.stringify(name)}];`,
        // An item watches: it is given the means to emit its value, and what it may emit is the result of its point. A command takes the host's context where the other features take a signal, and answers its outcome asynchronously.
        // A section that reads links is given what was read in the place of the signal.
        ...(view
          ? []
          : [
              command
                ? `type ${handler} = ItemCommandV1<${offer}>;`
                : `type ${handler} = ${offer} extends { readonly protocol: { readonly kind: 'item' } } ? ItemWatchV1<${offer}> : ${offer} extends { readonly action: { readonly kind: 'command' } } ? (input: OfferInput<${offer}>, context: CommandContextV1) => OfferResult<${offer}> : (input: OfferInput<${offer}>, ...second: ${offer} extends { readonly linked: object } ? [linked: LinkedV2] : [signal: AbortSignal]) => OfferResult<${offer}> | PromiseLike<OfferResult<${offer}>>;`,
            ]),
        // A panel is also given the count of the person's Refresh. Spelled out, not the runtime's `PanelProps`: this check compiles against the plugin's own runtime, which may be older than that name.
        ...(view
          ? [
              `type ${handler} = (props: ${offer} extends { readonly protocol: { readonly id: 'host/resource-panel@1' | 'host/connection-panel@1' } } ? ViewProps<${offer}> & { readonly refreshes: number } : ViewProps<${offer}>) => ReactElement | null;`,
            ]
          : []),
        `export type Callable${i} = Fits<IsAny<${impl}> extends true ? false : ${impl} extends ${handler} ? true : false>; // ${role.source}: ${name} is not what offer "${id}" calls: ${view ? `type its props ViewProps<Offers['${id}']>` : command ? `an ItemCommandV1<Offers['${id}']> answers { ok: true, message? } or { ok: false, reason }` : `it takes OfferInput<Offers['${id}']> and answers OfferResult<Offers['${id}']> (a command: { ok: true, message? } or { ok: false, reason }; the watch of an item is ItemWatchV1<Offers['${id}']>)`}.`,
        `type ${result} = ${view ? `ReturnType<${impl}>` : `Awaited<ReturnType<${impl}>>`};`,
        `export type Result${i} = Fits<IsAny<${result}> extends true ? false : ${view ? 'true' : `ExactResult<${result}, ${command ? 'CommandResultV1' : `Awaited<OfferResult<${offer}>>`}>`}>; // ${role.source}: ${name} does not return the result of offer "${id}": a command answers { ok: true, message? } or { ok: false, reason }, information { text }, a card { label, value }.`,
      );
      i++;
    }
  }

  return lines.join('\n');
}

/** The files of the project that `entries` import, by value or by type, and the entries themselves: what the check of the extension files depends on. */
function importedFiles(
  root: string,
  program: ts.Program,
  entries: readonly string[],
  options: ts.CompilerOptions,
  host: ts.ModuleResolutionHost,
): Set<string> {
  const found = new Set<string>();
  const pending = [...entries];
  for (let file = pending.pop(); file !== undefined; file = pending.pop()) {
    const sf = program.getSourceFile(file);
    if (
      !sf ||
      found.has(sf.fileName) ||
      sf.isDeclarationFile ||
      !inside(root, sf.fileName) ||
      inNodeModules(sf.fileName)
    ) {
      continue;
    }

    found.add(sf.fileName);
    for (const imported of ts.preProcessFile(sf.text, true, true).importedFiles) {
      const resolved = ts.resolveModuleName(
        imported.fileName,
        sf.fileName,
        options,
        host,
      ).resolvedModule;
      if (resolved) {
        pending.push(resolved.resolvedFileName);
      }
    }
  }

  return found;
}

export function checkAuthor(
  root: string,
  descriptor: string,
  config: ts.ParsedCommandLine,
  proofs: readonly LiteralExport[],
  roles: readonly Role[],
  watch: Watch,
): ts.Program {
  // As TypeScript will name it: it is found among the program's files by this name.
  const file = slashed(path.join(root, 'src', CHECKS_FILE));
  if (existsSync(file)) {
    fail('reserved compiler check filename already exists');
  }

  const source = signatureChecks(roles);
  const options = { ...config.options, noEmit: true };
  const host = ts.createCompilerHost(options);
  const read = host.readFile.bind(host),
    exists = host.fileExists.bind(host);
  host.readFile = (name) => (name === file ? source : read(name));
  host.fileExists = (name) => name === file || exists(name);
  const get = host.getSourceFile.bind(host);
  host.getSourceFile = (name, language, ...rest) =>
    name === file
      ? ts.createSourceFile(name, source, language, true)
      : get(name, language, ...rest);
  const program = ts.createProgram({
    rootNames: [...config.fileNames, file],
    options,
    host,
    projectReferences: config.projectReferences,
  });
  const diagnostics = ts.getPreEmitDiagnostics(program);
  if (diagnostics.length) {
    diagnostic(diagnostics[0]);
  }

  for (const sf of program.getSourceFiles()) {
    if (
      sf.fileName === file ||
      sf.isDeclarationFile ||
      !inside(root, sf.fileName) ||
      inNodeModules(sf.fileName)
    ) {
      continue;
    }

    if (/^\s*(?:\/\/\/?|\/\*+|\*)\s*@ts-(?:ignore|nocheck|expect-error)\b/m.test(sf.text)) {
      fail(`${sf.fileName}: unchecked TypeScript directives are not allowed`);
    }
  }

  // The whole project is checked, and the result depends on the extension files and what they import, and on the project's declaration files, and on no other file of it: an edit of any other file cannot change it, and a dev server must not compile again for it.
  for (const imported of importedFiles(
    root,
    program,
    [descriptor, ...roles.map((role) => path.join(root, 'src', role.source))],
    options,
    host,
  )) {
    watch(imported);
  }

  // A declaration file of the project (an ambient `.d.ts`) is imported by nothing, and what it declares is in the check of every file: an edit of one is a reason to check again.
  for (const sf of program.getSourceFiles()) {
    if (sf.isDeclarationFile && inside(root, sf.fileName) && !inNodeModules(sf.fileName)) {
      watch(sf.fileName);
    }
  }

  const checker = program.getTypeChecker();
  for (const proof of proofs) {
    const sf =
      program.getSourceFile(proof.file) ??
      program
        .getSourceFiles()
        .find((s) => existsSync(s.fileName) && realpathSync(s.fileName) === proof.file);
    const mod = sf && checker.getSymbolAtLocation(sf);
    const symbol = mod && checker.getExportsOfModule(mod).find((s) => s.name === proof.name);
    if (!sf || !symbol) {
      fail(`${proof.name}: expected a public named value declaration`);
    }

    const resolved =
      symbol.flags & ts.SymbolFlags.Alias ? checker.getAliasedSymbol(symbol) : symbol;
    if (!(resolved.flags & ts.SymbolFlags.Value)) {
      fail(`${proof.name}: expected a value export`);
    }

    watch(sf.fileName);
    if (resolved.valueDeclaration) {
      watch(resolved.valueDeclaration.getSourceFile().fileName);
    }

    literalType(
      checker,
      checker.getTypeOfSymbolAtLocation(resolved, resolved.valueDeclaration ?? sf),
      proof.value,
      sf,
      proof.name,
    );
  }

  return program;
}
