import { existsSync, readFileSync } from 'node:fs';
import path from 'node:path';
import ts from 'typescript';
import { loadOutletTests } from '@omniviewdev/runtime/internal/extensions-v2';
import { parse } from 'yaml';
import { holdRequiresFile, REQUIRES_FILE } from './requires';
import type { ExtensionEvidence } from '../bundle/facts';
import { ownModules } from '../workspace';
import { fail, type Watch } from './data';
import { compileManifest } from './manifest';
import { moduleBytes } from './module';
import { authorConfig, checkAuthor } from './project';
import { StaticGraph } from './static';

const sdk = '@omniviewdev/runtime/ui/extensions/v2';

/** The names that a source file takes of the extension SDK when it runs: TypeScript leaves out what only types use. `undefined` when it does not import it. */
function takenOfSdk(file: string, text: string): string[] | undefined {
  const emitted = ts.transpileModule(text, {
    fileName: file,
    compilerOptions: {
      target: ts.ScriptTarget.ESNext,
      module: ts.ModuleKind.ESNext,
      jsx: ts.JsxEmit.Preserve,
    },
  }).outputText;
  let names: string[] | undefined;
  for (const statement of ts.createSourceFile(`${file}.js`, emitted, ts.ScriptTarget.ESNext)
    .statements) {
    if (
      (!ts.isImportDeclaration(statement) && !ts.isExportDeclaration(statement)) ||
      !statement.moduleSpecifier ||
      !ts.isStringLiteral(statement.moduleSpecifier) ||
      statement.moduleSpecifier.text !== sdk
    ) {
      continue;
    }

    names ??= [];
    const clause = ts.isImportDeclaration(statement)
      ? statement.importClause?.namedBindings
      : statement.exportClause;
    if (clause && (ts.isNamedImports(clause) || ts.isNamedExports(clause))) {
      names.push(...clause.elements.map((element) => (element.propertyName ?? element.name).text));
    }
  }

  return names;
}

export async function prepareExtensions(
  root: string,
  descriptor: string,
  development: boolean,
  watch: Watch,
  evidence?: ExtensionEvidence,
  warn: (message: string) => void = (message) => {
    console.warn(`Omniview extensions v2: ${message}`);
  },
): Promise<Map<string, string>> {
  const sources = new Set<string>();
  const seen: Watch = (file) => {
    sources.add(file);
    watch(file);
  };

  const yaml = path.resolve(root, '../plugin.yaml');
  watch(yaml);
  const plugin = parse(readFileSync(yaml, 'utf8'), { uniqueKeys: true });
  if (typeof plugin?.id !== 'string') {
    fail('plugin.yaml: expected a string id');
  }

  // Before the compiler reads the project: a stale file would be refused by it for what follows from being stale.
  const requiresGen = path.join(root, REQUIRES_FILE);
  if (existsSync(requiresGen)) {
    seen(requiresGen);
  }

  holdRequiresFile(root, plugin.requires, false);

  const config = authorConfig(root, descriptor, seen);
  const graph = new StaticGraph(root, config.options, seen);
  const { json, roles, warnings } = compileManifest(
    plugin.id,
    graph.descriptor(descriptor),
    graph,
    await loadOutletTests(),
    plugin.requires,
  );
  warnings.forEach(warn);
  for (const role of roles) {
    if (!existsSync(path.join(root, 'src', role.source))) {
      fail(`expected src/${role.source} for its declared offers`);
    }
  }

  const program = checkAuthor(root, descriptor, config, graph.proofs, roles, seen);
  const assets = new Map([['extensions.v2.json', json]]);
  for (const role of roles) {
    assets.set(role.asset, await moduleBytes(root, role, program, development, seen, evidence));
  }

  if (evidence) {
    evidence.manifest = json;
    const ownModule = ownModules(root);
    const own = [...sources].filter(
      (file) => /\.[cm]?[jt]sx?$/u.test(file) && !file.endsWith('.d.ts') && ownModule(file),
    );
    for (const file of own) {
      const names = takenOfSdk(file, readFileSync(file, 'utf8'));
      if (names) {
        evidence.sdk ??= new Set();
        for (const name of names) {
          evidence.sdk.add(name);
        }
      }
    }
  }

  return assets;
}
