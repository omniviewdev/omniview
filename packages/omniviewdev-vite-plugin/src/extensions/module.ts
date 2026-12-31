import { realpathSync } from 'node:fs';
import path from 'node:path';
import { rollup } from 'rollup';
import ts from 'typescript';
import type { ExtensionEvidence } from '../bundle/facts';
import {
  EXTENSION_DEVELOPMENT_IMPORTS_V1,
  EXTENSION_ROLE_IMPORTS_V1,
} from '../sharedSpecifiers.gen';
import { fail, type Role, type Watch } from './data';
import { localFile, publishedTypes } from './resolve';

/** The curated runtime entry: a view or a feature reads its own plugin's data through it, and the host links the import to a copy bound to the contributor (A29). No other path of the runtime is allowed in either. */
const runtime = '@omniviewdev/runtime/ui/v2';
/** What the host's copy of the runtime entry leaves out for a contribution, and why (A29, LH2): the names that stay with the owner's own pages. */
const withheldNames: Readonly<Record<string, string>> = {
  actionRunResultOf: "running an action of the backend stays with the plugin's own pages",
  RunLine: "the line of a create stays with the plugin's own pages",
  callAction: "running an action of the backend stays with the plugin's own pages",
  createObject: "creating an object stays with the plugin's own pages",
  extensionRootOf: "the handle of the owner's native root stays with the owner's own page",
  newPress: "creating an object stays with the plugin's own pages",
  openResource:
    "a view opens a row it was given with the kit's `Link` with `to={{ linked: handle }}`, on a person's press",
  pluginData: "a plugin's own saved data stays with the plugin's own pages",
  runAction: "running an action of the backend stays with the plugin's own pages",
  telemetry: "a plugin's telemetry is recorded by the plugin's own pages",
  useActionRun: "running an action of the backend stays with the plugin's own pages",
  useRun: "the runs of the plugin's creates stay with the plugin's own pages",
  useRuns: "the runs of the plugin's creates stay with the plugin's own pages",
};
const roleEntries = ['extension.ts', 'entry.ts', 'features.ts', 'views.tsx'];

/** A comment that a licence asks to keep, by the marks that minifiers know. */
const legalComment = /^\/[*/]!|@license|@preserve/;

/**
 * The code without its author's comments: a packed module is public to anyone who can install the plugin. TypeScript's `removeComments` would take
 * licence comments with them, so the comments are found in the syntax tree of the built module, where a string or a pattern that looks like one is not.
 */
function withoutComments(code: string): string {
  const sf = ts.createSourceFile('module.js', code, ts.ScriptTarget.ES2022, true, ts.ScriptKind.JS);
  /** By where a comment starts: where it ends, and what stands in its place. */
  const comments = new Map<number, readonly [end: number, instead: string]>();
  function visit(node: ts.Node): void {
    for (const { pos, end } of [
      ...(ts.getLeadingCommentRanges(code, node.pos) ?? []),
      ...(ts.getTrailingCommentRanges(code, node.end) ?? []),
    ]) {
      const text = code.slice(pos, end);
      if (!legalComment.test(text)) {
        // A comment that holds a line break ends a statement as the break would.
        comments.set(pos, [end, text.includes('\n') ? '\n' : ' ']);
      } else if (text.startsWith('//')) {
        // The publishing workflow takes a line that starts with `//` for source: the licence stays, as a block.
        comments.set(pos, [end, `/*${text.slice(2).replaceAll('*/', '* /')} */`]);
      }
    }

    node.getChildren(sf).forEach(visit);
  }

  visit(sf);
  let out = '';
  let at = 0;
  for (const [pos, [end, instead]] of [...comments].sort(([a], [b]) => a - b)) {
    out += code.slice(at, pos) + instead;
    at = end;
  }

  return out + code.slice(at);
}

/** A separate Rollup graph per role prevents shared chunks, page transforms and CSS injection. */
export async function moduleBytes(
  root: string,
  role: Role,
  program: ts.Program,
  development: boolean,
  watch: Watch,
  evidence?: ExtensionEvidence,
): Promise<string> {
  const entry = realpathSync(path.join(root, 'src', role.source));
  const kind = role.source === 'views.tsx' ? 'views' : 'features';
  const allowed = new Set<string>([
    ...EXTENSION_ROLE_IMPORTS_V1[kind],
    ...(development ? EXTENSION_DEVELOPMENT_IMPORTS_V1[kind] : []),
  ]);

  const options = program.getCompilerOptions();
  if (role.source === 'views.tsx') {
    publishedTypes('react', entry, options);
  }

  function resolve(specifier: string, importer: string): string {
    const file = localFile(specifier, importer, root, options, false);
    if (
      path.dirname(file) === path.join(root, 'src') &&
      roleEntries.includes(path.basename(file)) &&
      file !== entry
    ) {
      fail(`${role.source}: cannot import another extension or page entry ('${specifier}')`);
    }

    return file;
  }

  function validateSource(sf: ts.SourceFile): void {
    function visit(node: ts.Node): void {
      if (ts.isImportDeclaration(node) || ts.isExportDeclaration(node)) {
        const typeOnly = ts.isImportDeclaration(node)
          ? node.importClause?.isTypeOnly === true ||
            (!node.importClause?.name &&
              node.importClause?.namedBindings &&
              ts.isNamedImports(node.importClause.namedBindings) &&
              node.importClause.namedBindings.elements.length > 0 &&
              node.importClause.namedBindings.elements.every((e) => e.isTypeOnly))
          : node.isTypeOnly ||
            (node.exportClause &&
              ts.isNamedExports(node.exportClause) &&
              node.exportClause.elements.length > 0 &&
              node.exportClause.elements.every((e) => e.isTypeOnly));
        if (!typeOnly && node.moduleSpecifier && ts.isStringLiteral(node.moduleSpecifier)) {
          const source = node.moduleSpecifier.text;
          if (allowed.has(source)) {
            publishedTypes(source, sf.fileName, options);
            // The copy that the host links to this import leaves those names out: refuse a named import of them here, where a build says so. A namespace import (`import * as rt`) is not read here: it builds, and its call fails at run time with a TypeError, because the copy has no such name.
            const clause = ts.isImportDeclaration(node)
              ? node.importClause?.namedBindings
              : node.exportClause;
            const named: ReadonlyArray<ts.ImportSpecifier | ts.ExportSpecifier> =
              clause && (ts.isNamedImports(clause) || ts.isNamedExports(clause))
                ? clause.elements
                : [];
            const refused =
              source === runtime
                ? named.find(
                    (element) =>
                      !element.isTypeOnly &&
                      Object.hasOwn(withheldNames, (element.propertyName ?? element.name).text),
                  )
                : undefined;
            if (refused) {
              const name = (refused.propertyName ?? refused.name).text;
              fail(
                `${role.source}: '${source}' gives a contribution no ${name}: ${withheldNames[name]}`,
              );
            }
          } else {
            resolve(source, sf.fileName);
          }
        }
      }

      if (
        (ts.isMetaProperty(node) && node.keywordToken === ts.SyntaxKind.ImportKeyword) ||
        ts.isImportEqualsDeclaration(node) ||
        (ts.isCallExpression(node) &&
          (node.expression.kind === ts.SyntaxKind.ImportKeyword ||
            (ts.isIdentifier(node.expression) &&
              ['require', 'importScripts'].includes(node.expression.text)))) ||
        (ts.isIdentifier(node) && node.text === 'System') ||
        (ts.isNewExpression(node) &&
          ts.isIdentifier(node.expression) &&
          ['Worker', 'SharedWorker'].includes(node.expression.text))
      ) {
        fail(
          `${role.source}: dynamic imports, authored module loaders and worker assets are not allowed`,
        );
      }

      ts.forEachChild(node, visit);
    }

    visit(sf);
  }

  const bundle = await rollup({
    input: entry,
    preserveEntrySignatures: 'strict',
    plugins: [
      {
        name: 'omniview-extension-module',
        resolveId(source, importer) {
          if (!importer && source === entry) {
            return entry;
          }

          if (allowed.has(source)) {
            return { id: source, external: true };
          }

          if (!importer) {
            return fail('expected a single role entry');
          }

          return resolve(source, importer);
        },
        resolveDynamicImport() {
          return fail('dynamic imports are not allowed in extension modules');
        },
        load(id) {
          watch(id);
          const sf = program.getSourceFile(id);
          if (!sf || sf.isDeclarationFile || (/\.[cm]?jsx?$/.test(id) && !options.checkJs)) {
            fail('role modules and local helpers must be type-checked source');
          }

          validateSource(sf);
          return ts.transpileModule(sf.text, {
            fileName: id,
            compilerOptions: {
              target: ts.ScriptTarget.ES2022,
              module: ts.ModuleKind.ESNext,
              jsx: development ? ts.JsxEmit.ReactJSXDev : ts.JsxEmit.ReactJSX,
              jsxImportSource: 'react',
              verbatimModuleSyntax: options.verbatimModuleSyntax,
              useDefineForClassFields: options.useDefineForClassFields,
            },
          }).outputText;
        },
      },
    ],
  });
  try {
    const { output } = await bundle.generate({
      format: 'system',
      exports: 'named',
      sourcemap: false,
    });
    const chunk = output[0];
    // Done here, so that what is checked, measured and recorded below is what is packed.
    if (!development) {
      chunk.code = withoutComments(chunk.code);
    }

    if (
      output.length !== 1 ||
      chunk.type !== 'chunk' ||
      !chunk.isEntry ||
      chunk.facadeModuleId !== entry ||
      chunk.dynamicImports.length ||
      chunk.referencedFiles.length ||
      chunk.imports.some((name) => !allowed.has(name))
    ) {
      fail(`${role.asset}: expected one fixed anonymous System.register module`);
    }

    const actual = new Set(chunk.exports);
    const missing = role.exports.filter(({ name }) => !actual.has(name)).map(({ name }) => name);
    const extra = chunk.exports.filter((name) => !role.exports.some((one) => one.name === name));
    if (missing.length || extra.length) {
      const said = [
        ...(missing.length ? [`src/${role.source} lacks ${missing.join(', ')}`] : []),
        ...(extra.length
          ? [
              `src/${role.source} exports ${extra.join(', ')}, which no offer of definePlugin asks of it (is one left out of \`offers\`?)`,
            ]
          : []),
      ];
      fail(
        `${role.asset}: emitted named exports must match exactly the offers for this role: ${said.join('; ')}`,
      );
    }

    if (Buffer.byteLength(chunk.code) > 1024 * 1024) {
      fail(`${role.asset}: exceeds 1 MiB decoded`);
    }

    evidence?.roles.push({
      role: kind,
      code: chunk.code,
      imports: Object.fromEntries(
        chunk.imports.map((name) => [name, chunk.importedBindings[name] ?? []]),
      ),
    });
    return chunk.code;
  } finally {
    await bundle.close();
  }
}
